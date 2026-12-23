package access

import (
	"net/url"
	"testing"
	"time"
)

// Os vetores do apêndice B do RFC 6238, com os seis últimos dígitos.
func TestCodigosDoRFC6238(t *testing.T) {
	secret := totpEncoding.EncodeToString([]byte("12345678901234567890"))
	for at, code := range map[int64]string{
		59: "287082", 1111111109: "081804", 1111111111: "050471", 1234567890: "005924", 2000000000: "279037", 20000000000: "353130",
	} {
		now := time.Unix(at, 0)
		if step, ok := matchTOTP(secret, code, now); !ok || step != at/30 {
			t.Errorf("%d: %d %v", at, step, ok)
		}
		if at < 60 {
			continue // antes de 1970 os passos não têm sentido
		}
		for drift, want := range map[time.Duration]bool{-60 * time.Second: false, -30 * time.Second: true, 30 * time.Second: true, 60 * time.Second: false} {
			if _, ok := matchTOTP(secret, code, now.Add(drift)); ok != want {
				t.Errorf("%d, com o relógio a %s: %v", at, drift, ok)
			}
		}
	}
	for _, broken := range []string{"", "não é base32"} {
		if _, ok := matchTOTP(broken, "000000", time.Unix(59, 0)); ok {
			t.Errorf("chave %q aceita um código", broken)
		}
	}
}

func TestEnderecoDoQRCode(t *testing.T) {
	got := totpURI("Remote Agents (Acme & Cia)", "ana@example.com", "ABC")
	u, err := url.Parse(got)
	if err != nil || u.Scheme != "otpauth" || u.Host != "totp" || u.Path != "/Remote Agents (Acme & Cia):ana@example.com" {
		t.Fatalf("%s %v", got, err)
	}
	q := u.Query()
	if q.Get("secret") != "ABC" || q.Get("issuer") != "Remote Agents (Acme & Cia)" || q.Get("digits") != "6" || q.Get("period") != "30" || q.Get("algorithm") != "SHA1" {
		t.Errorf("%v", q)
	}
}
