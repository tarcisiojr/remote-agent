package relay

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/coder/websocket"

	"remote-agents/internal/agenttoken"
	"remote-agents/internal/httpwatch"
	"remote-agents/internal/logging"
	"remote-agents/internal/protocol"
)

func TestContaAgentesETerminais(t *testing.T) {
	ctx := testCtx(t)
	srv, ts := newTestServer(t, 0)
	if srv.Hub().Count() != 0 || srv.Terminals() != 0 {
		t.Fatal("começa sem ninguém")
	}
	agent := connectAgent(t, ctx, srv, ts, "sbx-1")
	go fakeEchoAgent(ctx, ts, agent)
	browser, _, err := websocket.Dial(ctx, wsURL(ts, "/v1/sandboxes/sbx-1/sessions/s1/terminal?cols=100&rows=30"), nil)
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return srv.Hub().Count() == 1 && srv.Terminals() == 1 })
	browser.Close(websocket.StatusNormalClosure, "")
	waitFor(t, func() bool { return srv.Terminals() == 0 })
	agent.CloseNow()
	waitFor(t, func() bool { return srv.Hub().Count() == 0 })
}

// O número do pedido entra nos registros do Relay e segue ao control plane.
func TestNumeroDoPedidoAtravessaORelay(t *testing.T) {
	const id = "0b9f1b1e-6f0a-4f5e-9c3b-2f8f0f1f2a3b"
	var got string
	platform := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Get(logging.RequestIDHeader)
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer platform.Close()
	var logs bytes.Buffer
	log, _ := logging.New(&logs, func(string) string { return "" })
	var mu sync.Mutex
	var seen []httpwatch.Exchange
	srv, err := NewServer(Config{AgentKeys: agenttoken.Keys{Current: testKey}, APIToken: "interno", PlatformURL: platform.URL, Observe: func(e httpwatch.Exchange) {
		mu.Lock()
		defer mu.Unlock()
		seen = append(seen, e)
	}}, log)
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequestWithContext(context.Background(), http.MethodPost, protocol.AgentMCPPath, nil)
	r.Header.Set("Authorization", "Bearer "+tok("sbx-a"))
	r.Header.Set(logging.RequestIDHeader, id)
	srv.Handler().ServeHTTP(httptest.NewRecorder(), r)
	if got != id || !strings.Contains(logs.String(), "pedido="+id) || strings.Contains(logs.String(), tok("sbx-a")) {
		t.Errorf("no control plane %q, registros %s", got, logs.String())
	}
	if len(seen) != 1 || seen[0].Route != protocol.AgentMCPPath || seen[0].Status != http.StatusBadGateway {
		t.Errorf("medidas: %+v", seen)
	}
}
