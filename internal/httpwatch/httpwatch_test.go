package httpwatch

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/coder/websocket"
)

// watch atende um pedido e devolve o que foi observado e registrado.
func watch(t *testing.T, mux http.Handler, r *http.Request) (Exchange, string) {
	t.Helper()
	var got []Exchange
	var logs bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	func() {
		defer func() { _ = recover() }()
		Watch(mux, log, func(e Exchange) { got = append(got, e) }).ServeHTTP(httptest.NewRecorder(), r)
	}()
	if len(got) != 1 {
		t.Fatalf("observações: %+v", got)
	}
	return got[0], logs.String()
}

func TestObservaRotaSemDadosDoPedido(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/sandboxes/{id}", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) })
	mux.HandleFunc("/sem-metodo", func(http.ResponseWriter, *http.Request) {})
	mux.HandleFunc("GET /falha", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusEarlyHints)
		w.WriteHeader(http.StatusBadGateway)
	})
	mux.HandleFunc("GET /panico", func(http.ResponseWriter, *http.Request) { panic(errors.New("x")) })
	tests := []struct {
		target, route string
		status        int
		level         string
	}{
		{"/v1/sandboxes/sbx-segredo?token=abc", "/v1/sandboxes/{id}", 200, "DEBUG"},
		{"/sem-metodo", "/sem-metodo", 200, "DEBUG"},
		{"/falha", "/falha", 502, "WARN"},
		{"/panico", "/panico", 500, "WARN"},
		{"/ana@example.com", "", 404, "DEBUG"},
	}
	for _, tt := range tests {
		e, logs := watch(t, mux, httptest.NewRequest(http.MethodGet, tt.target, nil))
		if e.Route != tt.route || e.Status != tt.status || e.Method != http.MethodGet || e.Upgraded {
			t.Errorf("%s: %+v", tt.target, e)
		}
		if !strings.Contains(logs, "level="+tt.level) || strings.Contains(logs, "segredo") || strings.Contains(logs, "abc") || strings.Contains(logs, "ana@") {
			t.Errorf("%s: registro %q", tt.target, logs)
		}
	}
}

func TestRedirecionamentoEDesistencia(t *testing.T) {
	// O ServeMux redireciona para a barra final: o caminho pedido não pode virar rota.
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/{id}/", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusBadGateway) })
	if e, _ := watch(t, mux, httptest.NewRequest(http.MethodGet, "/v1/sbx-segredo", nil)); e.Route != "/v1/{id}/" || e.Status/100 != 3 {
		t.Errorf("redirecionamento: %+v", e)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	e, logs := watch(t, mux, httptest.NewRequestWithContext(ctx, http.MethodGet, "/v1/x/", nil))
	if e.Status != statusClientGone || !strings.Contains(logs, "level=DEBUG") {
		t.Errorf("quem chamou desistiu: %+v %s", e, logs)
	}
}

func TestWebSocketEFluxoContinuamFuncionando(t *testing.T) {
	done := make(chan Exchange, 2)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /ws", func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		_ = c.Close(websocket.StatusNormalClosure, "")
	})
	mux.HandleFunc("GET /fluxo", func(w http.ResponseWriter, _ *http.Request) {
		w.(http.Flusher).Flush()
		if err := http.NewResponseController(w).Flush(); err != nil {
			t.Error(err)
		}
	})
	ts := httptest.NewServer(Watch(mux, slog.New(slog.DiscardHandler), func(e Exchange) { done <- e }))
	defer ts.Close()
	c, _, err := websocket.Dial(context.Background(), ts.URL+"/ws", nil)
	if err != nil {
		t.Fatal(err)
	}
	_, _, _ = c.Read(context.Background())
	if e := <-done; !e.Upgraded || e.Status != http.StatusSwitchingProtocols {
		t.Errorf("WebSocket: %+v", e)
	}
	resp, err := http.Get(ts.URL + "/fluxo")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if e := <-done; e.Status != http.StatusOK || e.Upgraded {
		t.Errorf("fluxo: %+v", e)
	}
}

func TestSemObservadorSoRegistra(t *testing.T) {
	Watch(http.NotFoundHandler(), slog.New(slog.DiscardHandler), nil).ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))
	rec := &recorder{ResponseWriter: httptest.NewRecorder()}
	if _, _, err := rec.Hijack(); err == nil || rec.upgraded {
		t.Error("sem suporte a Hijack, o erro aparece")
	}
}
