package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/preview"
	"remote-agents/internal/controlplane/sharing"
	"remote-agents/internal/protocol"
)

const localUI = "http://localhost:5173"

// liveSession é o Relay com a sessão s1 da sandbox aberta. O número de sugestões que
// ela diz ter não vale: quem conta é o control plane.
type liveSession struct {
	born atomic.Int64
	// ownerIn diz se a dona está com a s1 aberta.
	ownerIn atomic.Bool
	typed   typed
	files   files
	ports   atomic.Pointer[[]int]
	relay   *fakeRelay
}

func (l *liveSession) Screen(ctx context.Context, sandboxID, session string) (*websocket.Conn, error) {
	return l.relay.Watch(ctx, sandboxID, session)
}

func (l *liveSession) List(context.Context) ([]cp.LiveSandbox, error) {
	terminals := map[string]int{}
	if l.ownerIn.Load() {
		terminals["s1"] = 1
	}
	var ports []int
	if open := l.ports.Load(); open != nil {
		ports = *open
	}
	return []cp.LiveSandbox{{ID: "sbx-1", Ports: ports, Drives: true, RelayDrives: true, Attachments: true, Terminals: terminals, Reported: true, Sessions: []protocol.SessionInfo{{Name: "s1", CreatedAt: time.Unix(l.born.Load(), 0), Preview: []string{}, Suggestions: 7}}}}, nil
}

// sharedScene é a sandbox da Ana, no time web com a Bia, e a tela dela.
type sharedScene struct {
	harness
	t             *testing.T
	ana, bia, ops *http.Client
	anaID, biaID  string
	live          *liveSession
	screens       chan *websocket.Conn // a ponta da sandbox de cada tela aberta
	mu            sync.Mutex
	watched       []string
	driver        string
}

func newSharedScene(t *testing.T) *sharedScene {
	return newSharedSceneWith(t, nil)
}

func newSharedSceneWith(t *testing.T, previews *preview.Proxy) *sharedScene {
	t.Helper()
	live := &liveSession{}
	s := &sharedScene{live: live, harness: newHarnessLive(t, Config{PublicURL: "/", AllowedOrigins: []string{localUI}, Preview: previews}, live), t: t, screens: make(chan *websocket.Conn, 4)}
	s.ana, s.bia, s.ops = s.login(t, ana), s.login(t, bia), s.login(t, ops)
	s.anaID, s.biaID = person(t, s.store, ana).ID, person(t, s.store, bia).ID
	ctx := context.Background()
	for _, err := range []error{
		s.store.CreateTeam(ctx, cp.Team{ID: "web", Name: "web"}),
		s.store.AddMember(ctx, "web", s.anaID, cp.TeamMember),
		s.store.AddMember(ctx, "web", s.biaID, cp.TeamMember),
		s.store.CreateSandbox(ctx, cp.Sandbox{ID: "sbx-1", OwnerID: s.anaID, TeamID: "web", Title: "Loja", Blueprint: "linux-claude", State: cp.StateRunning, ProviderRef: "ref"}, cp.Quota{}),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	relay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		conn.SetReadLimit(1 << 20)
		s.screens <- conn
	}))
	t.Cleanup(relay.Close)
	s.relay.mu.Lock()
	s.relay.watch = func(ctx context.Context, sandboxID, session string) (*websocket.Conn, error) {
		s.mu.Lock()
		s.watched = append(s.watched, sandboxID+"/"+session)
		s.mu.Unlock()
		conn, _, err := websocket.Dial(ctx, relay.URL, nil)
		return conn, err
	}
	s.live.relay = s.relay
	s.relay.driving = func(name string) { s.mu.Lock(); defer s.mu.Unlock(); s.driver = name }
	s.relay.mu.Unlock()
	return s
}

func (s *sharedScene) call(c *http.Client, method, path, body string, want int) string {
	s.t.Helper()
	status, got := do(s.t, c, method, s.ts.URL+"/api/v1"+path, body, csrf)
	if status != want {
		s.t.Fatalf("%s %s: %d %s", method, path, status, got)
	}
	return got
}

func (s *sharedScene) invite() string {
	s.t.Helper()
	var made sharesBody
	_ = json.Unmarshal([]byte(s.call(s.ana, http.MethodPost, "/sandboxes/sbx-1/sessions/s1/shares", `{"email":"bia@x.com","seconds":3600}`, http.StatusCreated)), &made)
	if len(made.Shares) != 1 || made.Shares[0].Email != "bia@x.com" {
		s.t.Fatalf("convite: %+v", made)
	}
	return made.Shares[0].ID
}

func (s *sharedScene) dial(c *http.Client, id, origin string) (*websocket.Conn, *http.Response, error) {
	return websocket.Dial(testContext(s.t), s.ts.URL+"/api/v1/shared-sessions/"+id+"/terminal?notices=recording", &websocket.DialOptions{HTTPClient: c, HTTPHeader: http.Header{"Origin": {origin}}})
}

// open abre a tela como a Bia e devolve as duas pontas.
func (s *sharedScene) open(id string) (viewer, screen *websocket.Conn) {
	s.t.Helper()
	viewer, _, err := s.dial(s.bia, id, localUI)
	if err != nil {
		s.t.Fatal(err)
	}
	s.t.Cleanup(func() { viewer.CloseNow() })
	screen = <-s.screens
	s.t.Cleanup(func() { screen.CloseNow() })
	return viewer, screen
}

func testContext(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	return ctx
}

// closed espera a tela fechar em até um segundo, com o código e o motivo.
func (s *sharedScene) closed(viewer *websocket.Conn, code websocket.StatusCode, why string) {
	s.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	for {
		_, _, err := viewer.Read(ctx)
		if err == nil {
			continue
		}
		got, ok := errors.AsType[websocket.CloseError](err)
		if !ok || got.Code != code || why != "" && got.Reason != why {
			s.t.Errorf("fechamento: %v; esperava %d %q", err, code, why)
		}
		return
	}
}

func TestCompartilharAcompanharEParar(t *testing.T) {
	s := newSharedScene(t)
	id := s.invite()
	if got := s.call(s.bia, http.MethodGet, "/shared-sessions", "", http.StatusOK); !strings.Contains(got, id) || !strings.Contains(got, `"sandboxTitle":"Loja"`) || strings.Contains(got, "sbx-1") {
		t.Errorf("recebidas: %s", got)
	}
	viewer, screen := s.open(id)
	ctx := testContext(t)
	for _, typ := range []websocket.MessageType{websocket.MessageBinary, websocket.MessageText} {
		if err := viewer.Write(ctx, typ, []byte(`{"type":"resize","cols":10,"rows":10}`)); err != nil {
			t.Fatal(err)
		}
	}
	_ = screen.Write(ctx, websocket.MessageText, []byte(`{"type":"size","cols":80,"rows":24}`))
	_ = screen.Write(ctx, websocket.MessageBinary, []byte("tela"))
	for _, want := range []string{`{"type":"size","cols":80,"rows":24}`, "tela"} {
		if _, got, err := viewer.Read(ctx); err != nil || string(got) != want {
			t.Fatalf("%q %v", got, err)
		}
	}
	if got := s.call(s.ana, http.MethodGet, "/sandboxes/sbx-1/sessions/s1/shares", "", http.StatusOK); !strings.Contains(got, `"watching":true`) || !strings.Contains(got, `"maxSeconds":{"value":86400`) {
		t.Errorf("presença: %s", got)
	}
	s.call(s.ana, http.MethodDelete, "/sandboxes/sbx-1/shares/"+id, "", http.StatusNoContent)
	s.closed(viewer, closeAccessEnded, string(sharing.Revoked))
	if _, got, err := screen.Read(ctx); err == nil {
		t.Errorf("o que a Bia enviou chegou ao Relay: %q", got)
	}
	if _, resp, err := s.dial(s.bia, id, localUI); err == nil || resp.StatusCode != http.StatusNotFound {
		t.Errorf("reabrir depois de revogado: %v", err)
	}
	s.call(s.ana, http.MethodDelete, "/sandboxes/sbx-1/shares/"+id, "", http.StatusNotFound)
	if s.watched[0] != "sbx-1/s1" {
		t.Errorf("a sessão pedida ao Relay: %v", s.watched)
	}
	// O servidor registra a saída logo depois de fechar a conexão, e não antes.
	audit := ""
	for limit := time.Now().Add(10 * time.Second); !strings.Contains(audit, "session.watch_close") && time.Now().Before(limit); time.Sleep(5 * time.Millisecond) {
		audit = s.call(s.ops, http.MethodGet, "/audit", "", http.StatusOK)
	}
	for _, want := range []string{"session.share", "session.watch_open", "session.watch_close", "session.unshare", "com=bia@x.com", "motivo=revogado"} {
		if !strings.Contains(audit, want) {
			t.Errorf("a auditoria não diz %q: %s", want, audit)
		}
	}
}

// Cada coisa que tira o direito de ver fecha a tela aberta na hora.
func TestOQueFechaATelaAberta(t *testing.T) {
	for name, c := range map[string]struct {
		do   func(*sharedScene)
		code websocket.StatusCode
		why  sharing.Reason
	}{
		"parar tudo": {func(s *sharedScene) { s.call(s.ana, "DELETE", "/sandboxes/sbx-1/sessions/s1/shares", "", 204) }, closeAccessEnded, sharing.Revoked},
		"bloquear a pessoa": {func(s *sharedScene) {
			s.call(s.ops, "PUT", "/access/people/"+s.biaID, `{"role":"dev","disabled":true}`, 204)
		}, closeAccessEnded, sharing.Lost},
		"rebaixar a pessoa": {func(s *sharedScene) { rebaixada := bia; rebaixada.Role = cp.RoleAuditor; s.login(s.t, rebaixada) }, closeAccessEnded, sharing.Lost},
		"bloquear a dona": {func(s *sharedScene) {
			s.call(s.ops, "PUT", "/access/people/"+s.anaID, `{"role":"dev","disabled":true}`, 204)
		}, closeAccessEnded, sharing.Lost},
		"tirar do time": {func(s *sharedScene) { s.call(s.ops, "DELETE", "/teams/web/members/"+s.biaID, "", 204) }, closeAccessEnded, sharing.Lost},
		"apagar o time": {func(s *sharedScene) { s.call(s.ops, "DELETE", "/teams/web", "", 204) }, closeAccessEnded, sharing.Lost},
		"regra do time": {func(s *sharedScene) {
			s.call(s.ops, "PUT", "/teams/web", `{"name":"web","policy":{"maintainersEdit":false,"sharing":{"watch":false}}}`, 200)
		}, closeAccessEnded, sharing.Lost},
		"regra de todos": {func(s *sharedScene) {
			s.call(s.ops, "PUT", "/organization", `{"name":"Acme","policy":{"maintainersEdit":false,"sharing":{"watch":false}}}`, 200)
		}, closeAccessEnded, sharing.Lost},
		"suspender":        {func(s *sharedScene) { s.call(s.ana, "POST", "/sandboxes/sbx-1/suspend", "", 202) }, closeSessionEnded, sharing.SessionEnded},
		"apagar a sandbox": {func(s *sharedScene) { s.call(s.ana, "DELETE", "/sandboxes/sbx-1", "", 202) }, closeSessionEnded, sharing.SessionEnded},
		"encerrar a sessão": {func(s *sharedScene) {
			s.relay.answer = 204
			s.call(s.ana, "DELETE", "/sandboxes/sbx-1/sessions/s1", "", 204)
		}, closeSessionEnded, sharing.SessionEnded},
		"abrir outra igual": {func(s *sharedScene) { s.call(s.ana, "POST", "/sandboxes/sbx-1/sessions", `{"name":"s1"}`, 201) }, closeSessionEnded, sharing.SessionEnded},
		"sair da plataforma": {func(s *sharedScene) {
			if status, body := do(s.t, s.bia, "POST", s.ts.URL+"/api/auth/logout", "", csrf); status >= 300 {
				s.t.Fatalf("sair: %d %s", status, body)
			}
		}, closeAccessEnded, sharing.SignedOut},
	} {
		t.Run(name, func(t *testing.T) {
			s := newSharedScene(t)
			viewer, _ := s.open(s.invite())
			c.do(s)
			s.closed(viewer, c.code, string(c.why))
			s.svc.Wait() // a tela fecha antes de o fim ir para a auditoria
			audit := s.call(s.ops, http.MethodGet, "/audit", "", http.StatusOK)
			if end := strings.Contains(audit, "session.share_end") || strings.Contains(audit, "session.unshare"); end != (c.why != sharing.SignedOut) {
				t.Errorf("fim do convite na auditoria: %v", end)
			}
			if left, err := s.store.SessionShares(context.Background(), cp.ShareFilter{}); err != nil || (len(left) > 0) != (c.why == sharing.SignedOut) {
				t.Errorf("convites que ficaram: %+v %v", left, err)
			}
		})
	}
}

// O fim que vem da sandbox: a sessão que acabou leva o convite; a conexão que
// caiu, não.
func TestFimDaTelaPelaSandbox(t *testing.T) {
	s := newSharedScene(t)
	id := s.invite()
	viewer, screen := s.open(id)
	screen.CloseNow()
	s.closed(viewer, websocket.StatusTryAgainLater, "A conexão com a sandbox caiu.")
	viewer, screen = s.open(id)
	go screen.Close(websocket.StatusNormalClosure, "")
	s.closed(viewer, closeSessionEnded, string(sharing.SessionEnded))
	if got := s.call(s.bia, http.MethodGet, "/shared-sessions", "", http.StatusOK); strings.Contains(got, id) {
		t.Errorf("o convite da sessão encerrada ficou: %s", got)
	}
}

func TestTelaRecusada(t *testing.T) {
	s := newSharedScene(t)
	id := s.invite()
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
		if _, resp, err := s.dial(c.who, id, c.origin); err == nil || resp == nil || resp.StatusCode != c.want {
			t.Errorf("%s: %v", name, err)
		}
	}
	if got := s.call(s.bia, http.MethodGet, "/shared-sessions/"+id+"/terminal", "", http.StatusUpgradeRequired); !strings.Contains(got, "upgrade_required") {
		t.Errorf("sem WebSocket: %s", got)
	}
	s.relay.mu.Lock()
	open := s.relay.watch
	s.relay.watch = func(context.Context, string, string) (*websocket.Conn, error) { return nil, conflict{} }
	s.relay.mu.Unlock()
	refused := func(code websocket.StatusCode) {
		t.Helper()
		viewer, _, err := s.dial(s.bia, id, localUI)
		if err != nil {
			t.Fatal(err)
		}
		defer viewer.CloseNow()
		s.closed(viewer, code, "")
	}
	refused(closeUnsupported)
	s.relay.mu.Lock()
	s.relay.watch = nil
	s.relay.mu.Unlock()
	refused(websocket.StatusTryAgainLater)
	s.relay.mu.Lock()
	s.relay.watch = open
	s.relay.mu.Unlock()
	viewer, _ := s.open(id)
	_ = viewer.Write(testContext(t), websocket.MessageBinary, make([]byte, viewerReadLimit+1))
	s.closed(viewer, websocket.StatusMessageTooBig, "")
	// Quem saiu, de um jeito ou de outro, não conta como quem está vendo. O servidor
	// registra a saída logo depois de fechar a conexão, e não antes.
	var got string
	for limit := time.Now().Add(10 * time.Second); time.Now().Before(limit); time.Sleep(5 * time.Millisecond) {
		if got = s.call(s.ana, http.MethodGet, "/sandboxes/sbx-1/sessions/s1/shares", "", http.StatusOK); strings.Contains(got, `"watching":false`) {
			return
		}
	}
	t.Errorf("presença: %s", got)
}

type conflict struct{}

func (conflict) Error() string   { return "sandbox antiga" }
func (conflict) HTTPStatus() int { return http.StatusConflict }

func TestConvitesComCorpoTortoEBancoForaDoAr(t *testing.T) {
	s := newSharedScene(t)
	s.call(s.ana, http.MethodPost, "/sandboxes/sbx-1/sessions/s1/shares", `{`, http.StatusBadRequest)
	for _, body := range []string{`{"email":"ninguem@x.com","seconds":3600}`, `{"email":"bia@x.com","seconds":1}`} {
		s.call(s.ana, http.MethodPost, "/sandboxes/sbx-1/sessions/s1/shares", body, http.StatusUnprocessableEntity)
	}
	s.call(s.ana, http.MethodPost, "/sandboxes/sbx-1/sessions/sumiu/shares", `{"email":"bia@x.com","seconds":3600}`, http.StatusConflict)
	s.call(s.ana, http.MethodDelete, "/sandboxes/sbx-1/shares/shr-nenhum", "", http.StatusNotFound)
	h := newFaultyHarness(t)
	c := h.login(t, bia)
	h.db.Fail("SessionShares")
	if status, body := do(t, c, http.MethodGet, h.ts.URL+"/api/v1/shared-sessions", "", nil); status != http.StatusInternalServerError || strings.Contains(body, "falha simulada") {
		t.Errorf("banco fora do ar: %d %s", status, body)
	}
}

// Janela demais: a página só sabe o motivo se a conexão abrir e fechar com ele.
func TestJanelaAMaisDizOMotivo(t *testing.T) {
	s := newSharedScene(t)
	id := s.invite()
	for range 3 {
		s.open(id)
	}
	viewer, _, err := s.dial(s.bia, id, localUI)
	if err != nil {
		t.Fatal(err)
	}
	defer viewer.CloseNow()
	s.closed(viewer, closeFull, string(sharing.TooManyWindows))
}

// A resposta de abrir outra sessão se perdeu e ninguém apagou o convite: ele não
// vale para a nova.
func TestSessaoNovaDeMesmoNomeNaoAbre(t *testing.T) {
	s := newSharedScene(t)
	id := s.invite()
	s.live.born.Store(1)
	if _, resp, err := s.dial(s.bia, id, localUI); err == nil || resp.StatusCode != http.StatusNotFound {
		t.Errorf("abriu: %v", err)
	}
	if len(s.watched) != 0 {
		t.Errorf("a tela foi pedida ao Relay: %v", s.watched)
	}
}

// Só conta como acompanhar o que a pessoa chegou a ver.
func TestAberturaRegistradaSoComATela(t *testing.T) {
	s := newSharedScene(t)
	id := s.invite()
	opened := func() int {
		return strings.Count(s.call(s.ops, http.MethodGet, "/audit", "", http.StatusOK), `"session.watch_open"`)
	}
	s.call(s.bia, http.MethodGet, "/shared-sessions/"+id+"/terminal", "", http.StatusUpgradeRequired)
	viewer, screen := s.open(id)
	screen.CloseNow()
	s.closed(viewer, websocket.StatusTryAgainLater, "")
	if n := opened(); n != 0 {
		t.Errorf("sem tela, %d registros", n)
	}
	viewer, screen = s.open(id)
	if err := screen.Write(testContext(t), websocket.MessageBinary, []byte("oi")); err != nil {
		t.Fatal(err)
	}
	if _, _, err := viewer.Read(testContext(t)); err != nil {
		t.Fatal(err)
	}
	if n := opened(); n != 1 {
		t.Errorf("com a tela, %d registros", n)
	}
}

// Convidado pelo nome, quem administra vê a tela e só: digitar não chega, e a
// sandbox continua fechada para ele. Sem convite, a sessão não existe.
func TestQuemAdministraAcompanhaSeConvidado(t *testing.T) {
	s := newSharedScene(t)
	if _, resp, err := s.dial(s.ops, s.invite(), localUI); err == nil || resp.StatusCode != http.StatusNotFound {
		t.Errorf("sem convite: %v", err)
	}
	if err := s.store.AddMember(context.Background(), "web", person(t, s.store, ops).ID, cp.TeamMember); err != nil {
		t.Fatal(err)
	}
	var made sharesBody
	_ = json.Unmarshal([]byte(s.call(s.ana, http.MethodPost, "/sandboxes/sbx-1/sessions/s1/shares", `{"email":"ops@x.com","seconds":3600}`, http.StatusCreated)), &made)
	viewer, _, err := s.dial(s.ops, made.Shares[0].ID, localUI)
	if err != nil {
		t.Fatal(err)
	}
	defer viewer.CloseNow()
	screen := <-s.screens
	defer screen.CloseNow()
	if err := viewer.Write(testContext(t), websocket.MessageBinary, []byte("rm -rf")); err != nil {
		t.Fatal(err)
	}
	if err := screen.Write(testContext(t), websocket.MessageBinary, []byte("oi")); err != nil {
		t.Fatal(err)
	}
	if _, got, err := viewer.Read(testContext(t)); err != nil || string(got) != "oi" {
		t.Errorf("tela: %q %v", got, err)
	}
	short, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if _, got, err := screen.Read(short); err == nil {
		t.Errorf("o que ele digitou chegou ao Relay: %q", got)
	}
	s.call(s.ops, http.MethodGet, "/sandboxes/sbx-1/sessions/s1/terminal", "", http.StatusNotFound)
	s.call(s.ops, http.MethodGet, "/sandboxes/sbx-1/sessions/s1/shares", "", http.StatusNotFound)
}
