// Package agenttoken emite e verifica os tokens que identificam cada agentd no Relay.
//
// O token é assinado com HMAC-SHA256 e amarra o portador a uma única sandbox:
// um agentd não consegue se apresentar como outra sandbox nem abrir fluxos dela.
//
// Formato: v1.<sandboxID>.<expiraEmUnix>.<assinatura base64url>
//
// Exemplo:
//
//	tok, _ := agenttoken.Issue(key, "sbx-a1b2", 24*time.Hour, time.Now())
//	id, err := agenttoken.Verify(key, tok, time.Now()) // id == "sbx-a1b2"
package agenttoken

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"remote-agents/internal/protocol"
)

const version = "v1"

// MinKeySize é o tamanho mínimo da chave HMAC, em bytes.
const MinKeySize = 32

var (
	// ErrInvalid indica token malformado ou com assinatura inválida.
	ErrInvalid = errors.New("token de agente inválido")
	// ErrExpired indica token vencido.
	ErrExpired = errors.New("token de agente expirado")
	// ErrWeakKey indica chave HMAC curta demais.
	ErrWeakKey = errors.New("chave de assinatura curta demais")
)

// Issue emite um token para a sandbox, válido por ttl a partir de now.
func Issue(key []byte, sandboxID string, ttl time.Duration, now time.Time) (string, error) {
	if len(key) < MinKeySize {
		return "", ErrWeakKey
	}
	if !protocol.ValidID(sandboxID) {
		return "", fmt.Errorf("%w: id de sandbox %q", ErrInvalid, sandboxID)
	}
	payload := version + "." + sandboxID + "." + strconv.FormatInt(now.Add(ttl).Unix(), 10)
	return payload + "." + sign(key, payload), nil
}

// Verify confere assinatura e validade e devolve o id da sandbox do token.
func Verify(key []byte, token string, now time.Time) (string, error) {
	if len(key) < MinKeySize {
		return "", ErrWeakKey
	}
	parts := strings.Split(token, ".")
	if len(parts) != 4 || parts[0] != version || !protocol.ValidID(parts[1]) {
		return "", ErrInvalid
	}
	payload := strings.Join(parts[:3], ".")
	if !hmac.Equal([]byte(parts[3]), []byte(sign(key, payload))) {
		return "", ErrInvalid
	}
	exp, err := strconv.ParseInt(parts[2], 10, 64)
	if err != nil {
		return "", ErrInvalid
	}
	if now.Unix() >= exp {
		return "", ErrExpired
	}
	return parts[1], nil
}

func sign(key []byte, payload string) string {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(payload))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}
