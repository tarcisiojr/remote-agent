// Package policyfile lê, escreve e compara o arquivo com a política de segurança da
// organização. Não grava nada: quem aplica é o pacote teams.
package policyfile

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"

	cp "remote-agents/internal/controlplane"
)

const (
	// Format diz que o arquivo é uma política desta plataforma.
	Format = "remote-agents/policy"
	// Version é a do formato. Muda quando um arquivo novo não puder ser lido como os
	// de antes; uma regra a mais não a muda, porque o campo desconhecido é recusado.
	Version = 1
	// Organization é de quem são as regras. O arquivo o diz para que um dia o de um
	// time não seja aplicado à organização.
	Organization = "organization"
	// MaxSize é o maior arquivo aceito, em bytes.
	MaxSize = 64 << 10
)

// outside são os campos das regras que não vão ao arquivo, e por quê. Um campo que
// não está aqui nem no arquivo falha nos testes.
var outside = map[string]string{
	"noTeamAccounts": "só existe nos times",
	"noBoardMovers":  "só existe nos times",
	// Na organização, os tempos e tamanhos ficam em Tempos e limites e dependem das
	// máquinas da instalação.
	"limits.idleSuspend": "tempos e limites", "limits.doneSuspend": "tempos e limites", "limits.doneKeep": "tempos e limites",
	"limits.keepSuspended": "tempos e limites", "limits.keepOnMax": "tempos e limites", "limits.agentTokenTTL": "tempos e limites",
	"limits.printKeep": "tempos e limites", "limits.sizes": "tempos e limites",
}

// Rules são os nomes das regras do arquivo, na ordem em que o domínio as declara.
var Rules = sync.OnceValue(func() []string {
	return slices.DeleteFunc(names("", reflect.TypeFor[cp.SecurityRules]()), func(name string) bool { return outside[name] != "" })
})

func names(prefix string, t reflect.Type) (out []string) {
	for f := range t.Fields() {
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		switch {
		case f.Anonymous:
			out = append(out, names(prefix, f.Type)...)
		case f.Type.Kind() == reflect.Struct:
			out = append(out, names(prefix+name+".", f.Type)...)
		default:
			out = append(out, prefix+name)
		}
	}
	return out
}

// Document é o arquivo.
type Document struct {
	Format  string `json:"format"`
	Version int    `json:"version"`
	Scope   string `json:"scope"`
	// Rules são as regras, com os nomes e a forma da API.
	Rules map[string]any `json:"rules"`
}

// values são regras pelo nome, cada uma no JSON dela.
type values map[string]json.RawMessage

// File é um arquivo lido e conferido.
type File struct {
	values values
	// onlyCloses deixa como está a regra que o arquivo afrouxaria: é o do perfil Restrito,
	// que não sabe se a organização já escolheu um prazo menor que o dele.
	onlyCloses bool
}

// digest resume as regras do arquivo, sem depender de como ele foi escrito.
func (f File) digest() string {
	data, _ := json.Marshal(f.values) // já é JSON, e os nomes saem em ordem
	if f.onlyCloses {
		data = append(data, "só fecha"...)
	}
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

// unknown é a recusa do que esta versão não conhece: ignorá-lo faria a pessoa crer que
// uma regra vale.
const unknown = "regra desconhecida; confira o nome ou se o arquivo veio de uma versão mais nova da plataforma"

func refuse(where, format string, args ...any) error {
	return fmt.Errorf("%w: %s: %s", cp.ErrInvalidInput, where, fmt.Sprintf(format, args...))
}

// Parse lê o arquivo. O que ele não entende recusa o arquivo inteiro, dizendo onde.
func Parse(data []byte) (File, error) {
	if len(data) > MaxSize {
		return File{}, refuse("arquivo", "passa de %d KB", MaxSize>>10)
	}
	if !utf8.Valid(data) {
		return File{}, refuse("arquivo", "não está em UTF-8")
	}
	var whole json.RawMessage
	if err := json.Unmarshal(data, &whole); err != nil {
		line := bytes.Count(data[:offset(err, len(data))], []byte("\n")) + 1
		return File{}, refuse("arquivo", "não é um JSON válido, perto da linha %d", line)
	}
	found := values{}
	if err := walk(whole, "", found); err != nil {
		return File{}, err
	}
	if err := header(found); err != nil {
		return File{}, err
	}
	out := File{values: values{}}
	for _, path := range sorted(found) {
		name, ok := strings.CutPrefix(path, "rules.")
		switch {
		case outside[name] != "":
			return File{}, refuse(path, "não vai no arquivo da organização: %s", outside[name])
		case path == "rules" || isGroup(path):
			return File{}, refuse(path, "era esperado um objeto")
		case !ok || !slices.Contains(Rules(), name):
			return File{}, refuse(shorten(path), unknown)
		}
		value, err := check(name, found[path])
		if err != nil {
			return File{}, err
		}
		out.values[name] = value
	}
	if len(out.values) == 0 {
		return File{}, refuse("rules", "o arquivo não tem nenhuma regra")
	}
	return out, nil
}

// header confere e tira de found o que identifica o arquivo.
func header(found values) error {
	var format, scope string
	var version int
	if json.Unmarshal(found["format"], &format) != nil || format != Format {
		return refuse("format", "este arquivo não é uma política da plataforma; o esperado é %q", Format)
	}
	if json.Unmarshal(found["version"], &version) != nil || version < 1 {
		return refuse("version", "informe a versão do formato, como %d", Version)
	}
	if version > Version {
		return refuse("version", "o arquivo é da versão %d, e esta plataforma lê até a %d; atualize a plataforma", version, Version)
	}
	if json.Unmarshal(found["scope"], &scope) != nil || scope != Organization {
		return refuse("scope", "só se aplica aqui a política da organização: %q", Organization)
	}
	for _, name := range []string{"format", "version", "scope"} {
		delete(found, name)
	}
	return nil
}

// offset é onde está o erro de sintaxe; sem ele, o fim.
func offset(err error, end int) int {
	var syntax *json.SyntaxError
	if errors.As(err, &syntax) {
		return min(int(syntax.Offset), end)
	}
	return end
}

// walk anota em out cada valor do objeto pelo caminho dele. O pacote json aceitaria
// em silêncio um campo repetido, ficando com o último, e um nome com outras
// maiúsculas: aqui, o que a pessoa lê no arquivo é o que se aplica. object já foi
// conferido como JSON.
func walk(object json.RawMessage, path string, out values) error {
	where := cmp.Or(path, "arquivo")
	dec := json.NewDecoder(bytes.NewReader(object))
	if token, _ := dec.Token(); token != json.Delim('{') {
		return refuse(where, "era esperado um objeto")
	}
	seen := map[string]bool{}
	for dec.More() {
		token, _ := dec.Token()
		name, _ := token.(string)
		at := shorten(name)
		if path != "" {
			at = path + "." + at
		}
		if seen[name] {
			return refuse(at, "aparece duas vezes")
		}
		if seen[name] = true; strings.Contains(name, ".") {
			return refuse(at, "escreva um objeto dentro do outro, sem ponto no nome")
		}
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return refuse(at, "não é um JSON válido")
		}
		// Só desce no que conhece, e é isso que limita o aninhamento. O resto é recusado
		// depois de conferida a versão, que explica um nome desconhecido melhor do que ele.
		if raw[0] != '{' || at != "rules" && !isGroup(at) {
			out[at] = raw
		} else if err := walk(raw, at, out); err != nil {
			return err
		}
	}
	return nil
}

// isGroup diz se o caminho é o de um grupo de regras: "rules.git".
func isGroup(path string) bool {
	return slices.ContainsFunc(Rules(), func(name string) bool { return strings.HasPrefix("rules."+name, path+".") })
}

// check confere o valor de uma regra sozinha, para dizer qual delas está errada, e o
// devolve na forma em que a plataforma o escreve.
func check(name string, raw json.RawMessage) (json.RawMessage, error) {
	where := "rules." + name
	if string(raw) == "null" {
		return nil, refuse(where, "não tem valor; para manter o de agora, tire a regra do arquivo")
	}
	r := factory()
	if err := set(&r, values{name: raw}); err != nil {
		return nil, refuse(where, "o tipo do valor não é o desta regra")
	}
	if err := r.Check(); err != nil {
		return nil, refuse(where, "%s", strings.TrimPrefix(err.Error(), cp.ErrInvalidInput.Error()+": "))
	}
	return complete(flat(r)[name], raw), nil
}

// complete é o valor que o JSON das regras traz ou, se ele o omite por ser vazio, o
// que se escreveu.
func complete(value, raw json.RawMessage) json.RawMessage {
	if value != nil {
		return value
	}
	var out bytes.Buffer
	_ = json.Compact(&out, raw) // já foi lido como JSON
	return out.Bytes()
}

// factory são as regras antes de alguém escolher outras.
func factory() cp.SecurityRules {
	return cp.SecurityRules{APITokens: cp.DefaultAPITokenPolicy, Profiles: cp.DefaultProfilePolicy}
}

// set troca em r só as regras de v.
func set(r *cp.SecurityRules, v values) error {
	data, err := json.Marshal(nest(v))
	if err != nil {
		return err
	}
	return json.Unmarshal(data, r)
}

// nest devolve os nomes com ponto à forma de objetos.
func nest(v values) map[string]any {
	out := map[string]any{}
	for path, value := range v {
		at := out
		parts := strings.Split(path, ".")
		for _, part := range parts[:len(parts)-1] {
			inner, ok := at[part].(map[string]any)
			if !ok {
				inner = map[string]any{}
				at[part] = inner
			}
			at = inner
		}
		at[parts[len(parts)-1]] = value
	}
	return out
}

// flat são as regras que o JSON de r traz: as omitidas são as que ninguém escolheu.
func flat(r cp.SecurityRules) values {
	data, _ := json.Marshal(r) // só números, textos e listas: não falha
	var tree map[string]json.RawMessage
	_ = json.Unmarshal(data, &tree)
	out := values{}
	for _, name := range Rules() {
		at := tree
		parts := strings.Split(name, ".")
		for _, part := range parts[:len(parts)-1] {
			var inner map[string]json.RawMessage
			_ = json.Unmarshal(at[part], &inner)
			at = inner
		}
		if value, ok := at[parts[len(parts)-1]]; ok {
			out[name] = value
		}
	}
	return out
}

// inForce é o que vale de cada regra: a escolha da organização ou, sem ela, o padrão
// da plataforma, que é o perfil Padrão.
func inForce(r cp.SecurityRules) values {
	out := values{}
	chosen := flat(r)
	for name, standard := range Profiles()[Standard].values {
		out[name] = complete(chosen[name], standard)
	}
	return out
}

// Export escreve a política, com o valor de todas as regras: também o das que
// ninguém escolheu, que em outra instalação podem estar diferentes.
func Export(r cp.SecurityRules) Document { return File{values: inForce(r)}.Document() }

// Document é o arquivo para escrever.
func (f File) Document() Document { return Document{Format, Version, Organization, nest(f.values)} }

func sorted(v values) []string {
	out := make([]string, 0, len(v))
	for name := range v {
		out = append(out, name)
	}
	slices.Sort(out)
	return out
}

// shorten contém um nome vindo do arquivo numa mensagem.
func shorten(name string) string {
	const most = 60
	name = strings.ToValidUTF8(strings.Map(func(r rune) rune {
		if cp.HiddenRune(r) || r < ' ' {
			return '?'
		}
		return r
	}, name), "?")
	if runes := []rune(name); len(runes) > most {
		return string(runes[:most]) + "…"
	}
	return name
}
