package health

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func check(name string, required bool, err *error) Check {
	return Check{Name: name, Required: required, Probe: func(context.Context) error { return *err }}
}

func TestEstadoDeCadaDependencia(t *testing.T) {
	down := errors.New("dial tcp 10.0.0.9:5432: senha incorreta para ana")
	tests := []struct {
		name      string
		db, vault error
		want      string
	}{
		{"tudo no ar", nil, nil, OK},
		{"banco fora", down, nil, Unavailable},
		{"cofre fora", nil, down, Degraded},
		{"os dois fora", down, down, Unavailable},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var logs bytes.Buffer
			got := New(slog.New(slog.NewTextHandler(&logs, nil)), check("database", true, &tt.db), check("vault", false, &tt.vault)).Report()
			if got.Status != tt.want || (got.Checks["database"] == OK) != (tt.db == nil) || (got.Checks["vault"] == OK) != (tt.vault == nil) {
				t.Errorf("%+v", got)
			}
			// O motivo serve a quem opera e não sai na resposta pública.
			body, _ := json.Marshal(got)
			if strings.Contains(string(body), "10.0.0.9") || strings.Contains(logs.String(), "10.0.0.9") != (tt.want != OK) {
				t.Errorf("resposta %s, registros %s", body, logs.String())
			}
		})
	}
}

func TestDependenciaLentaNaoSeguraAResposta(t *testing.T) {
	free := make(chan struct{})
	var calls atomic.Int32
	c := New(slog.New(slog.DiscardHandler), Check{Name: "database", Required: true, Probe: func(context.Context) error {
		calls.Add(1)
		<-free // ignora o prazo
		return nil
	}})
	c.Timeout, c.TTL = 20*time.Millisecond, 0
	start := time.Now()
	for range 3 {
		if got := c.Report(); got.Status != Unavailable {
			t.Fatalf("%+v", got)
		}
	}
	if took := time.Since(start); took > 15*time.Second || calls.Load() != 1 {
		t.Fatalf("%s, %d conferências: a que ficou presa não pode se acumular", took, calls.Load())
	}
	close(free)
	for end := time.Now().Add(15 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if c.Report().Status == OK {
			return
		}
	}
	t.Error("não voltou depois que a dependência respondeu")
}

func TestResultadoValePorAlgunsSegundos(t *testing.T) {
	var calls atomic.Int32
	c := New(slog.New(slog.DiscardHandler), Check{Name: "database", Probe: func(context.Context) error { calls.Add(1); return nil }})
	var wg sync.WaitGroup
	for range 50 {
		wg.Go(func() { c.Report() })
	}
	wg.Wait()
	if calls.Load() != 1 {
		t.Errorf("%d conferências para 50 pedidos", calls.Load())
	}
}

func TestRegistraSoAsMudancas(t *testing.T) {
	var logs bytes.Buffer
	var err error
	c := New(slog.New(slog.NewTextHandler(&logs, nil)), check("relay", false, &err))
	c.TTL = 0
	c.Report()
	err = errors.New("fora")
	c.Report()
	c.Report()
	err = nil
	c.Report()
	if got := logs.String(); strings.Count(got, "\n") != 2 || !strings.Contains(got, "fora do ar") || !strings.Contains(got, "de volta") {
		t.Errorf("registros: %s", got)
	}
}
