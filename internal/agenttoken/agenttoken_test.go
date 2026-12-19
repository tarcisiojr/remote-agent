package agenttoken

import (
	"errors"
	"strings"
	"testing"
	"time"
)

var key = []byte(strings.Repeat("k", MinKeySize))

func TestEmiteEVerifica(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	tok, err := Issue(key, "sbx-a1", time.Hour, now)
	if err != nil {
		t.Fatal(err)
	}
	id, err := Verify(key, tok, now.Add(59*time.Minute))
	if err != nil || id != "sbx-a1" {
		t.Fatalf("Verify = %q, %v", id, err)
	}
}

func TestRecusaTokensInvalidos(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	tok, _ := Issue(key, "sbx-a1", time.Hour, now)
	other := []byte(strings.Repeat("x", MinKeySize))
	parts := strings.Split(tok, ".")
	forged := strings.Join([]string{parts[0], "sbx-b2", parts[2], parts[3]}, ".")

	tests := []struct {
		name  string
		key   []byte
		token string
		at    time.Time
		want  error
	}{
		{"expirado", key, tok, now.Add(time.Hour), ErrExpired},
		{"outra chave", other, tok, now, ErrInvalid},
		{"id trocado", key, forged, now, ErrInvalid},
		{"formato errado", key, "abc", now, ErrInvalid},
		{"versão errada", key, "v2" + tok[2:], now, ErrInvalid},
		{"validade não numérica", key, "v1.sbx-a1.xx." + parts[3], now, ErrInvalid},
		{"chave fraca", []byte("curta"), tok, now, ErrWeakKey},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := Verify(tt.key, tt.token, tt.at); !errors.Is(err, tt.want) {
				t.Fatalf("erro = %v, esperado %v", err, tt.want)
			}
		})
	}
}

func TestValidadeNaoNumericaComAssinaturaValida(t *testing.T) {
	payload := "v1.sbx-a1.xx"
	if _, err := Verify(key, payload+"."+sign(key, payload), time.Now()); !errors.Is(err, ErrInvalid) {
		t.Fatalf("erro = %v", err)
	}
}

func TestIssueValidaEntrada(t *testing.T) {
	if _, err := Issue([]byte("curta"), "sbx", time.Hour, time.Now()); !errors.Is(err, ErrWeakKey) {
		t.Fatalf("chave fraca: %v", err)
	}
	if _, err := Issue(key, "Sbx_Invalido", time.Hour, time.Now()); !errors.Is(err, ErrInvalid) {
		t.Fatalf("id inválido: %v", err)
	}
}
