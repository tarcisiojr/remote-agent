package cptest

import (
	"crypto/hmac"
	"crypto/sha1" //nolint:gosec // o SHA-1 é o do RFC 6238
	"encoding/base32"
	"encoding/binary"
	"fmt"
	"testing"
	"time"
)

// TOTP faz o papel do aplicativo de códigos: o código da chave neste instante. Não usa o
// código da plataforma, para um erro nele não passar despercebido.
func TOTP(t *testing.T, secret string, at time.Time) string {
	t.Helper()
	key, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(secret)
	if err != nil {
		t.Fatal(err)
	}
	mac := hmac.New(sha1.New, key)
	_ = binary.Write(mac, binary.BigEndian, at.Unix()/30)
	sum := mac.Sum(nil)
	offset := sum[19] & 15
	return fmt.Sprintf("%06d", (binary.BigEndian.Uint32(sum[offset:offset+4])&^(1<<31))%1000000)
}
