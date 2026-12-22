package relay

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"remote-agents/internal/protocol"
)

// deadAgent registra uma sandbox cuja conexão já caiu, mas que o Relay ainda
// não removeu: é o intervalo entre a queda e o próximo ping.
func deadAgent(t *testing.T, srv *Server, ts *httptest.Server, id string) {
	t.Helper()
	conn, _, err := websocket.Dial(testCtx(t), wsURL(ts, "/v1/agent/connect"), authHeader(tok("sbx-outra")))
	if err != nil {
		t.Fatal(err)
	}
	conn.CloseNow()
	srv.Hub().register(&agentSession{info: SandboxInfo{ID: id}, conn: conn})
}

// closeStatus abre o WebSocket e devolve com que código o Relay o fechou.
func closeStatus(t *testing.T, ts *httptest.Server, path string) websocket.StatusCode {
	t.Helper()
	ctx := testCtx(t)
	conn, _, err := websocket.Dial(ctx, wsURL(ts, path), nil)
	if err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	defer conn.CloseNow()
	_, _, err = conn.Read(ctx)
	return websocket.CloseStatus(err)
}

const (
	terminalPath = "/v1/sandboxes/sbx-1/sessions/s1/terminal"
	portPath     = "/v1/sandboxes/sbx-1/ports/8080"
)

func TestSandboxQueCaiuPedeParaTentarDeNovo(t *testing.T) {
	srv, ts := newTestServer(t, 0)
	deadAgent(t, srv, ts, "sbx-1")
	for _, path := range []string{terminalPath, portPath} {
		if got := closeStatus(t, ts, path); got != websocket.StatusTryAgainLater {
			t.Errorf("%s: %v", path, got)
		}
	}
	if resp, body := doJSON(t, http.MethodDelete, ts.URL+"/v1/sandboxes/sbx-1/sessions/s1", nil); resp.StatusCode != http.StatusBadGateway || errorCode(t, body) != codeAgentError {
		t.Errorf("comando: %d %s", resp.StatusCode, body)
	}
	if resp, body := upload(t, ts, "sbx-1", "a.txt", []byte("x")); resp.StatusCode != http.StatusBadGateway || errorCode(t, body) != codeAgentError {
		t.Errorf("anexo: %d %s", resp.StatusCode, body)
	}
	if n := len(srv.Hub().pending); n != 0 {
		t.Errorf("sobraram %d fluxos pendentes", n)
	}
}

func TestSandboxQueNaoAbreOFluxoATempo(t *testing.T) {
	srv, ts := newTestServer(t, 50*time.Millisecond)
	connectAgent(t, testCtx(t), srv, ts, "sbx-1")
	if got := closeStatus(t, ts, portPath); got != websocket.StatusTryAgainLater {
		t.Errorf("preview: %v", got)
	}
	if resp, body := upload(t, ts, "sbx-1", "a.txt", []byte("x")); resp.StatusCode != http.StatusGatewayTimeout || errorCode(t, body) != codeAgentTimeout {
		t.Errorf("anexo: %d %s", resp.StatusCode, body)
	}
}

func TestSandboxQueCaiDuranteOAnexo(t *testing.T) {
	srv, ts := newTestServer(t, 0)
	fa := startFakeAgent(t, testCtx(t), srv, ts, "sbx-1")
	fa.upload = func(_ context.Context, conn *websocket.Conn, _ protocol.ControlMessage) { conn.CloseNow() }
	if resp, body := upload(t, ts, "sbx-1", "a.txt", []byte("x")); resp.StatusCode != http.StatusBadGateway || errorCode(t, body) != codeAgentError {
		t.Errorf("%d %s", resp.StatusCode, body)
	}
}

// Uma mensagem fora do protocolo não derruba a sandbox nem as sessões dela.
func TestMensagemEstranhaDoAgenteEIgnorada(t *testing.T) {
	srv, ts := newTestServer(t, 0)
	ctx := testCtx(t)
	control := connectAgent(t, ctx, srv, ts, "sbx-1")
	if srv.Hub().List()[0].Reported {
		t.Error("a lista vazia de quem só conectou não é um relatório")
	}
	for _, msg := range []protocol.ControlMessage{
		{Type: "inventado"},
		protocol.NewHello("sbx-1", "de novo"),
		protocol.NewReply("ninguem-espera", "s1", ""),
		{Type: protocol.TypeSessions, Sessions: []protocol.SessionInfo{{Name: "s1"}}},
	} {
		if err := wsjson.Write(ctx, control, msg); err != nil {
			t.Fatal(err)
		}
	}
	waitFor(t, func() bool {
		list := srv.Hub().List()
		return len(list) == 1 && len(list[0].Sessions) == 1 && list[0].Reported
	})
}

func TestRotasDeFluxoSoAceitamWebSocket(t *testing.T) {
	srv, ts := newTestServer(t, 0)
	connectAgent(t, testCtx(t), srv, ts, "sbx-1")
	srv.Hub().pending["abc"] = &pendingStream{sandboxID: "sbx-1"}
	for _, path := range []string{terminalPath, portPath, "/v1/agent/connect", "/v1/agent/streams/abc"} {
		req, _ := http.NewRequest(http.MethodGet, ts.URL+path, nil)
		req.Header.Set("Authorization", "Bearer "+tok("sbx-1"))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusUpgradeRequired || !strings.EqualFold(resp.Header.Get("Upgrade"), "websocket") {
			t.Errorf("%s: %d", path, resp.StatusCode)
		}
	}
}
