package relay

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"remote-agents/internal/protocol"
)

// driveScene é uma sandbox com a tela do dono aberta na sessão s1.
type driveScene struct {
	*testing.T
	ctx          context.Context
	srv          *Server
	ts           *httptest.Server
	control      *websocket.Conn
	owner, agent *websocket.Conn // as duas pontas do terminal do dono
}

// newDriveScene confere o dono a cada ping.
func newDriveScene(t *testing.T, ping time.Duration) *driveScene {
	t.Helper()
	s := &driveScene{T: t, ctx: testCtx(t)}
	s.srv, s.ts = newTestServer(t, 0)
	s.srv.cfg.OwnerPing = ping
	control, _, err := websocket.Dial(s.ctx, wsURL(s.ts, "/v1/agent/connect"), authHeader(tok("sbx-1")))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { control.CloseNow() })
	if err := wsjson.Write(s.ctx, control, protocol.NewHello("sbx-1", "teste", protocol.FeatureDrive)); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return s.srv.Hub().Has("sbx-1") })
	s.control = control
	s.owner, s.agent, _ = s.open("/v1/sandboxes/sbx-1/sessions/s1/terminal")
	waitFor(t, func() bool { return s.srv.seats.count("sbx-1")["s1"] == 1 })
	return s
}

// open abre uma tela e devolve a ponta de quem a vê, a do agentd e o pedido que ele recebeu.
func (s *driveScene) open(path string) (viewer, stream *websocket.Conn, msg protocol.ControlMessage) {
	s.Helper()
	viewer, _, err := websocket.Dial(s.ctx, wsURL(s.ts, path), nil)
	if err != nil {
		s.Fatal(err)
	}
	s.Cleanup(func() { viewer.CloseNow() })
	if err := wsjson.Read(s.ctx, s.control, &msg); err != nil {
		s.Fatal(err)
	}
	stream, _, err = websocket.Dial(s.ctx, wsURL(s.ts, "/v1/agent/streams/"+msg.StreamID), authHeader(tok("sbx-1")))
	if err != nil {
		s.Fatal(err)
	}
	s.Cleanup(func() { stream.CloseNow() })
	return viewer, stream, msg
}

func (s *driveScene) drive() (guest, stream *websocket.Conn) {
	s.Helper()
	guest, stream, msg := s.open("/v1/sandboxes/sbx-1/sessions/s1/drive?driver=Bia")
	if msg.Type != protocol.TypeDriveTerminal || msg.Session != "s1" || msg.Driver != "Bia" {
		s.Fatalf("pedido ao agentd: %+v", msg)
	}
	return guest, stream
}

func (s *driveScene) write(conn *websocket.Conn, typ websocket.MessageType, text string) {
	s.Helper()
	if err := conn.Write(s.ctx, typ, []byte(text)); err != nil {
		s.Fatal(err)
	}
}

func (s *driveScene) reads(conn *websocket.Conn, want string) {
	s.Helper()
	if _, got, err := conn.Read(s.ctx); err != nil || string(got) != want {
		s.Fatalf("chegou %q, esperava %q: %v", got, want, err)
	}
}

func (s *driveScene) closes(conn *websocket.Conn, code websocket.StatusCode) {
	s.Helper()
	if _, got, err := conn.Read(s.ctx); websocket.CloseStatus(err) != code {
		s.Fatalf("esperava fechar com %d: %q %v", code, got, err)
	}
}

func TestQuemConduzDigitaAteODonoDigitar(t *testing.T) {
	s := newDriveScene(t, time.Minute)
	guest, stream := s.drive()
	s.write(guest, websocket.MessageText, `{"type":"resize","cols":10,"rows":10}`)
	s.write(guest, websocket.MessageBinary, "ls\r")
	s.reads(stream, "ls\r") // o tamanho não passou
	s.write(stream, websocket.MessageBinary, "tela")
	s.reads(guest, "tela")

	// O que o terminal do dono responde sozinho, o mouse e o tamanho não retomam nada.
	for _, quiet := range []string{"\x1b[I", "\x1b[<0;10;5M\x1b[<0;10;5m", "\x1b[M !!", "\x1b[12;40R"} {
		s.write(s.owner, websocket.MessageBinary, quiet)
		s.reads(s.agent, quiet)
	}
	s.write(s.owner, websocket.MessageText, `{"type":"resize","cols":80,"rows":24}`)
	s.reads(s.agent, `{"type":"resize","cols":80,"rows":24}`)
	s.write(guest, websocket.MessageBinary, "a")
	s.reads(stream, "a")

	s.write(s.owner, websocket.MessageBinary, "x")
	s.closes(guest, protocol.StatusOwnerTyped)
	s.reads(s.agent, "x")
	if _, got, err := stream.Read(s.ctx); err == nil {
		t.Errorf("uma tecla passou depois do corte: %q", got)
	}
	waitFor(t, func() bool { return s.srv.Terminals() == 1 })
}

func TestSemODonoNinguemConduz(t *testing.T) {
	s := newDriveScene(t, time.Minute)
	guest, _ := s.drive()
	again, _ := s.drive() // a mesma pessoa recarregou a página
	if _, _, err := guest.Read(s.ctx); err == nil {
		t.Error("as duas conexões ficaram")
	}
	second, _, _ := s.open("/v1/sandboxes/sbx-1/sessions/s1/terminal")
	waitFor(t, func() bool { return s.srv.seats.count("sbx-1")["s1"] == 2 })
	s.owner.Close(websocket.StatusNormalClosure, "")
	waitFor(t, func() bool { return s.srv.seats.count("sbx-1")["s1"] == 1 })
	second.Close(websocket.StatusNormalClosure, "")
	s.closes(again, protocol.StatusOwnerLeft)
	if got := s.srv.seats.count("sbx-1"); len(got) != 0 {
		t.Errorf("telas que ficaram: %v", got)
	}
	s.refused("sbx-1/sessions/s1/drive?driver=Bia", http.StatusConflict, codeOwnerAway)
}

// O computador do dono que dormiu não fecha a conexão: ela só para de responder.
func TestDonoQueNaoRespondeDerrubaOControle(t *testing.T) {
	s := newDriveScene(t, 50*time.Millisecond)
	guest, _ := s.drive()
	s.closes(guest, protocol.StatusOwnerLeft) // ninguém lê a ponta do dono
}

func TestDonoQueRespondeMantemOControle(t *testing.T) {
	s := newDriveScene(t, 50*time.Millisecond)
	go func() { _, _, _ = s.owner.Read(s.ctx) }() // só quem lê responde ao ping
	guest, stream := s.drive()
	time.Sleep(200 * time.Millisecond)
	s.write(guest, websocket.MessageBinary, "ls")
	s.reads(stream, "ls")
}

func TestFimDaSessaoConduzida(t *testing.T) {
	for want, end := range map[websocket.StatusCode]func(*websocket.Conn){
		websocket.StatusNormalClosure:  func(c *websocket.Conn) { c.Close(websocket.StatusNormalClosure, "") },
		protocol.StatusSessionNotFound: func(c *websocket.Conn) { c.Close(protocol.StatusSessionNotFound, "") },
		websocket.StatusTryAgainLater:  func(c *websocket.Conn) { c.CloseNow() },
	} {
		s := newDriveScene(t, time.Minute)
		guest, stream := s.drive()
		end(stream)
		s.closes(guest, want)
	}
}

func (s *driveScene) refused(path string, status int, code string) {
	s.Helper()
	resp, err := http.Get(s.ts.URL + "/v1/sandboxes/" + path)
	if err != nil {
		s.Fatal(err)
	}
	defer resp.Body.Close()
	var body errorBody
	_ = json.NewDecoder(resp.Body).Decode(&body)
	if resp.StatusCode != status || body.Error.Code != code {
		s.Errorf("%s: %d %+v", path, resp.StatusCode, body)
	}
}

func TestConduzirRecusado(t *testing.T) {
	s := newDriveScene(t, time.Minute)
	connectAgent(t, s.ctx, s.srv, s.ts, "antiga")
	s.refused("antiga/sessions/s1/drive?driver=Bia", http.StatusConflict, codeSandboxOutdated)
	s.refused("nenhuma/sessions/s1/drive?driver=Bia", http.StatusNotFound, codeSandboxNotFound)
	s.refused("sbx-1/sessions/outra/drive?driver=Bia", http.StatusConflict, codeOwnerAway)
	for _, name := range []string{"", "a%0ab", "%20"} {
		s.refused(fmt.Sprintf("sbx-1/sessions/s1/drive?driver=%s", name), http.StatusBadRequest, codeInvalidRequest)
	}
}

func TestListaDizOndeODonoEsta(t *testing.T) {
	s := newDriveScene(t, time.Minute)
	resp, err := http.Get(s.ts.URL + "/v1/sandboxes")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var body struct{ Items []SandboxInfo }
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil || len(body.Items) != 1 || body.Items[0].Terminals["s1"] != 1 {
		t.Errorf("%+v %v", body, err)
	}
}
