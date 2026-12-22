package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"remote-agents/internal/agenttoken"
	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/health"
	"remote-agents/internal/controlplane/memstore"
	"remote-agents/internal/httpwatch"
	"remote-agents/internal/logging"
)

func probe(name string, required bool, fn func(context.Context) error) health.Check {
	return health.Check{Name: name, Required: required, Probe: fn}
}

func TestProntidao(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		up := func(context.Context) error { return nil }
		down := func(context.Context) error { return errors.New("dial tcp 10.0.0.9: recusado") }
		slow := func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() }
		quiet := slog.New(slog.DiscardHandler)
		for name, tt := range map[string]struct {
			db, vault func(context.Context) error
			status    int
			body      string
		}{
			"tudo no ar":  {up, up, 200, `{"status":"ok","checks":{"database":"ok","vault":"ok"}}`},
			"banco fora":  {down, up, 503, `{"status":"unavailable","checks":{"database":"unavailable","vault":"ok"}}`},
			"banco lento": {slow, up, 503, `{"status":"unavailable","checks":{"database":"unavailable","vault":"ok"}}`},
			"cofre fora":  {up, down, 200, `{"status":"degraded","checks":{"database":"ok","vault":"unavailable"}}`},
			"cofre lento": {up, slow, 200, `{"status":"degraded","checks":{"database":"ok","vault":"unavailable"}}`},
		} {
			checker := health.New(quiet, probe("database", true, tt.db), probe("vault", false, tt.vault))
			checker.Timeout = 20 * time.Millisecond
			srv := New(Config{}, testServices(cp.Config{AgentKeys: agenttoken.Keys{Current: testKey}}, memstore.New(), nil, nil), nil, &fakeRelay{}, quiet, HealthRoutes{Checker: checker})
			get := func(path string) (int, string) {
				rec := httptest.NewRecorder()
				srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
				return rec.Code, strings.TrimSpace(rec.Body.String())
			}
			if status, body := get("/api/readyz"); status != tt.status || body != tt.body {
				t.Errorf("%s: %d %s", name, status, body)
			}
			// O processo está vivo: reiniciá-lo não traria a dependência de volta.
			if status, body := get("/api/healthz"); status != 200 || body != "ok" {
				t.Errorf("%s, healthz: %d %s", name, status, body)
			}
		}
	})
}

// Do pedido ao que ele causou em segundo plano, o número é o mesmo.
func TestRegistrosLevamONumeroDoPedido(t *testing.T) {
	var out bytes.Buffer
	log, err := logging.New(&out, func(name string) string {
		return map[string]string{logging.FormatEnv: "json", logging.LevelEnv: "debug"}[name]
	})
	if err != nil {
		t.Fatal(err)
	}
	const id = "0b9f1b1e-6f0a-4f5e-9c3b-2f8f0f1f2a3b"
	var background cp.Background
	srv := New(Config{Observe: func(httpwatch.Exchange) {}}, testServices(cp.Config{AgentKeys: agenttoken.Keys{Current: testKey}}, memstore.New(), nil, nil), nil, &fakeRelay{}, log)
	mux := srv.Handler()
	r := httptest.NewRequest(http.MethodGet, "/api/healthz", nil)
	r.Header.Set(requestIDHeader, id)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, r)
	ctx, cancel := context.WithCancel(logging.WithRequestID(context.Background(), id))
	cancel() // o pedido acabou
	background.GoFrom(ctx, time.Minute, func(ctx context.Context) { log.InfoContext(ctx, "em segundo plano", "cancelado", ctx.Err() != nil) })
	background.Wait()
	if rec.Header().Get(requestIDHeader) != id {
		t.Errorf("cabeçalho: %v", rec.Header())
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("registros: %v", lines)
	}
	for _, line := range lines {
		var entry map[string]any
		if err := json.Unmarshal([]byte(line), &entry); err != nil || entry["pedido"] != id || entry["cancelado"] == true {
			t.Errorf("%v: %s", err, line)
		}
	}
}
