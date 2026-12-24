package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/sharing"
	"remote-agents/internal/protocol"
)

// newDrivable é a sessão compartilhada com a política ligada e a Bia acompanhando.
func newDrivable(t *testing.T) (s *sharedScene, share string, viewer *websocket.Conn) {
	t.Helper()
	s = newSharedScene(t)
	s.live.ownerIn.Store(true)
	s.call(s.ops, http.MethodPut, "/organization", `{"name":"Acme","policy":{"maintainersEdit":false,"sharing":{"drive":true}}}`, http.StatusOK)
	share = s.invite()
	viewer, _ = s.open(share)
	return s, share, viewer
}

func (s *sharedScene) give(share string, want int) string {
	s.t.Helper()
	return s.call(s.ana, http.MethodPost, "/sandboxes/sbx-1/shares/"+share+"/control", `{"seconds":900}`, want)
}

func (s *sharedScene) dialDrive(c *http.Client, share, origin string) (*websocket.Conn, *http.Response, error) {
	return websocket.Dial(testContext(s.t), s.ts.URL+"/api/v1/shared-sessions/"+share+"/control?notices=recording", &websocket.DialOptions{HTTPClient: c, HTTPHeader: http.Header{"Origin": {origin}}})
}

func (s *sharedScene) drive(share string) (driver, screen *websocket.Conn) {
	s.t.Helper()
	driver, _, err := s.dialDrive(s.bia, share, localUI)
	if err != nil {
		s.t.Fatal(err)
	}
	s.t.Cleanup(func() { driver.CloseNow() })
	screen = <-s.screens
	s.t.Cleanup(func() { screen.CloseNow() })
	return driver, screen
}

func TestConduzirPelaAPI(t *testing.T) {
	s, share, viewer := newDrivable(t)
	var control sharing.Control
	if err := json.Unmarshal([]byte(s.give(share, http.StatusOK)), &control); err != nil || control.ExpiresAt.IsZero() || control.Connected {
		t.Fatalf("%+v %v", control, err)
	}
	if got := s.call(s.bia, http.MethodGet, "/shared-sessions", "", http.StatusOK); !strings.Contains(got, `"controlUntil":"`) {
		t.Errorf("recebidas: %s", got)
	}
	driver, screen := s.drive(share)
	ctx := testContext(t)
	_ = driver.Write(ctx, websocket.MessageText, []byte(`{"type":"resize","cols":10,"rows":10}`))
	for _, key := range []string{"segredo-digitado", "\r"} {
		_ = driver.Write(ctx, websocket.MessageBinary, []byte(key))
		if typ, got, err := screen.Read(ctx); err != nil || typ != websocket.MessageBinary || string(got) != key {
			t.Fatalf("chegou à sandbox: %v %q %v", typ, got, err)
		}
	}
	_ = screen.Write(ctx, websocket.MessageBinary, []byte("tela"))
	if _, got, err := driver.Read(ctx); err != nil || string(got) != "tela" {
		t.Fatalf("%q %v", got, err)
	}
	if s.driver != "Bia" {
		t.Errorf("nome pedido ao Relay: %q", s.driver)
	}
	s.call(s.ana, http.MethodDelete, "/sandboxes/sbx-1/shares/"+share+"/control", "", http.StatusNoContent)
	s.closed(driver, closeControlEnded, string(sharing.ControlTaken))
	if _, got, err := screen.Read(ctx); err == nil {
		t.Errorf("chegou à sandbox depois do corte: %q", got)
	}
	audit := s.call(s.ops, http.MethodGet, "/audit", "", http.StatusOK)
	for _, want := range []string{"session.control_give", "session.control_start", "session.control_end", "motivo=retomado"} {
		if !strings.Contains(audit, want) {
			t.Errorf("a auditoria não diz %q", want)
		}
	}
	if strings.Contains(audit, "segredo-digitado") {
		t.Error("o texto digitado foi para a auditoria")
	}
	// Reabrir diz por que não dá; acompanhar continua.
	again, _, err := s.dialDrive(s.bia, share, localUI)
	if err != nil {
		t.Fatal(err)
	}
	s.closed(again, closeControlEnded, string(sharing.ControlOff))
	if err := viewer.Ping(viewer.CloseRead(ctx)); err != nil {
		t.Errorf("quem conduzia deixou de ver: %v", err)
	}
}

// O que o Relay viu encerra o controle, com o motivo.
func TestORelayEncerraOControle(t *testing.T) {
	for code, why := range map[websocket.StatusCode]sharing.Reason{protocol.StatusOwnerTyped: sharing.ControlTaken, protocol.StatusOwnerLeft: sharing.OwnerLeft} {
		s, share, _ := newDrivable(t)
		s.give(share, http.StatusOK)
		driver, screen := s.drive(share)
		go screen.Close(code, "")
		s.closed(driver, closeControlEnded, string(why))
		if left, err := s.store.SessionDrives(context.Background(), cp.DriveFilter{}); err != nil || len(left) != 0 {
			t.Errorf("o controle ficou: %+v %v", left, err)
		}
	}
	// A conexão que caiu não encerra nada: a pessoa volta.
	s, share, _ := newDrivable(t)
	s.give(share, http.StatusOK)
	driver, screen := s.drive(share)
	screen.CloseNow()
	s.closed(driver, websocket.StatusTryAgainLater, "")
	s.drive(share)
}

func TestConduzirRecusadoPelaAPI(t *testing.T) {
	s, share, _ := newDrivable(t)
	s.live.ownerIn.Store(false)
	if got := s.give(share, http.StatusConflict); !strings.Contains(got, sharing.OwnerAway) {
		t.Errorf("sem o dono: %s", got)
	}
	s.live.ownerIn.Store(true)
	s.give(share, http.StatusOK)
	for name, c := range map[string]struct {
		who    *http.Client
		origin string
		want   int
	}{
		"outro site":      {s.bia, "https://example.com", http.StatusForbidden},
		"sem login":       {http.DefaultClient, localUI, http.StatusUnauthorized},
		"a própria dona":  {s.ana, localUI, http.StatusNotFound},
		"quem administra": {s.ops, localUI, http.StatusNotFound},
	} {
		if _, resp, err := s.dialDrive(c.who, share, c.origin); err == nil || resp == nil || resp.StatusCode != c.want {
			t.Errorf("%s: %v", name, err)
		}
	}
	s.call(s.ana, http.MethodPost, "/sandboxes/sbx-1/shares/"+share+"/control", `{`, http.StatusBadRequest)
	s.call(s.ana, http.MethodPost, "/sandboxes/sbx-1/shares/"+share+"/control", `{"seconds":1}`, http.StatusUnprocessableEntity)

	refuse := func(err error) {
		s.relay.mu.Lock()
		defer s.relay.mu.Unlock()
		s.relay.watch = func(context.Context, string, string) (*websocket.Conn, error) { return nil, err }
	}
	refused := func(code websocket.StatusCode, why string) {
		t.Helper()
		driver, _, err := s.dialDrive(s.bia, share, localUI)
		if err != nil {
			t.Fatal(err)
		}
		defer driver.CloseNow()
		s.closed(driver, code, why)
	}
	refuse(conflict{})
	refused(closeUnsupported, "")
	// Só o controle acaba: a tela volta a acompanhar, com o motivo.
	for code, why := range map[string]sharing.Reason{"owner_away": sharing.OwnerLeft, "owner_typed": sharing.ControlTaken, "sandbox_outdated": sharing.ControlOutdated} {
		refuse(relayRefusal{code: code})
		refused(closeControlEnded, string(why))
		if left, err := s.store.SessionDrives(context.Background(), cp.DriveFilter{}); err != nil || len(left) != 0 {
			t.Errorf("%s: o controle ficou: %+v %v", code, left, err)
		}
		s.give(share, http.StatusOK)
	}
	// O Relay de uma versão anterior não tem a rota: o controle espera por ele.
	refuse(oldRelay{})
	refused(closeControlEnded, "A plataforma está sendo atualizada. Tente em alguns minutos.")
	if left, err := s.store.SessionDrives(context.Background(), cp.DriveFilter{}); err != nil || len(left) != 1 {
		t.Errorf("a atualização gastou o controle: %+v %v", left, err)
	}
	s.call(s.bia, http.MethodDelete, "/shared-sessions/"+share+"/control", "", http.StatusNoContent)
	refused(closeControlEnded, string(sharing.ControlOff))
}

// O uso do login que está com o terminal aberto é o que mantém o controle, e só enquanto a
// tela está aberta.
func TestTerminalDoDonoContaComoPresenca(t *testing.T) {
	s, share, _ := newDrivable(t)
	opened := make(chan struct{}, 1)
	s.relay.serve = func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true}) // a origem já foi conferida
		if err != nil {
			return
		}
		defer conn.CloseNow()
		opened <- struct{}{}
		<-conn.CloseRead(r.Context()).Done()
	}
	s.give(share, http.StatusOK)
	logins, err := s.store.ListWebLogins(context.Background(), s.anaID)
	if err != nil || len(logins) != 1 {
		t.Fatalf("%+v %v", logins, err)
	}
	// Um uso à frente do relógio se distingue do instante em que o controle foi dado.
	if err := s.store.TouchWebLogin(context.Background(), logins[0].ID, time.Now().Add(10*time.Minute)); err != nil {
		t.Fatal(err)
	}
	idleIn := func() int64 {
		var got sharing.Overview
		if err := json.Unmarshal([]byte(s.call(s.ana, http.MethodGet, "/sandboxes/sbx-1/sessions/s1/shares", "", http.StatusOK)), &got); err != nil || len(got.Shares) != 1 || got.Shares[0].Control == nil {
			t.Fatalf("%+v %v", got, err)
		}
		return *got.Shares[0].Control.IdleIn
	}
	if got := idleIn(); got > 300 {
		t.Errorf("sem a sessão aberta, o uso contou: %d s", got)
	}
	terminal, _, err := websocket.Dial(testContext(t), s.ts.URL+"/api/v1/sandboxes/sbx-1/sessions/s1/terminal", &websocket.DialOptions{HTTPClient: s.ana, HTTPHeader: http.Header{"Origin": {localUI}}})
	if err != nil {
		t.Fatal(err)
	}
	defer terminal.CloseNow()
	<-opened
	if got := idleIn(); got < 800 {
		t.Errorf("com a sessão aberta, o uso não contou: %d s", got)
	}
}

type oldRelay struct{}

func (oldRelay) Error() string     { return "404" }
func (oldRelay) HTTPStatus() int   { return http.StatusNotFound }
func (oldRelay) ErrorCode() string { return "" }

type relayRefusal struct {
	conflict
	code string
}

func (r relayRefusal) ErrorCode() string { return r.code }

// Tirar o direito da pessoa corta as duas telas dela, na hora.
func TestBloquearCortaQuemConduz(t *testing.T) {
	for name, do := range map[string]func(*sharedScene){
		"bloquear": func(s *sharedScene) {
			s.call(s.ops, "PUT", "/access/people/"+s.biaID, `{"role":"dev","disabled":true}`, 204)
		},
		"o time":    func(s *sharedScene) { s.call(s.ops, "DELETE", "/teams/web/members/"+s.biaID, "", 204) },
		"suspender": func(s *sharedScene) { s.call(s.ana, "POST", "/sandboxes/sbx-1/suspend", "", 202) },
	} {
		t.Run(name, func(t *testing.T) {
			s, share, viewer := newDrivable(t)
			s.give(share, http.StatusOK)
			driver, screen := s.drive(share)
			do(s)
			code, why := closeAccessEnded, sharing.Lost
			if name == "suspender" {
				code, why = closeSessionEnded, sharing.SessionEnded
			}
			s.closed(driver, code, string(why))
			s.closed(viewer, code, string(why))
			if _, got, err := screen.Read(testContext(t)); err == nil {
				t.Errorf("uma tecla passou: %q", got)
			}
			s.svc.Wait()
		})
	}
	// Desligar a regra tira o controle, e a pessoa continua vendo.
	s, share, viewer := newDrivable(t)
	s.give(share, http.StatusOK)
	driver, _ := s.drive(share)
	s.call(s.ops, http.MethodPut, "/teams/web", `{"name":"web","policy":{"maintainersEdit":false,"sharing":{"drive":false}}}`, http.StatusOK)
	s.closed(driver, closeControlEnded, string(sharing.ControlOff))
	if err := viewer.Ping(viewer.CloseRead(testContext(t))); err != nil {
		t.Errorf("deixou de ver: %v", err)
	}
	s.give(share, http.StatusForbidden)
}
