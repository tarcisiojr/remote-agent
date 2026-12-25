package agenttoken

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

var (
	keys  = Keys{Current: []byte(strings.Repeat("k", MinKeySize))}
	other = Keys{Current: []byte(strings.Repeat("x", MinKeySize))}
	// swapped é a plataforma no meio da troca de keys por other.
	swapped = Keys{Current: other.Current, Previous: keys.Current}
	now     = time.Unix(1_800_000_000, 0)
)

// v1 é um token de antes da renovação.
func v1(k Keys, id string, exp time.Time) string {
	payload := fmt.Sprintf("v1.%s.%d", id, exp.Unix())
	return payload + "." + sign(k.Current, payload)
}

func TestEmiteEVerifica(t *testing.T) {
	for _, kind := range []Kind{Access, Boot, Editor} {
		tok, err := keys.Issue(kind, "sbx-a1", time.Hour, now)
		if err != nil {
			t.Fatal(err)
		}
		c, err := keys.Verify(tok, now.Add(59*time.Minute))
		if err != nil || c.SandboxID != "sbx-a1" || c.Kind != kind || !c.IssuedAt.Equal(now) || !c.ExpiresAt.Equal(now.Add(time.Hour)) {
			t.Fatalf("Verify = %+v, %v", c, err)
		}
	}
}

func TestTokenDeAntesDaRenovacaoContinuaValendo(t *testing.T) {
	c, err := swapped.Verify(v1(keys, "sbx-a1", now.Add(time.Hour)), now)
	if err != nil || c.SandboxID != "sbx-a1" || c.Kind != Boot || !c.IssuedAt.IsZero() {
		t.Fatalf("%+v %v", c, err)
	}
	if _, err := keys.Verify(v1(keys, "sbx-a1", now.Add(-time.Hour)), now); !errors.Is(err, ErrExpired) {
		t.Fatalf("vencido: %v", err)
	}
}

func TestTrocaDaChave(t *testing.T) {
	old, _ := keys.Issue(Access, "sbx-a1", time.Hour, now)
	fresh, _ := swapped.Issue(Access, "sbx-a1", time.Hour, now)
	for _, tt := range []struct {
		name  string
		keys  Keys
		token string
		want  error
	}{
		{"o antigo durante a troca", swapped, old, nil},
		{"o novo durante a troca", swapped, fresh, nil},
		{"o antigo depois dela", other, old, ErrInvalid},
		{"o novo depois dela", other, fresh, nil},
		{"o novo em quem ainda não trocou", keys, fresh, ErrInvalid},
		// Quem sobe primeiro pode aceitar a nova antes de usá-la.
		{"o novo em quem a aceita como anterior", Keys{Current: keys.Current, Previous: other.Current}, fresh, nil},
	} {
		if _, err := tt.keys.Verify(tt.token, now); !errors.Is(err, tt.want) {
			t.Errorf("%s: %v", tt.name, err)
		}
	}
	if !swapped.Knows(keys.CurrentID()) || !swapped.Knows(other.CurrentID()) || other.Knows(keys.CurrentID()) || other.Knows("") {
		t.Error("ids das chaves")
	}
}

func TestRecusaTokensInvalidos(t *testing.T) {
	tok, _ := keys.Issue(Access, "sbx-a1", time.Hour, now)
	parts := strings.Split(tok, ".")
	// with troca um campo; signed também refaz a assinatura.
	with := func(i int, v string, signed bool) string {
		p := append([]string{}, parts...)
		p[i] = v
		payload := strings.Join(p[:6], ".")
		if signed {
			p[6] = sign(keys.Current, payload)
		}
		return payload + "." + p[6]
	}
	for _, tt := range []struct {
		name  string
		keys  Keys
		token string
		at    time.Time
		want  error
	}{
		{"na tolerância entre os relógios", keys, tok, now.Add(time.Hour + Leeway - time.Second), nil},
		{"expirado", keys, tok, now.Add(time.Hour + Leeway), ErrExpired},
		{"outra chave", other, tok, now, ErrInvalid},
		{"sandbox trocada", keys, with(3, "sbx-b2", false), now, ErrInvalid},
		{"tipo trocado", keys, with(1, "b", false), now, ErrInvalid},
		{"tipo desconhecido", keys, with(1, "z", true), now, ErrInvalid},
		{"id inválido", keys, with(3, "Sbx_1", true), now, ErrInvalid},
		{"emissão não numérica", keys, with(4, "x", true), now, ErrInvalid},
		{"validade não numérica", keys, with(5, "x", true), now, ErrInvalid},
		{"formato errado", keys, "abc", now, ErrInvalid},
		{"vazio", keys, "", now, ErrInvalid},
		{"versão errada", keys, "v3" + tok[2:], now, ErrInvalid},
		{"chave fraca", Keys{Current: []byte("curta")}, tok, now, ErrWeakKey},
		{"chave anterior fraca", Keys{Current: keys.Current, Previous: []byte("curta")}, tok, now, ErrWeakKey},
	} {
		if _, err := tt.keys.Verify(tt.token, tt.at); !errors.Is(err, tt.want) {
			t.Errorf("%s: %v, esperado %v", tt.name, err, tt.want)
		}
	}
}

func TestEmissaoValidaAEntrada(t *testing.T) {
	weak := Keys{Current: []byte("curta")}
	if _, err := weak.Issue(Access, "sbx", time.Hour, now); !errors.Is(err, ErrWeakKey) {
		t.Errorf("chave fraca: %v", err)
	}
	if _, err := weak.NewCredential("sbx", 1); !errors.Is(err, ErrWeakKey) {
		t.Errorf("credencial com chave fraca: %v", err)
	}
	if _, err := keys.Issue(Access, "Sbx_Invalido", time.Hour, now); !errors.Is(err, ErrInvalid) {
		t.Errorf("id inválido: %v", err)
	}
	if _, err := keys.NewCredential("Sbx_Invalido", 1); !errors.Is(err, ErrInvalid) {
		t.Errorf("credencial com id inválido: %v", err)
	}
	// Uma revogação é esquecida depois desse prazo: nada pode durar mais que ela.
	if _, err := keys.Issue(Editor, "wed-1", MaxAccessTTL+time.Second, now); !errors.Is(err, ErrInvalid) {
		t.Errorf("o do editor também tem prazo máximo: %v", err)
	}
	if _, err := keys.Issue(Access, "sbx", MaxAccessTTL+time.Second, now); !errors.Is(err, ErrInvalid) {
		t.Errorf("validade longa demais: %v", err)
	}
}

func TestCredencial(t *testing.T) {
	a, err := keys.NewCredential("sbx-a1", 7)
	b, _ := keys.NewCredential("sbx-a1", 7)
	if err != nil || a == b || HashCredential(a) == HashCredential(b) || strings.Contains(HashCredential(a), a) {
		t.Fatalf("cada credencial é única: %v", err)
	}
	if id, n, ok := ParseCredential(a); !ok || id != "sbx-a1" || n != 7 {
		t.Fatalf("%q %d %v", id, n, ok)
	}
	if !keys.Genuine(a) || !swapped.Genuine(a) || other.Genuine(a) || keys.Genuine(strings.Replace(a, ".7.", ".8.", 1)) {
		t.Error("autenticidade")
	}
	for _, bad := range []string{"", "r1", "r2" + a[2:], strings.Replace(a, "sbx-a1", "Sbx", 1), strings.Replace(a, ".7.", ".x.", 1), strings.Replace(a, ".7.", ".0.", 1)} {
		if _, _, ok := ParseCredential(bad); ok {
			t.Errorf("aceitou %q", bad)
		}
	}
	// Uma credencial não serve de token.
	if _, err := keys.Verify(a, now); !errors.Is(err, ErrInvalid) {
		t.Errorf("credencial como token: %v", err)
	}
}

func TestImpressaoDaChave(t *testing.T) {
	a, b := []byte(strings.Repeat("a", 32)), []byte(strings.Repeat("b", 32))
	current, previous := Keys{Current: a}.Fingerprints()
	if current == "" || previous != "" || strings.Contains(current, string(a)) {
		t.Errorf("%q %q", current, previous)
	}
	if next, old := (Keys{Current: b, Previous: a}).Fingerprints(); old != current || next == current {
		t.Errorf("a mesma chave tem sempre a mesma impressão: %q %q", next, old)
	}
}
