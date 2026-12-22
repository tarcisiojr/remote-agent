package relay

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"remote-agents/internal/protocol"
)

// connectWatchable é connectAgent com um agentd que atende quem só vê.
func connectWatchable(t *testing.T, ctx context.Context, srv *Server, tsURL func(string) string, id string) *websocket.Conn {
	t.Helper()
	conn, _, err := websocket.Dial(ctx, tsURL("/v1/agent/connect"), authHeader(tok(id)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.CloseNow() })
	if err := wsjson.Write(ctx, conn, protocol.NewHello(id, "teste", protocol.FeatureWatch)); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return srv.Hub().Has(id) })
	return conn
}

// openWatch abre a tela e devolve a ponta de quem vê e a do agentd.
func openWatch(t *testing.T, ctx context.Context) (srv *Server, viewer, stream *websocket.Conn) {
	t.Helper()
	srv, ts := newTestServer(t, 0)
	url := func(path string) string { return wsURL(ts, path) }
	control := connectWatchable(t, ctx, srv, url, "sbx-1")
	viewer, _, err := websocket.Dial(ctx, url("/v1/sandboxes/sbx-1/sessions/s1/watch"), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { viewer.CloseNow() })
	var msg protocol.ControlMessage
	if err := wsjson.Read(ctx, control, &msg); err != nil || msg.Type != protocol.TypeWatchTerminal || msg.Session != "s1" {
		t.Fatalf("pedido ao agentd: %+v %v", msg, err)
	}
	stream, _, err = websocket.Dial(ctx, url("/v1/agent/streams/"+msg.StreamID), authHeader(tok("sbx-1")))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stream.CloseNow() })
	return srv, viewer, stream
}

func TestAcompanharSoTemUmSentido(t *testing.T) {
	ctx := testCtx(t)
	srv, viewer, stream := openWatch(t, ctx)
	for _, typ := range []websocket.MessageType{websocket.MessageBinary, websocket.MessageText} {
		if err := viewer.Write(ctx, typ, []byte("rm -rf /\r")); err != nil {
			t.Fatal(err)
		}
	}
	if err := stream.Write(ctx, websocket.MessageText, []byte(`{"type":"size","cols":80,"rows":24}`)); err != nil {
		t.Fatal(err)
	}
	if err := stream.Write(ctx, websocket.MessageBinary, []byte("tela")); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`{"type":"size","cols":80,"rows":24}`, "tela"} {
		if _, got, err := viewer.Read(ctx); err != nil || string(got) != want {
			t.Fatalf("%q %v", got, err)
		}
	}
	waitFor(t, func() bool { return srv.Terminals() == 1 })
	viewer.Close(websocket.StatusNormalClosure, "")
	// O agentd só fica sabendo que acabou: nenhum frame chegou antes.
	if _, got, err := stream.Read(ctx); websocket.CloseStatus(err) != websocket.StatusNormalClosure {
		t.Fatalf("o que a pessoa enviou chegou à sandbox: %q %v", got, err)
	}
	waitFor(t, func() bool { return srv.Terminals() == 0 })
}

func TestAcompanharRecusaFrameGrande(t *testing.T) {
	ctx := testCtx(t)
	_, viewer, stream := openWatch(t, ctx)
	if err := viewer.Write(ctx, websocket.MessageBinary, make([]byte, watchReadLimit+1)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := viewer.Read(ctx); websocket.CloseStatus(err) != websocket.StatusMessageTooBig {
		t.Fatalf("fechamento: %v", err)
	}
	if _, got, err := stream.Read(ctx); err == nil {
		t.Fatalf("chegou à sandbox: %q", got)
	}
}

func TestFimDoQueSeAcompanha(t *testing.T) {
	for name, c := range map[string]struct {
		end  func(*websocket.Conn)
		want websocket.StatusCode
	}{
		"a sessão acabou":     {func(c *websocket.Conn) { c.Close(websocket.StatusNormalClosure, "") }, websocket.StatusNormalClosure},
		"a sessão não existe": {func(c *websocket.Conn) { c.Close(protocol.StatusSessionNotFound, "") }, protocol.StatusSessionNotFound},
		"a sandbox caiu":      {func(c *websocket.Conn) { c.CloseNow() }, websocket.StatusTryAgainLater},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := testCtx(t)
			_, viewer, stream := openWatch(t, ctx)
			c.end(stream)
			if _, _, err := viewer.Read(ctx); websocket.CloseStatus(err) != c.want {
				t.Fatalf("fechamento: %v", err)
			}
		})
	}
}

func TestAcompanharRecusado(t *testing.T) {
	ctx := testCtx(t)
	srv, ts := newTestServer(t, 50*time.Millisecond)
	connectAgent(t, ctx, srv, ts, "antiga")
	for path, want := range map[string]struct {
		status int
		code   string
	}{
		"antiga/sessions/s1":  {http.StatusConflict, codeSandboxOutdated},
		"nenhuma/sessions/s1": {http.StatusNotFound, codeSandboxNotFound},
		"antiga/sessions/A_B": {http.StatusBadRequest, codeInvalidRequest},
	} {
		resp, err := http.Get(ts.URL + "/v1/sandboxes/" + path + "/watch")
		if err != nil {
			t.Fatal(err)
		}
		var body errorBody
		_ = json.NewDecoder(resp.Body).Decode(&body)
		resp.Body.Close()
		if resp.StatusCode != want.status || body.Error.Code != want.code {
			t.Errorf("%s: %d %+v", path, resp.StatusCode, body)
		}
	}
	// Conectada, mas o agentd não abre o fluxo.
	connectWatchable(t, ctx, srv, func(p string) string { return wsURL(ts, p) }, "muda")
	viewer, _, err := websocket.Dial(ctx, wsURL(ts, "/v1/sandboxes/muda/sessions/s1/watch"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer viewer.CloseNow()
	if _, _, err := viewer.Read(ctx); websocket.CloseStatus(err) != websocket.StatusTryAgainLater {
		t.Fatalf("fechamento: %v", err)
	}
}
