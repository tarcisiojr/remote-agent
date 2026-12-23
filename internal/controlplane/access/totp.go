package access

import (
	"crypto/hmac"
	"crypto/sha1" //nolint:gosec // o SHA-1 é o do RFC 6238, e o único que todo aplicativo de códigos entende
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"fmt"
	"net/url"
	"strings"
	"time"
)

// Os parâmetros do RFC 6238 que os aplicativos usam quando ninguém diz outros.
const (
	totpPeriod = 30 * time.Second
	totpDigits = 6
	totpKey    = 20 // bytes, o tamanho que o RFC 4226 recomenda
	// totpDrift é quantos passos o relógio do celular pode estar adiantado ou atrasado.
	totpDrift = 1
)

var totpEncoding = base32.StdEncoding.WithPadding(base32.NoPadding)

func totpStep(at time.Time) int64 { return at.Unix() / int64(totpPeriod/time.Second) }

// totpCode é o código de um passo.
func totpCode(key []byte, step int64) string {
	var counter [8]byte
	binary.BigEndian.PutUint64(counter[:], uint64(step))
	mac := hmac.New(sha1.New, key)
	mac.Write(counter[:])
	sum := mac.Sum(nil)
	at := sum[len(sum)-1] & 0xf
	return fmt.Sprintf("%0*d", totpDigits, (binary.BigEndian.Uint32(sum[at:])&0x7fffffff)%1_000_000)
}

// matchTOTP acha de que passo é o código. Olha todos, para o tempo não dizer qual era.
func matchTOTP(secret, code string, now time.Time) (step int64, ok bool) {
	key, err := totpEncoding.DecodeString(secret)
	if err != nil || len(key) == 0 {
		return 0, false
	}
	for s := totpStep(now) - totpDrift; s <= totpStep(now)+totpDrift; s++ {
		if subtle.ConstantTimeCompare([]byte(totpCode(key, s)), []byte(code)) == 1 {
			step, ok = s, true
		}
	}
	return step, ok
}

// totpURI é o endereço que o QR code leva ao aplicativo.
func totpURI(issuer, account, secret string) string {
	query := url.Values{"secret": {secret}, "issuer": {issuer}, "algorithm": {"SHA1"}, "digits": {fmt.Sprint(totpDigits)}, "period": {fmt.Sprint(int(totpPeriod / time.Second))}}
	// Alguns aplicativos mostrariam o "+" que Encode põe no lugar do espaço.
	return "otpauth://totp/" + url.PathEscape(issuer) + ":" + url.PathEscape(account) + "?" + strings.ReplaceAll(query.Encode(), "+", "%20")
}
