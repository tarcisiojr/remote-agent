package relay

import (
	"bytes"
	"context"
	"encoding/json"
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

// fakeAgent responde aos comandos do Relay como o agentd faria.
type fakeAgent struct {
	t       *testing.T
	id      string
	ts      *httptest.Server
	control *websocket.Conn
	// reply decide a resposta para criar/encerrar sessão.
	reply func(protocol.ControlMessage) protocol.ControlMessage
	// upload decide o que fazer com um fluxo de upload; nil grava e devolve um caminho.
	upload func(ctx context.Context, conn *websocket.Conn, msg protocol.ControlMessage)
	// received guarda o conteúdo de cada upload aceito.
	received chan []byte
}

func startFakeAgent(t *testing.T, ctx context.Context, srv *Server, ts *httptest.Server, id string) *fakeAgent {
	t.Helper()
	fa := &fakeAgent{t: t, id: id, ts: ts, control: connectAgent(t, ctx, srv, ts, id), received: make(chan []byte, 4)}
	fa.reply = func(m protocol.ControlMessage) protocol.ControlMessage {
		name := m.Session
		if name == "" {
			name = "s1"
		}
		return protocol.NewReply(m.RequestID, name, "")
	}
	go fa.loop(ctx)
	return fa
}

func (fa *fakeAgent) loop(ctx context.Context) {
	for {
		var msg protocol.ControlMessage
		if err := wsjson.Read(ctx, fa.control, &msg); err != nil {
			return
		}
		switch msg.Type {
		case protocol.TypeCreateSession, protocol.TypeKillSession, protocol.TypeSendInput, protocol.TypeSuggestInput, protocol.TypeSetEnv, protocol.TypeSessionNote:
			if reply := fa.reply(msg); reply.RequestID != "" {
				_ = wsjson.Write(ctx, fa.control, reply)
			}
		case protocol.TypeOpenUpload:
			go fa.serveUpload(ctx, msg)
		}
	}
}

func (fa *fakeAgent) serveUpload(ctx context.Context, msg protocol.ControlMessage) {
	conn, _, err := websocket.Dial(ctx, wsURL(fa.ts, "/v1/agent/streams/"+msg.StreamID), authHeader(tok(fa.id)))
	if err != nil {
		return
	}
	defer conn.CloseNow()
	if fa.upload != nil {
		fa.upload(ctx, conn, msg)
		return
	}
	var buf bytes.Buffer
	for {
		typ, data, err := conn.Read(ctx)
		if err != nil {
			return
		}
		if typ == websocket.MessageText {
			break
		}
		buf.Write(data)
	}
	fa.received <- buf.Bytes()
	_ = wsjson.Write(ctx, conn, protocol.UploadControl{Type: protocol.TypeUploadDone, Path: "/anexos/" + msg.Filename})
	conn.Close(websocket.StatusNormalClosure, "")
}

type apiError struct {
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func doJSON(t *testing.T, method, url string, body io.Reader) (*http.Response, []byte) {
	t.Helper()
	req, err := http.NewRequest(method, url, body)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	return resp, data
}

func errorCode(t *testing.T, data []byte) string {
	t.Helper()
	var e apiError
	if err := json.Unmarshal(data, &e); err != nil {
		t.Fatalf("corpo de erro inválido: %s", data)
	}
	return e.Error.Code
}

func TestCriarSessao(t *testing.T) {
	srv, ts := newTestServer(t, 0)
	startFakeAgent(t, testCtx(t), srv, ts, "sbx-1")

	resp, data := doJSON(t, http.MethodPost, ts.URL+"/v1/sandboxes/sbx-1/sessions", strings.NewReader(`{"name":"fix-auth"}`))
	if resp.StatusCode != http.StatusCreated || !strings.Contains(string(data), `"name":"fix-auth"`) {
		t.Fatalf("status %d, corpo %s", resp.StatusCode, data)
	}
	resp, data = doJSON(t, http.MethodPost, ts.URL+"/v1/sandboxes/sbx-1/sessions", nil)
	if resp.StatusCode != http.StatusCreated || !strings.Contains(string(data), `"name":"s1"`) {
		t.Fatalf("sem corpo: status %d, corpo %s", resp.StatusCode, data)
	}
}

func TestCriarSessaoDizOAgente(t *testing.T) {
	srv, ts := newTestServer(t, 0)
	fa := startFakeAgent(t, testCtx(t), srv, ts, "sbx-1")
	asked := make(chan protocol.ControlMessage, 1)
	fa.reply = func(m protocol.ControlMessage) protocol.ControlMessage {
		asked <- m
		return protocol.NewReply(m.RequestID, "s1", "")
	}
	body := `{"command":"acme","agent":{"id":"acme-copia","base":"claude","installed":true,"stateEnv":"ACME_HOME","stateDir":"/login/acme-copia"}}`
	if resp, data := doJSON(t, http.MethodPost, ts.URL+"/v1/sandboxes/sbx-1/sessions", strings.NewReader(body)); resp.StatusCode != http.StatusCreated {
		t.Fatalf("status %d, corpo %s", resp.StatusCode, data)
	}
	want := protocol.SessionAgent{ID: "acme-copia", Base: "claude", Installed: true, StateEnv: "ACME_HOME", StateDir: "/login/acme-copia"}
	if m := <-asked; m.Command != "acme" || m.Agent == nil || *m.Agent != want {
		t.Fatalf("o agentd recebeu %+v", m)
	}
}

// Um agentd antigo ignoraria o agente e rodaria o de mesmo comando: o pedido nem
// chega a ele.
func TestSessaoQueExigeUmRecursoNaoVaiAoAgentdQueNaoOTem(t *testing.T) {
	srv, ts := newTestServer(t, 0)
	ctx := testCtx(t)
	old := startFakeAgent(t, ctx, srv, ts, "sbx-1")
	asked := make(chan struct{}, 1)
	old.reply = func(m protocol.ControlMessage) protocol.ControlMessage {
		asked <- struct{}{}
		return protocol.NewReply(m.RequestID, "s1", "")
	}
	open := func(sandbox string) (*http.Response, []byte) {
		return doJSON(t, http.MethodPost, ts.URL+"/v1/sandboxes/"+sandbox+"/sessions",
			strings.NewReader(`{"command":"acme","requires":["`+protocol.FeatureSessionAgent+`"]}`))
	}
	if resp, data := open("sbx-1"); resp.StatusCode != http.StatusConflict || errorCode(t, data) != codeSandboxOutdated || len(asked) != 0 {
		t.Fatalf("agentd antigo: %d %s", resp.StatusCode, data)
	}
	if resp, data := open("sbx-9"); resp.StatusCode != http.StatusNotFound || errorCode(t, data) != codeSandboxNotFound {
		t.Fatalf("sem conexão: %d %s", resp.StatusCode, data)
	}
	conn, _, err := websocket.Dial(ctx, wsURL(ts, "/v1/agent/connect"), authHeader(tok("sbx-2")))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.CloseNow() })
	if err := wsjson.Write(ctx, conn, protocol.NewHello("sbx-2", "teste", protocol.FeatureSessionAgent)); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return srv.Hub().Has("sbx-2") })
	go func() {
		var m protocol.ControlMessage
		if wsjson.Read(ctx, conn, &m) == nil {
			_ = wsjson.Write(ctx, conn, protocol.NewReply(m.RequestID, "s1", ""))
		}
	}()
	if resp, data := open("sbx-2"); resp.StatusCode != http.StatusCreated {
		t.Fatalf("agentd novo: %d %s", resp.StatusCode, data)
	}
}

func TestCriarSessaoRecusaEntradaInvalida(t *testing.T) {
	srv, ts := newTestServer(t, 0)
	startFakeAgent(t, testCtx(t), srv, ts, "sbx-1")
	for _, body := range []string{`{"name":"Nome Invalido"}`, `{não é json`, `{"command":"acme","agent":{"id":"../acme"}}`} {
		resp, data := doJSON(t, http.MethodPost, ts.URL+"/v1/sandboxes/sbx-1/sessions", strings.NewReader(body))
		if resp.StatusCode != http.StatusBadRequest || errorCode(t, data) != codeInvalidRequest {
			t.Fatalf("%s: status %d, corpo %s", body, resp.StatusCode, data)
		}
	}
}

func TestErrosDoAgenteViramStatusHTTP(t *testing.T) {
	tests := []struct {
		agentCode  string
		wantStatus int
		wantCode   string
	}{
		{protocol.ErrCodeSessionExists, http.StatusConflict, codeSessionExists},
		{protocol.ErrCodeSessionNotFound, http.StatusNotFound, codeSessionNotFound},
		{protocol.ErrCodeInvalid, http.StatusBadRequest, codeInvalidRequest},
		{protocol.ErrCodeInternal, http.StatusBadGateway, codeAgentError},
	}
	for _, tt := range tests {
		t.Run(tt.agentCode, func(t *testing.T) {
			srv, ts := newTestServer(t, 0)
			fa := startFakeAgent(t, testCtx(t), srv, ts, "sbx-1")
			fa.reply = func(m protocol.ControlMessage) protocol.ControlMessage {
				r := protocol.NewReply(m.RequestID, m.Session, "falhou")
				r.ErrorCode = tt.agentCode
				return r
			}
			resp, data := doJSON(t, http.MethodDelete, ts.URL+"/v1/sandboxes/sbx-1/sessions/s1", nil)
			if resp.StatusCode != tt.wantStatus || errorCode(t, data) != tt.wantCode {
				t.Fatalf("status %d, corpo %s", resp.StatusCode, data)
			}
		})
	}
}

func TestEncerrarSessao(t *testing.T) {
	srv, ts := newTestServer(t, 0)
	startFakeAgent(t, testCtx(t), srv, ts, "sbx-1")
	resp, _ := doJSON(t, http.MethodDelete, ts.URL+"/v1/sandboxes/sbx-1/sessions/s1", nil)
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("status %d", resp.StatusCode)
	}
	resp, _ = doJSON(t, http.MethodDelete, ts.URL+"/v1/sandboxes/sbx-1/sessions/Invalida", nil)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("nome inválido: status %d", resp.StatusCode)
	}
}

func TestComandoParaSandboxInexistente(t *testing.T) {
	_, ts := newTestServer(t, 0)
	resp, data := doJSON(t, http.MethodPost, ts.URL+"/v1/sandboxes/nao-existe/sessions", nil)
	if resp.StatusCode != http.StatusNotFound || errorCode(t, data) != codeSandboxNotFound {
		t.Fatalf("status %d, corpo %s", resp.StatusCode, data)
	}
}

func TestComandoSemRespostaExpira(t *testing.T) {
	srv, err := NewServer(Config{AgentKeys: agenttoken.Keys{Current: testKey}, CallTimeout: 100 * time.Millisecond},
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()
	fa := startFakeAgent(t, testCtx(t), srv, ts, "sbx-1")
	fa.reply = func(protocol.ControlMessage) protocol.ControlMessage { return protocol.ControlMessage{} }

	resp, data := doJSON(t, http.MethodPost, ts.URL+"/v1/sandboxes/sbx-1/sessions", nil)
	if resp.StatusCode != http.StatusGatewayTimeout || errorCode(t, data) != codeAgentTimeout {
		t.Fatalf("status %d, corpo %s", resp.StatusCode, data)
	}
}

func TestRelatorioDeSessoesApareceNaLista(t *testing.T) {
	srv, ts := newTestServer(t, 0)
	ctx := testCtx(t)
	control := connectAgent(t, ctx, srv, ts, "sbx-1")
	report := protocol.NewSessions([]protocol.SessionInfo{{Name: "fix-auth", Preview: []string{"ok"}}})
	if err := wsjson.Write(ctx, control, report); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool {
		list := srv.Hub().List()
		return len(list) == 1 && len(list[0].Sessions) == 1 && list[0].Sessions[0].Name == "fix-auth"
	})

	// Relatório inválido é ignorado sem derrubar a conexão.
	_ = wsjson.Write(ctx, control, protocol.NewSessions([]protocol.SessionInfo{{Name: "Invalida"}}))
	// Resposta sem destinatário também é só registrada.
	_ = wsjson.Write(ctx, control, protocol.NewReply("ninguem-espera", "", ""))
	time.Sleep(50 * time.Millisecond)
	if !srv.Hub().Has("sbx-1") || srv.Hub().List()[0].Sessions[0].Name != "fix-auth" {
		t.Fatal("o relatório válido anterior deveria continuar valendo")
	}
}

func upload(t *testing.T, ts *httptest.Server, sandbox, name string, body []byte) (*http.Response, []byte) {
	t.Helper()
	return doJSON(t, http.MethodPost, ts.URL+"/v1/sandboxes/"+sandbox+"/uploads?name="+name, bytes.NewReader(body))
}

func TestUploadRepassaConteudoEDevolveCaminho(t *testing.T) {
	srv, ts := newTestServer(t, 0)
	fa := startFakeAgent(t, testCtx(t), srv, ts, "sbx-1")
	content := bytes.Repeat([]byte("abc123"), 20_000) // ~120 KB: vários pedaços

	resp, data := upload(t, ts, "sbx-1", "print.png", content)
	if resp.StatusCode != http.StatusCreated || !strings.Contains(string(data), `"/anexos/print.png"`) {
		t.Fatalf("status %d, corpo %s", resp.StatusCode, data)
	}
	if got := <-fa.received; !bytes.Equal(got, content) {
		t.Fatalf("conteúdo recebido difere: %d bytes, esperado %d", len(got), len(content))
	}
}

func TestUploadRecusadoPeloAgente(t *testing.T) {
	srv, ts := newTestServer(t, 0)
	fa := startFakeAgent(t, testCtx(t), srv, ts, "sbx-1")
	fa.upload = func(ctx context.Context, conn *websocket.Conn, _ protocol.ControlMessage) {
		_ = wsjson.Write(ctx, conn, protocol.UploadControl{Type: protocol.TypeUploadError, Message: "disco cheio"})
		conn.Close(websocket.StatusNormalClosure, "")
	}
	resp, data := upload(t, ts, "sbx-1", "a.txt", []byte("oi"))
	if resp.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(string(data), "disco cheio") {
		t.Fatalf("status %d, corpo %s", resp.StatusCode, data)
	}
}

func TestUploadComRespostaInesperada(t *testing.T) {
	srv, ts := newTestServer(t, 0)
	fa := startFakeAgent(t, testCtx(t), srv, ts, "sbx-1")
	fa.upload = func(ctx context.Context, conn *websocket.Conn, _ protocol.ControlMessage) {
		_ = wsjson.Write(ctx, conn, protocol.UploadControl{Type: "outra-coisa"})
		conn.Close(websocket.StatusNormalClosure, "")
	}
	resp, data := upload(t, ts, "sbx-1", "a.txt", []byte("oi"))
	if resp.StatusCode != http.StatusBadGateway || errorCode(t, data) != codeAgentError {
		t.Fatalf("status %d, corpo %s", resp.StatusCode, data)
	}
}

func TestUploadValidaEntrada(t *testing.T) {
	srv, ts := newTestServer(t, 100*time.Millisecond)
	connectAgent(t, testCtx(t), srv, ts, "sbx-mudo") // nunca abre o fluxo

	resp, data := upload(t, ts, "sbx-1", "..", []byte("x"))
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("nome inválido: status %d, corpo %s", resp.StatusCode, data)
	}
	resp, _ = upload(t, ts, "nao-existe", "a.txt", []byte("x"))
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("sandbox inexistente: status %d", resp.StatusCode)
	}
	resp, data = upload(t, ts, "sbx-mudo", "a.txt", []byte("x"))
	if resp.StatusCode != http.StatusGatewayTimeout || errorCode(t, data) != codeAgentTimeout {
		t.Fatalf("agente mudo: status %d, corpo %s", resp.StatusCode, data)
	}

	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/v1/sandboxes/sbx-1/uploads?name=a.txt", strings.NewReader(""))
	r, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	if r.StatusCode != http.StatusLengthRequired {
		t.Fatalf("corpo vazio: status %d", r.StatusCode)
	}

	req, _ = http.NewRequest(http.MethodPost, ts.URL+"/v1/sandboxes/sbx-1/uploads?name=a.txt", strings.NewReader("x"))
	req.ContentLength = protocol.MaxUploadSize + 1
	r, err = http.DefaultClient.Do(req)
	if err == nil {
		defer r.Body.Close()
		if r.StatusCode != http.StatusRequestEntityTooLarge {
			t.Fatalf("grande demais: status %d", r.StatusCode)
		}
	}
}

func TestReplyErrorStatusPadrao(t *testing.T) {
	if status, code := replyErrorStatus("desconhecido"); status != http.StatusBadGateway || code != codeAgentError {
		t.Fatalf("código desconhecido: %d %s", status, code)
	}
}

func TestEnviarInstrucaoParaSessao(t *testing.T) {
	srv, ts := newTestServer(t, 0)
	fa := startFakeAgent(t, testCtx(t), srv, ts, "sbx-1")
	got := make(chan protocol.ControlMessage, 1)
	fa.reply = func(m protocol.ControlMessage) protocol.ControlMessage {
		got <- m
		return protocol.NewReply(m.RequestID, m.Session, "")
	}
	url := ts.URL + "/v1/sandboxes/sbx-1/sessions/issue-7/input"
	resp, data := doJSON(t, http.MethodPost, url, strings.NewReader(`{"text":"adicione testes"}`))
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("status %d, corpo %s", resp.StatusCode, data)
	}
	if m := <-got; m.Session != "issue-7" || m.Text != "adicione testes" {
		t.Fatalf("mensagem: %+v", m)
	}
	for _, body := range []string{`{"text":""}`, `{`, `{"text":"` + strings.Repeat("x", protocol.MaxInputSize+maxSessionBody) + `"}`} {
		if resp, data := doJSON(t, http.MethodPost, url, strings.NewReader(body)); errorCode(t, data) != codeInvalidRequest {
			t.Errorf("status %d, corpo %s", resp.StatusCode, data)
		}
	}
}

func TestVariavelChegaASandboxLigada(t *testing.T) {
	srv, ts := newTestServer(t, 0)
	fa := startFakeAgent(t, testCtx(t), srv, ts, "sbx-1")
	got := make(chan protocol.ControlMessage, 2)
	fa.reply = func(m protocol.ControlMessage) protocol.ControlMessage {
		got <- m
		return protocol.NewReply(m.RequestID, "", "")
	}
	url := ts.URL + "/v1/sandboxes/sbx-1/env/STRIPE_KEY"
	if resp, data := doJSON(t, http.MethodPut, url, strings.NewReader(`{"value":"sk_1"}`)); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("gravar: %d %s", resp.StatusCode, data)
	}
	if m := <-got; m.Type != protocol.TypeSetEnv || m.EnvName != "STRIPE_KEY" || m.Text != "sk_1" || m.Unset {
		t.Fatalf("gravar: %+v", m)
	}
	if resp, data := doJSON(t, http.MethodDelete, url, nil); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("apagar: %d %s", resp.StatusCode, data)
	}
	if m := <-got; !m.Unset || m.Text != "" {
		t.Fatalf("apagar: %+v", m)
	}
	for name, c := range map[string]struct{ url, body string }{
		"corpo torto":   {url, `{`},
		"nome de shell": {ts.URL + "/v1/sandboxes/sbx-1/env/A-B", `{"value":"1"}`},
		"grande demais": {url, `{"value":"` + strings.Repeat("x", protocol.MaxEnvValue+1) + `"}`},
	} {
		if resp, data := doJSON(t, http.MethodPut, c.url, strings.NewReader(c.body)); errorCode(t, data) != codeInvalidRequest {
			t.Errorf("%s: %d %s", name, resp.StatusCode, data)
		}
	}
}

func TestAnotacaoChegaASessao(t *testing.T) {
	srv, ts := newTestServer(t, 0)
	fa := startFakeAgent(t, testCtx(t), srv, ts, "sbx-1")
	got := make(chan protocol.ControlMessage, 1)
	fa.reply = func(m protocol.ControlMessage) protocol.ControlMessage {
		got <- m
		return protocol.NewReply(m.RequestID, "", "")
	}
	url := ts.URL + "/v1/sandboxes/sbx-1/sessions/s1/notes"
	if resp, data := doJSON(t, http.MethodPost, url, strings.NewReader(`{"text":"Pede a variável X","want":"X"}`)); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("anotar: %d %s", resp.StatusCode, data)
	}
	if m := <-got; m.Type != protocol.TypeSessionNote || m.Session != "s1" || m.EnvName != "X" || m.Text != "Pede a variável X" {
		t.Fatalf("anotação: %+v", m)
	}
	for name, body := range map[string]string{"corpo torto": `{`, "vazia": `{"text":""}`} {
		if resp, data := doJSON(t, http.MethodPost, url, strings.NewReader(body)); errorCode(t, data) != codeInvalidRequest {
			t.Errorf("%s: %d %s", name, resp.StatusCode, data)
		}
	}
}

// Um texto aceito só vai a um agentd que sabe conferir a linha antes de digitar.
func TestSugestaoExigeUmAgentdQueAConheca(t *testing.T) {
	srv, ts := newTestServer(t, 0)
	fa := startFakeAgent(t, testCtx(t), srv, ts, "sbx-1")
	asked := make(chan protocol.ControlMessage, 4)
	fa.reply = func(m protocol.ControlMessage) protocol.ControlMessage {
		asked <- m
		reply := protocol.NewReply(m.RequestID, m.Session, "")
		reply.Delivery = protocol.DeliverySent
		return reply
	}
	suggest := func(sandbox, session, body string) (int, string) {
		resp, data := doJSON(t, http.MethodPost, ts.URL+"/v1/sandboxes/"+sandbox+"/sessions/"+session+"/suggest", strings.NewReader(body))
		return resp.StatusCode, string(data)
	}
	const body = `{"createdAt":"2026-01-02T03:04:05Z","text":"x","lineEmpty":true}`
	if status, data := suggest("sbx-1", "s1", body); status != http.StatusConflict || !strings.Contains(data, codeSandboxOutdated) {
		t.Errorf("agentd antigo: %d %s", status, data)
	}
	if status, data := suggest("nao", "s1", body); status != http.StatusNotFound || !strings.Contains(data, codeSandboxNotFound) {
		t.Errorf("sandbox desconectada: %d %s", status, data)
	}
	for name, bad := range map[string][2]string{
		"sem texto": {"s1", `{"createdAt":"2026-01-02T03:04:05Z"}`}, "sessão inválida": {"S1", body}, "não é JSON": {"s1", "x"},
		"grande demais": {"s1", `{"text":"` + strings.Repeat("a", protocol.MaxInputSize+1) + `"}`},
	} {
		if status, data := suggest("sbx-1", bad[0], bad[1]); status != http.StatusBadRequest {
			t.Errorf("%s: %d %s", name, status, data)
		}
	}
	if len(asked) != 0 {
		t.Fatalf("o agentd foi chamado: %+v", <-asked)
	}
	agent, err := srv.Hub().agent("sbx-1")
	if err != nil {
		t.Fatal(err)
	}
	agent.features = []string{protocol.FeatureSuggest}
	if status, data := suggest("sbx-1", "s1", body); status != http.StatusOK || !strings.Contains(data, `"delivery":"sent"`) {
		t.Errorf("entregue: %d %s", status, data)
	}
	if m := <-asked; m.Type != protocol.TypeSuggestInput || m.Text != "x" || !m.LineEmpty || m.SessionCreatedAt.Year() != 2026 {
		t.Errorf("pedido: %+v", m)
	}
}
