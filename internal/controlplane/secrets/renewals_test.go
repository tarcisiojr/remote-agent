package secrets

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
)

func TestResultadoDeCadaRenovacao(t *testing.T) {
	status := http.StatusServiceUnavailable
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(status) }))
	defer ts.Close()
	vault := NewVault(ts.URL, "tok")
	var got []bool
	vault.WatchRenewals(func(ok bool) { got = append(got, ok) })
	ctx, cancel := context.WithCancel(context.Background())
	if err := vault.Renew(ctx); err == nil {
		t.Error("o erro continua chegando a quem renova")
	}
	status = http.StatusNoContent
	_, _ = vault.Read(ctx, "a") // só a renovação interessa
	if err := vault.Renew(ctx); err != nil {
		t.Error(err)
	}
	ts.Close()
	_ = vault.Renew(ctx)
	cancel()
	_ = vault.Renew(ctx) // o processo está parando: não é falha
	if want := []bool{false, true, false}; !slices.Equal(got, want) {
		t.Errorf("renovações: %v, esperado %v", got, want)
	}
}
