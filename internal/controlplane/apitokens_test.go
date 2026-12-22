package controlplane

import (
	"testing"
	"time"
)

func TestTokenNoCabecalho(t *testing.T) {
	for header, want := range map[string]string{
		"Bearer rat_abc": "rat_abc", "bearer  rat_abc ": "rat_abc", "Bearer\trat_abc": "rat_abc", "Token rat_abc": "rat_abc",
		"rat_abc": "rat_abc", "Token token=rat_abc": "rat_abc", `Token token="rat_abc"`: `rat_abc"`, "Bearer x, Bearer rat_abc": "rat_abc",
		"": "", "Bearer glpat-abc": "", "Basic cmF0XzEyMw==": "", "Bearer RAT_abc": "",
		"Bearer eyJ.abrat_c.x": "", "Bearer a-rat_c": "",
	} {
		if got, ok := APITokenFrom(header); got != want || ok != (want != "") {
			t.Errorf("%q: %q %v, esperado %q", header, got, ok, want)
		}
	}
}

// A validade são dias inteiros, mesmo que o banco devolva a data num fuso que
// adianta o relógio no meio deles.
func TestValidadeNaoSegueOHorarioDeVerao(t *testing.T) {
	zone, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	created := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC) // o horário de verão começa no dia 8
	token := APIToken{CreatedAt: created.In(zone), ExpiresAt: created.AddDate(0, 0, 90).In(zone)}
	if got := (APITokenPolicy{MaxDays: 30}).Expiry(token); !got.Equal(created.Add(30 * 24 * time.Hour)) {
		t.Errorf("venceria em %v", got.UTC())
	}
}
