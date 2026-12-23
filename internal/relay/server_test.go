package relay

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"remote-agents/internal/agenttoken"
	"remote-agents/internal/protocol"
)

var testKey = []byte(strings.Repeat("k", agenttoken.MinKeySize))

// tok emite um token de agente válido para a sandbox.
func tok(id string) string {
	t, err := agenttoken.Keys{Current: testKey}.Issue(agenttoken.Access, id, time.Hour, time.Now())
	if err != nil {
		panic(err)
	}
	return t
}

func newTestServer(t *testing.T, streamTimeout time.Duration) (*Server, *httptest.Server) {
	t.Helper()
	srv, err := NewServer(Config{AgentKeys: agenttoken.Keys{Current: testKey}, StreamTimeout: streamTimeout},
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return srv, ts
}

func wsURL(ts *httptest.Server, path string) string {
	return "ws" + strings.TrimPrefix(ts.URL, "http") + path
}

func authHeader(token string) *websocket.DialOptions {
	return &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": []string{"Bearer " + token}}}
}

func testCtx(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	return ctx
}

// connectAgent simula um agentd: conecta, envia hello e espera o registro.
func connectAgent(t *testing.T, ctx context.Context, srv *Server, ts *httptest.Server, id string) *websocket.Conn {
	t.Helper()
	conn, _, err := websocket.Dial(ctx, wsURL(ts, "/v1/agent/connect"), authHeader(tok(id)))
	if err != nil {
		t.Fatalf("dial do agente: %v", err)
	}
	t.Cleanup(func() { conn.CloseNow() })
	if err := wsjson.Write(ctx, conn, protocol.NewHello(id, "teste")); err != nil {
		t.Fatalf("enviando hello: %v", err)
	}
	waitFor(t, func() bool { return srv.Hub().Has(id) })
	return conn
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("condição não satisfeita a tempo")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestNewServerExigeToken(t *testing.T) {
	if _, err := NewServer(Config{AgentKeys: agenttoken.Keys{Current: []byte("curta")}}, slog.Default()); err == nil {
		t.Fatal("esperava erro com token vazio")
	}
}

func TestHealth(t *testing.T) {
	_, ts := newTestServer(t, 0)
	resp, err := http.Get(ts.URL + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
}

func TestAgenteSemTokenEhRecusado(t *testing.T) {
	_, ts := newTestServer(t, 0)
	for _, opts := range []*websocket.DialOptions{nil, authHeader("errado")} {
		_, resp, err := websocket.Dial(testCtx(t), wsURL(ts, "/v1/agent/connect"), opts)
		if err == nil {
			t.Fatal("esperava recusa do handshake")
		}
		if resp == nil || resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("esperava 401, recebeu %v", resp)
		}
	}
}

func TestAgenteComHelloInvalidoEhDesconectado(t *testing.T) {
	srv, ts := newTestServer(t, 0)
	ctx := testCtx(t)
	conn, _, err := websocket.Dial(ctx, wsURL(ts, "/v1/agent/connect"), authHeader(tok("sbx-1")))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	if err := wsjson.Write(ctx, conn, protocol.NewOpenTerminal("abc", "s1", 80, 24)); err != nil {
		t.Fatal(err)
	}
	_, _, err = conn.Read(ctx)
	if websocket.CloseStatus(err) != websocket.StatusPolicyViolation {
		t.Fatalf("esperava StatusPolicyViolation, recebeu %v", err)
	}
	if len(srv.Hub().List()) != 0 {
		t.Fatal("agente inválido não deveria estar registrado")
	}
}

func TestListaSandboxesConectadas(t *testing.T) {
	srv, ts := newTestServer(t, 0)
	ctx := testCtx(t)
	connectAgent(t, ctx, srv, ts, "sbx-b")
	connectAgent(t, ctx, srv, ts, "sbx-a")

	resp, err := http.Get(ts.URL + "/v1/sandboxes")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var body struct {
		Items []SandboxInfo `json:"items"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if len(body.Items) != 2 || body.Items[0].ID != "sbx-a" || body.Items[1].ID != "sbx-b" {
		t.Fatalf("lista inesperada: %+v", body.Items)
	}
	if body.Items[0].Version != "teste" {
		t.Errorf("versão = %q", body.Items[0].Version)
	}
}

func TestAgenteDesconectadoSaiDaLista(t *testing.T) {
	srv, ts := newTestServer(t, 0)
	conn := connectAgent(t, testCtx(t), srv, ts, "sbx-1")
	conn.Close(websocket.StatusNormalClosure, "")
	waitFor(t, func() bool { return !srv.Hub().Has("sbx-1") })
}

func TestReconexaoSubstituiAgenteAntigo(t *testing.T) {
	srv, ts := newTestServer(t, 0)
	ctx := testCtx(t)
	old := connectAgent(t, ctx, srv, ts, "sbx-1")
	connectAgent(t, ctx, srv, ts, "sbx-1")

	_, _, err := old.Read(ctx)
	if websocket.CloseStatus(err) != websocket.StatusGoingAway {
		t.Fatalf("conexão antiga deveria fechar com GoingAway, recebeu %v", err)
	}
	if !srv.Hub().Has("sbx-1") {
		t.Fatal("a nova conexão deveria continuar registrada")
	}
}

func TestTerminalIdaEVolta(t *testing.T) {
	srv, ts := newTestServer(t, 0)
	ctx := testCtx(t)
	control := connectAgent(t, ctx, srv, ts, "sbx-1")

	// Agente falso: ao receber open_terminal, abre o fluxo e devolve o que receber.
	agentErr := make(chan error, 1)
	go func() { agentErr <- fakeEchoAgent(ctx, ts, control) }()

	browser, _, err := websocket.Dial(ctx, wsURL(ts, "/v1/sandboxes/sbx-1/sessions/s1/terminal?cols=100&rows=30"), nil)
	if err != nil {
		t.Fatalf("dial do navegador: %v", err)
	}
	defer browser.CloseNow()

	assertEcho(t, ctx, browser, websocket.MessageBinary, "ls -la\r")
	assertEcho(t, ctx, browser, websocket.MessageText, `{"type":"resize","cols":90,"rows":20}`)

	browser.Close(websocket.StatusNormalClosure, "")
	if err := <-agentErr; err != nil && !isNormalClose(err) {
		t.Fatalf("agente falso: %v", err)
	}
}

func fakeEchoAgent(ctx context.Context, ts *httptest.Server, control *websocket.Conn) error {
	var msg protocol.ControlMessage
	if err := wsjson.Read(ctx, control, &msg); err != nil {
		return err
	}
	if msg.Type != protocol.TypeOpenTerminal || msg.Session != "s1" || msg.Cols != 100 || msg.Rows != 30 {
		return errors.New("open_terminal inesperado")
	}
	stream, _, err := websocket.Dial(ctx, wsURL(ts, "/v1/agent/streams/"+msg.StreamID), authHeader(tok("sbx-1")))
	if err != nil {
		return err
	}
	defer stream.CloseNow()
	for {
		typ, data, err := stream.Read(ctx)
		if err != nil {
			return err
		}
		if err := stream.Write(ctx, typ, data); err != nil {
			return err
		}
	}
}

func assertEcho(t *testing.T, ctx context.Context, c *websocket.Conn, typ websocket.MessageType, payload string) {
	t.Helper()
	if err := c.Write(ctx, typ, []byte(payload)); err != nil {
		t.Fatalf("escrevendo: %v", err)
	}
	gotTyp, got, err := c.Read(ctx)
	if err != nil {
		t.Fatalf("lendo: %v", err)
	}
	if gotTyp != typ || string(got) != payload {
		t.Fatalf("eco = (%v, %q), esperado (%v, %q)", gotTyp, got, typ, payload)
	}
}

func TestTerminalDeSandboxInexistente(t *testing.T) {
	_, ts := newTestServer(t, 0)
	_, resp, err := websocket.Dial(testCtx(t), wsURL(ts, "/v1/sandboxes/nao-existe/sessions/s1/terminal"), nil)
	if err == nil || resp == nil || resp.StatusCode != http.StatusNotFound {
		t.Fatalf("esperava 404, recebeu resp=%v err=%v", resp, err)
	}
}

func TestTerminalComTamanhoInvalido(t *testing.T) {
	srv, ts := newTestServer(t, 0)
	connectAgent(t, testCtx(t), srv, ts, "sbx-1")
	_, resp, err := websocket.Dial(testCtx(t), wsURL(ts, "/v1/sandboxes/sbx-1/sessions/Sessao_Invalida/terminal"), nil)
	if err == nil || resp == nil || resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("nome inválido: esperava 400, recebeu resp=%v err=%v", resp, err)
	}
	for _, q := range []string{"cols=abc", "rows=-1", "cols=0", "rows=5000"} {
		_, resp, err := websocket.Dial(testCtx(t), wsURL(ts, "/v1/sandboxes/sbx-1/sessions/s1/terminal?"+q), nil)
		if err == nil || resp == nil || resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("%s: esperava 400, recebeu resp=%v err=%v", q, resp, err)
		}
	}
}

func TestTerminalExpiraQuandoAgenteNaoResponde(t *testing.T) {
	srv, ts := newTestServer(t, 100*time.Millisecond)
	ctx := testCtx(t)
	control := connectAgent(t, ctx, srv, ts, "sbx-1")

	browser, _, err := websocket.Dial(ctx, wsURL(ts, "/v1/sandboxes/sbx-1/sessions/s1/terminal"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer browser.CloseNow()

	_, _, err = browser.Read(ctx)
	if websocket.CloseStatus(err) != websocket.StatusTryAgainLater {
		t.Fatalf("esperava StatusTryAgainLater, recebeu %v", err)
	}

	// O agente chega atrasado: o fluxo já foi descartado.
	var msg protocol.ControlMessage
	if err := wsjson.Read(ctx, control, &msg); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool {
		_, err := srv.Hub().takeStream(msg.StreamID, "sbx-1")
		return errors.Is(err, ErrStreamNotFound)
	})
	_, resp, err := websocket.Dial(ctx, wsURL(ts, "/v1/agent/streams/"+msg.StreamID), authHeader(tok("sbx-1")))
	if err == nil || resp == nil || resp.StatusCode != http.StatusNotFound {
		t.Fatalf("esperava 404 para fluxo expirado, recebeu resp=%v err=%v", resp, err)
	}
}

func TestFluxoAbandonadoLiberaAgente(t *testing.T) {
	srv, ts := newTestServer(t, 0)
	ps := &pendingStream{sandboxID: "sbx-1", handoff: make(chan streamHandoff), abandoned: make(chan struct{})}
	close(ps.abandoned)
	srv.Hub().mu.Lock()
	srv.Hub().pending["abc"] = ps
	srv.Hub().mu.Unlock()

	ctx := testCtx(t)
	conn, _, err := websocket.Dial(ctx, wsURL(ts, "/v1/agent/streams/abc"), authHeader(tok("sbx-1")))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	_, _, err = conn.Read(ctx)
	if websocket.CloseStatus(err) != websocket.StatusGoingAway {
		t.Fatalf("esperava StatusGoingAway, recebeu %v", err)
	}
}

func TestFluxoDoAgenteExigeToken(t *testing.T) {
	_, ts := newTestServer(t, 0)
	_, resp, err := websocket.Dial(testCtx(t), wsURL(ts, "/v1/agent/streams/abc"), nil)
	if err == nil || resp == nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("esperava 401, recebeu resp=%v err=%v", resp, err)
	}
}

func TestIsNormalClose(t *testing.T) {
	if !isNormalClose(nil) || !isNormalClose(context.Canceled) {
		t.Fatal("nil e context.Canceled são fechamentos normais")
	}
	if isNormalClose(errors.New("falha")) {
		t.Fatal("erro genérico não é fechamento normal")
	}
}

func TestAgenteSemRespostaAoPingEhRemovido(t *testing.T) {
	// A resposta ao ping tem metade disto: folga para uma máquina ocupada.
	srv, err := NewServer(Config{AgentKeys: agenttoken.Keys{Current: testKey}, PingInterval: time.Second},
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()
	ctx := testCtx(t)

	// Agente que responde pings (lê em segundo plano) continua conectado.
	alive := connectAgent(t, ctx, srv, ts, "sbx-vivo")
	alive.CloseRead(ctx)
	// Agente que nunca lê não responde pings e deve ser removido.
	connectAgent(t, ctx, srv, ts, "sbx-mudo")

	waitFor(t, func() bool { return !srv.Hub().Has("sbx-mudo") })
	if !srv.Hub().Has("sbx-vivo") {
		t.Fatal("agente que responde pings deveria continuar conectado")
	}
}

func TestAgenteFechaOTerminalPrimeiro(t *testing.T) {
	srv, ts := newTestServer(t, 0)
	ctx := testCtx(t)
	control := connectAgent(t, ctx, srv, ts, "sbx-1")

	go func() {
		var msg protocol.ControlMessage
		if err := wsjson.Read(ctx, control, &msg); err != nil {
			return
		}
		stream, _, err := websocket.Dial(ctx, wsURL(ts, "/v1/agent/streams/"+msg.StreamID), authHeader(tok("sbx-1")))
		if err != nil {
			return
		}
		_ = stream.Write(ctx, websocket.MessageBinary, []byte("fim"))
		stream.Close(websocket.StatusNormalClosure, "processo terminou")
	}()

	browser, _, err := websocket.Dial(ctx, wsURL(ts, "/v1/sandboxes/sbx-1/sessions/s1/terminal"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer browser.CloseNow()
	if _, data, err := browser.Read(ctx); err != nil || string(data) != "fim" {
		t.Fatalf("leitura = %q, %v", data, err)
	}
	_, _, err = browser.Read(ctx)
	if websocket.CloseStatus(err) != websocket.StatusNormalClosure {
		t.Fatalf("esperava fechamento normal, recebeu %v", err)
	}
}

func TestAgenteNaoPodeSeApresentarComoOutraSandbox(t *testing.T) {
	srv, ts := newTestServer(t, 0)
	ctx := testCtx(t)
	conn, _, err := websocket.Dial(ctx, wsURL(ts, "/v1/agent/connect"), authHeader(tok("sbx-1")))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	if err := wsjson.Write(ctx, conn, protocol.NewHello("sbx-2", "teste")); err != nil {
		t.Fatal(err)
	}
	_, _, err = conn.Read(ctx)
	if websocket.CloseStatus(err) != websocket.StatusPolicyViolation {
		t.Fatalf("esperava StatusPolicyViolation, recebeu %v", err)
	}
	if srv.Hub().Has("sbx-2") {
		t.Fatal("sbx-2 não deveria ter sido registrada")
	}
}

func TestSandboxNaoPegaFluxoDeOutra(t *testing.T) {
	srv, ts := newTestServer(t, 0)
	ps := &pendingStream{sandboxID: "sbx-1", handoff: make(chan streamHandoff), abandoned: make(chan struct{})}
	srv.Hub().mu.Lock()
	srv.Hub().pending["abc"] = ps
	srv.Hub().mu.Unlock()
	_, resp, err := websocket.Dial(testCtx(t), wsURL(ts, "/v1/agent/streams/abc"), authHeader(tok("sbx-2")))
	if err == nil || resp == nil || resp.StatusCode != http.StatusNotFound {
		t.Fatalf("esperava 404, recebeu resp=%v err=%v", resp, err)
	}
}

func TestRotasDoNavegadorExigemTokenDeAPI(t *testing.T) {
	srv, err := NewServer(Config{AgentKeys: agenttoken.Keys{Current: testKey}, APIToken: "segredo-api"}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()
	resp, err := http.Get(ts.URL + "/v1/sandboxes")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("sem token: %d", resp.StatusCode)
	}
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/v1/sandboxes", nil)
	req.Header.Set("Authorization", "Bearer segredo-api")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("com token: %d", resp.StatusCode)
	}
}
