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

func (s *driveScene) drive() (guest, stream *websocket.Conn) { s.Helper(); return s.driveAs("drv-1") }

func (s *driveScene) driveAs(control string) (guest, stream *websocket.Conn) {
	s.Helper()
	guest, stream, msg := s.open("/v1/sandboxes/sbx-1/sessions/s1/drive?driver=Bia&control=" + control)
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
	s.refused("sbx-1/sessions/s1/drive?driver=Bia&control=drv-9", http.StatusConflict, codeOwnerAway)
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
	s.refused("antiga/sessions/s1/drive?driver=Bia&control=drv-9", http.StatusConflict, codeSandboxOutdated)
	s.refused("nenhuma/sessions/s1/drive?driver=Bia&control=drv-9", http.StatusNotFound, codeSandboxNotFound)
	s.refused("sbx-1/sessions/outra/drive?driver=Bia&control=drv-9", http.StatusConflict, codeOwnerAway)
	s.refused("sbx-1/sessions/s1/drive?driver=Bia", http.StatusBadRequest, codeInvalidRequest)
	for _, name := range []string{"", "a%0ab", "%20"} {
		s.refused(fmt.Sprintf("sbx-1/sessions/s1/drive?driver=%s&control=drv-9", name), http.StatusBadRequest, codeInvalidRequest)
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

func (s *driveScene) ends() map[string]protocol.DriveEnd {
	s.Helper()
	resp, err := http.Get(s.ts.URL + "/v1/sandboxes")
	if err != nil {
		s.Fatal(err)
	}
	defer resp.Body.Close()
	var body struct{ Items []SandboxInfo }
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil || len(body.Items) != 1 || !body.Items[0].Drives || !body.Items[0].RelayDrives {
		s.Fatalf("%+v %v", body, err)
	}
	return body.Items[0].DriveEnds
}

// drops derruba a conexão de quem conduz, sem encerrar o controle.
func (s *driveScene) drops(guest *websocket.Conn) {
	s.Helper()
	guest.CloseNow()
	key := seatKey{"sbx-1", "s1"}
	waitFor(s.T, func() bool {
		s.srv.seats.mu.Lock()
		defer s.srv.seats.mu.Unlock()
		return s.srv.seats.at[key].driver == nil
	})
}

// A tecla do dono retoma mesmo com quem conduz desconectado por um instante.
func TestODonoRetomaComQuemConduzDesconectado(t *testing.T) {
	s := newDriveScene(t, time.Minute)
	guest, _ := s.drive()
	s.drops(guest)
	again, _ := s.drive() // a queda, sozinha, não encerra nada
	s.drops(again)
	if ends := s.ends(); len(ends) != 0 {
		t.Fatalf("acabou sem o dono: %+v", ends)
	}
	s.write(s.owner, websocket.MessageBinary, "x")
	s.reads(s.agent, "x")
	if got := s.ends()["s1"]; got != (protocol.DriveEnd{Control: "drv-1"}) {
		t.Errorf("fim que o control plane lê: %+v", got)
	}
	s.refused("sbx-1/sessions/s1/drive?driver=Bia&control=drv-1", http.StatusConflict, codeOwnerTyped)
	s.driveAs("drv-2") // o dono deu de novo
	if ends := s.ends(); len(ends) != 0 {
		t.Errorf("o fim do anterior ficou: %+v", ends)
	}
}

// O dono que fechou a tela encerra o controle, mesmo que volte antes da pessoa.
func TestODonoSaiComQuemConduzDesconectado(t *testing.T) {
	s := newDriveScene(t, time.Minute)
	guest, _ := s.drive()
	s.drops(guest)
	s.owner.Close(websocket.StatusNormalClosure, "")
	waitFor(t, func() bool { return s.ends()["s1"] == protocol.DriveEnd{Control: "drv-1", OwnerLeft: true} })
	if n := s.srv.seats.count("sbx-1"); len(n) != 0 {
		t.Errorf("telas do dono: %v", n)
	}
	s.open("/v1/sandboxes/sbx-1/sessions/s1/terminal")
	waitFor(t, func() bool { return s.srv.seats.count("sbx-1")["s1"] == 1 })
	s.refused("sbx-1/sessions/s1/drive?driver=Bia&control=drv-1", http.StatusConflict, codeOwnerAway)

	// Sem ninguém na sessão, a lembrança tem prazo.
	seats := &s.srv.seats
	seats.mu.Lock()
	seats.at[seatKey{"sbx-1", "velha"}] = &seat{control: "drv-0", since: time.Now().Add(-2 * seatMemory)}
	seats.mu.Unlock()
	s.driveAs("drv-2")
	seats.mu.Lock()
	defer seats.mu.Unlock()
	if len(seats.at) != 1 {
		t.Errorf("a lembrança antiga ficou: %d", len(seats.at))
	}
}

// O Enter que retoma enviaria a linha que a pessoa deixou escrita: ele só retoma.
func TestOEnterQueRetomaNaoSegue(t *testing.T) {
	for name, drop := range map[string]bool{"conectada": false, "caiu agora": true} {
		t.Run(name, func(t *testing.T) {
			s := newDriveScene(t, time.Minute)
			guest, stream := s.drive()
			s.write(guest, websocket.MessageBinary, "rm -rf dados")
			s.reads(stream, "rm -rf dados")
			if drop {
				s.drops(guest)
			}
			s.write(s.owner, websocket.MessageBinary, "\r")
			if !drop {
				s.closes(guest, protocol.StatusOwnerTyped)
			}
			s.write(s.owner, websocket.MessageBinary, "\x03")
			s.reads(s.agent, "\x03") // o Enter não chegou antes
			s.write(s.owner, websocket.MessageBinary, "\r")
			s.reads(s.agent, "\r") // o segundo é só do dono
		})
	}
}
