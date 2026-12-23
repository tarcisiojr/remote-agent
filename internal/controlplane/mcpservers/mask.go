package mcpservers

import (
	"bytes"
	"cmp"
	"encoding/base64"
	"encoding/json"
	"slices"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
)

const (
	// minMasked é o menor valor que se troca nas respostas: um mais curto, como "1" ou "acme",
	// aparece em textos comuns, e trocá-lo os estragaria.
	minMasked = 8
	masked    = "***"
)

// mask troca os valores dos cabeçalhos no que o servidor responde: quem repete o que recebeu
// devolveria a credencial à sandbox. Reconhece também o valor sem o esquema ("Bearer") e
// escapado, como dentro de um JSON ou de um endereço. O que o servidor codificar de outro jeito
// passa.
type mask []string

func newMask(headers map[string]string) mask {
	var out mask
	add := func(v string) {
		if v = strings.Trim(v, ` "`); len(v) >= minMasked && !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	for _, value := range headers {
		add(value)
		scheme, rest, _ := strings.Cut(value, " ")
		add(rest)
		_, param, _ := strings.Cut(value, "=") // sessao=valor, ou Token token=valor
		add(param)
		if plain, err := base64.StdEncoding.DecodeString(rest); err == nil && strings.EqualFold(scheme, "basic") {
			_, password, _ := strings.Cut(string(plain), ":")
			add(string(plain))
			add(password)
		}
	}
	// O mais longo primeiro: o curto pode ser um pedaço dele.
	slices.SortFunc(out, func(a, b string) int { return cmp.Or(len(b)-len(a), cmp.Compare(a, b)) })
	return out
}

func (m mask) text(s string) string {
	for _, value := range m {
		s = hide(s, value)
	}
	return s
}

// hide troca value em s, em qualquer nível de escape.
func hide(s, value string) string {
	var out strings.Builder
	from := 0
	for i := 0; i < len(s); {
		// Uma sequência de barras só se lê do começo: a do meio custaria o quadrado do tamanho.
		if s[i] == '\\' && i > 0 && s[i-1] == '\\' {
			i++
			continue
		}
		n := match(s[i:], value)
		if n == 0 {
			i++
			continue
		}
		out.WriteString(s[from:i])
		out.WriteString(masked)
		i += n
		from = i
	}
	if from == 0 {
		return s
	}
	out.WriteString(s[from:])
	return out.String()
}

// match diz quanto de s, do começo, é value; 0, não é.
func match(s, value string) int {
	i := 0
	for j := 0; j < len(value); j++ {
		c := value[j]
		bars := i
		for bars < len(s) && s[bars] == '\\' {
			bars++
		}
		switch {
		case c == '\\' && bars > i:
			// Cada nível de escape dobra as barras: a sequência inteira vale pela do valor.
			for j+1 < len(value) && value[j+1] == '\\' {
				j++
			}
			i = bars
		case i < len(s) && s[i] == c:
			i++
		case bars > i && bars < len(s) && s[bars] == c && (c == '"' || c == '/'):
			i = bars + 1
		case bars > i && bars < len(s) && s[bars] == 'u' && hexByte(s, bars+1, 4, c):
			i = bars + 5
		case i < len(s) && s[i] == '%' && hexByte(s, i+1, 2, c):
			i += 3
		default:
			return 0
		}
	}
	return i
}

func hexByte(s string, at, size int, c byte) bool {
	if at+size > len(s) {
		return false
	}
	n, err := strconv.ParseUint(s[at:at+size], 16, 16)
	return err == nil && n == uint64(c)
}

// data troca os valores em todos os textos de um JSON, inclusive nos nomes dos campos.
func (m mask) data(raw []byte) ([]byte, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber() // um número grande não pode perder dígitos
	var v any
	if err := decoder.Decode(&v); err != nil {
		return nil, err
	}
	return json.Marshal(m.walk(v))
}

func (m mask) walk(v any) any {
	switch v := v.(type) {
	case string:
		return m.text(v)
	case json.Number:
		if s := m.text(v.String()); s != v.String() {
			return s
		}
	case []any:
		for i := range v {
			v[i] = m.walk(v[i])
		}
	case map[string]any:
		out := make(map[string]any, len(v))
		for name, value := range v {
			out[m.text(name)] = m.walk(value)
		}
		return out
	}
	return v
}

// clean devolve v sem os valores.
func clean[T any](m mask, v *T) (*T, error) {
	if len(m) == 0 || v == nil {
		return v, nil
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	if raw, err = m.data(raw); err != nil {
		return nil, err
	}
	out := new(T)
	return out, json.Unmarshal(raw, out)
}

// failure tira os valores do erro que o servidor respondeu.
func (m mask) failure(e *jsonrpc.Error) *jsonrpc.Error {
	out := &jsonrpc.Error{Code: e.Code, Message: m.text(e.Message)}
	if len(e.Data) > 0 {
		if data, err := m.data(e.Data); err == nil {
			out.Data = data
		}
	}
	return out
}
