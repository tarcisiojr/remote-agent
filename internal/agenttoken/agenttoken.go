// Package agenttoken emite e verifica o que identifica cada agentd na plataforma.
//
// Há duas coisas:
//
//   - O token diz ao Relay de qual sandbox é a chamada. Vale pouco e é conferido
//     sem consultar ninguém: é assinado com HMAC-SHA256 e amarrado a uma sandbox.
//   - A credencial de renovação (credential.go) troca-se por um token novo.
//
// Formato do token: v2.<tipo>.<chave>.<sandboxID>.<emitidoEmMs>.<expiraEmUnix>.<assinatura>
//
// Exemplo:
//
//	keys := agenttoken.Keys{Current: key}
//	tok, _ := keys.Issue(agenttoken.Access, "sbx-a1b2", time.Hour, time.Now())
//	claims, err := keys.Verify(tok, time.Now()) // claims.SandboxID == "sbx-a1b2"
package agenttoken

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"remote-agents/internal/protocol"
)

// MinKeySize é o tamanho mínimo da chave HMAC, em bytes.
const MinKeySize = 32

// Leeway é a diferença tolerada entre os relógios de quem emite e de quem confere.
const Leeway = 30 * time.Second

// MaxAccessTTL é o maior prazo de um token de acesso: passado ele, uma revogação
// já pode ser esquecida.
const MaxAccessTTL = 24 * time.Hour

var (
	// ErrInvalid indica token malformado ou com assinatura inválida.
	ErrInvalid = errors.New("token de agente inválido")
	// ErrExpired indica token vencido.
	ErrExpired = errors.New("token de agente expirado")
	// ErrWeakKey indica chave HMAC curta demais.
	ErrWeakKey = errors.New("chave de assinatura curta demais")
)

// Kind diz de onde veio um token.
type Kind string

const (
	// Access é o que a renovação entrega.
	Access Kind = "a"
	// Boot é o que vai no ambiente do container. Deixa de valer quando a sandbox
	// renova: só serve a um agentd que não sabe renovar.
	Boot Kind = "b"
	// Editor é o do editor no navegador, com o id dele no lugar do da sandbox. Só abre a
	// conexão com o Relay: não alcança as ferramentas, o git nem as variáveis dela.
	Editor Kind = "e"
)

// Keys são as chaves da plataforma. Previous só confere, enquanto dura uma troca.
type Keys struct{ Current, Previous []byte }

// Check recusa chaves curtas demais.
func (k Keys) Check() error {
	if len(k.Current) < MinKeySize || len(k.Previous) > 0 && len(k.Previous) < MinKeySize {
		return fmt.Errorf("%w: são ao menos %d bytes", ErrWeakKey, MinKeySize)
	}
	return nil
}

// All são as chaves aceitas, a atual primeiro.
func (k Keys) All() [][]byte {
	if len(k.Previous) == 0 {
		return [][]byte{k.Current}
	}
	return [][]byte{k.Current, k.Previous}
}

// Claims é o que um token conferido diz.
type Claims struct {
	SandboxID string
	Kind      Kind
	// IssuedAt é zero nos tokens das versões que não o informavam.
	IssuedAt  time.Time
	ExpiresAt time.Time
}

// Issue emite um token para a sandbox, válido por ttl a partir de now.
func (k Keys) Issue(kind Kind, sandboxID string, ttl time.Duration, now time.Time) (string, error) {
	if err := k.Check(); err != nil {
		return "", err
	}
	if !protocol.ValidID(sandboxID) {
		return "", fmt.Errorf("%w: id de sandbox %q", ErrInvalid, sandboxID)
	}
	if kind != Boot && ttl > MaxAccessTTL {
		return "", fmt.Errorf("%w: validade de %s, acima de %s", ErrInvalid, ttl, MaxAccessTTL)
	}
	payload := strings.Join([]string{
		"v2", string(kind), keyID(k.Current), sandboxID,
		strconv.FormatInt(now.UnixMilli(), 10), strconv.FormatInt(now.Add(ttl).Unix(), 10),
	}, ".")
	return payload + "." + sign(k.Current, payload), nil
}

// CurrentID reconhece a chave que assina hoje.
func (k Keys) CurrentID() string { return keyID(k.Current) }

// Knows diz se a chave deste id ainda é aceita.
func (k Keys) Knows(id string) bool {
	return id == keyID(k.Current) || len(k.Previous) > 0 && id == keyID(k.Previous)
}

// Fingerprints são as impressões da chave atual e da anterior (vazia sem ela),
// para perceber que a chave mudou. Saem de um HMAC com rótulo próprio: quem as lê
// não ganha nada além do que um token assinado já dá para testar uma chave.
func (k Keys) Fingerprints() (current, previous string) {
	current = fingerprint(k.Current)
	if len(k.Previous) > 0 {
		previous = fingerprint(k.Previous)
	}
	return current, previous
}

func fingerprint(key []byte) string { return sign(key, "remote-agents key fingerprint v1") }

// Verify confere assinatura e validade e devolve o que o token diz.
func (k Keys) Verify(token string, now time.Time) (Claims, error) {
	if err := k.Check(); err != nil {
		return Claims{}, err
	}
	parts := strings.Split(token, ".")
	var c Claims
	var expires string
	switch {
	case len(parts) == 7 && parts[0] == "v2":
		issued, err := strconv.ParseInt(parts[4], 10, 64)
		c = Claims{SandboxID: parts[3], Kind: Kind(parts[1]), IssuedAt: time.UnixMilli(issued)}
		if expires = parts[5]; err != nil || c.Kind != Access && c.Kind != Boot && c.Kind != Editor {
			return Claims{}, ErrInvalid
		}
	// v1.<sandboxID>.<expiraEmUnix>.<assinatura>: só existe no ambiente das
	// sandboxes criadas antes da renovação.
	case len(parts) == 4 && parts[0] == "v1":
		c, expires = Claims{SandboxID: parts[1], Kind: Boot}, parts[2]
	default:
		return Claims{}, ErrInvalid
	}
	payload, signature := cutLast(token)
	if !protocol.ValidID(c.SandboxID) || !k.signed(payload, signature, func(key []byte) bool {
		return parts[0] == "v1" || parts[2] == keyID(key)
	}) {
		return Claims{}, ErrInvalid
	}
	exp, err := strconv.ParseInt(expires, 10, 64)
	if err != nil {
		return Claims{}, ErrInvalid
	}
	c.ExpiresAt = time.Unix(exp, 0)
	if c.Expired(now) {
		return Claims{}, ErrExpired
	}
	return c, nil
}

// Expired diz se o token já não vale, com a tolerância entre relógios.
func (c Claims) Expired(now time.Time) bool { return !now.Before(c.ExpiresAt.Add(Leeway)) }

// signed diz se uma das chaves escolhidas por use assinou payload.
func (k Keys) signed(payload, signature string, use func(key []byte) bool) bool {
	for _, key := range k.All() {
		if use(key) && hmac.Equal([]byte(signature), []byte(sign(key, payload))) {
			return true
		}
	}
	return false
}

func cutLast(token string) (payload, signature string) {
	i := strings.LastIndexByte(token, '.')
	return token[:i], token[i+1:]
}

// keyID reconhece a chave sem revelá-la.
func keyID(key []byte) string {
	sum := sha256.Sum256(append([]byte("remote-agents key id\n"), key...))
	return hex.EncodeToString(sum[:4])
}

func sign(key []byte, payload string) string {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(payload))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}
