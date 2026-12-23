package preview

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"slices"
	"strings"
)

// Tipos de ticket: o do link vale um minuto; o do cookie, horas.
const (
	kindLink   = "link"
	kindCookie = "cookie"
)

// ticket diz quem pode abrir qual porta de qual sandbox, até quando.
type ticket struct {
	Kind    string `json:"k"`
	User    string `json:"u"`
	Login   string `json:"l"` // o login no navegador: o acesso acaba com ele
	Sandbox string `json:"s"` // ou o convite, no endereço de um
	Port    int    `json:"p"`
	Expires int64  `json:"e"` // segundos Unix
	// Once identifica o link que só serve uma vez.
	Once string `json:"o,omitempty"`
}

// sign codifica o ticket com HMAC-SHA256. A chave é derivada só para o preview:
// um ticket não serve em nenhum outro lugar que use a mesma chave mestra.
func (p *Proxy) sign(t ticket) string {
	body, _ := json.Marshal(t) // só campos simples: não falha
	encoded := base64.RawURLEncoding.EncodeToString(body)
	return encoded + "." + base64.RawURLEncoding.EncodeToString(mac(p.cfg.Keys.Current, encoded))
}

func mac(key []byte, data string) []byte {
	derive := hmac.New(sha256.New, key)
	derive.Write([]byte("remote-agents preview v1"))
	m := hmac.New(sha256.New, derive.Sum(nil))
	m.Write([]byte(data))
	return m.Sum(nil)
}

// open confere a assinatura, o tipo, o endereço e a validade do ticket.
func (p *Proxy) open(value, kind, sandboxID string, port int) (ticket, bool) {
	encoded, sig, ok := strings.Cut(value, ".")
	if !ok {
		return ticket{}, false
	}
	got, err := base64.RawURLEncoding.DecodeString(sig)
	if err != nil || !slices.ContainsFunc(p.cfg.Keys.All(), func(key []byte) bool { return hmac.Equal(got, mac(key, encoded)) }) {
		return ticket{}, false
	}
	raw, err := base64.RawURLEncoding.DecodeString(encoded)
	var t ticket
	if err != nil || json.Unmarshal(raw, &t) != nil {
		return ticket{}, false
	}
	if t.Kind != kind || t.User == "" || t.Login == "" || t.Sandbox != sandboxID || t.Port != port || p.now().Unix() >= t.Expires {
		return ticket{}, false
	}
	return t, true
}
