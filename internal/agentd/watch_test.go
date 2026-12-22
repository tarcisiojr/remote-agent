package agentd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"remote-agents/internal/protocol"
)

func openWatch(t *testing.T, ctx context.Context, url string) *websocket.Conn {
	t.Helper()
	conn, _, err := websocket.Dial(ctx, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.CloseNow() })
	return conn
}

func readSize(t *testing.T, ctx context.Context, conn *websocket.Conn) protocol.TerminalControl {
	t.Helper()
	typ, data, err := conn.Read(ctx)
	var size protocol.TerminalControl
	if err != nil || typ != websocket.MessageText || json.Unmarshal(data, &size) != nil || size.Type != protocol.TypeSize {
		t.Fatalf("esperava o tamanho da tela: %v %q %v", typ, data, err)
	}
	return size
}

// typedTerminal guarda o que alguém tentou digitar.
type typedTerminal struct {
	fakeTerminal
	typed []byte
}

func (f *typedTerminal) Write(p []byte) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.typed = append(f.typed, p...)
	return len(p), nil
}

type typedSpawner struct{ spawned chan *typedTerminal }

func (s typedSpawner) Spawn(_ []string, cols, rows uint16) (Terminal, error) {
	term := &typedTerminal{fakeTerminal: fakeTerminal{initial: [2]uint16{cols, rows}, closed: make(chan struct{})}}
	s.spawned <- term
	return term, nil
}

func TestQuemAcompanhaVeOTamanhoENaoDigita(t *testing.T) {
	srv, ts := startRelay(t)
	spawner := typedSpawner{make(chan *typedTerminal, 1)}
	sessions := startAgent(t, srv, ts, spawner)
	ctx := testCtx(t)
	conn := openWatch(t, ctx, wsBase(ts)+"/v1/sandboxes/sbx-1/sessions/s1/watch")
	if size := readSize(t, ctx, conn); size.Cols != 120 || size.Rows != 40 {
		t.Fatalf("tamanho = %+v", size)
	}
	term := <-spawner.spawned
	if term.initial != [2]uint16{120, 40} {
		t.Fatalf("o terminal abriu com %v", term.initial)
	}
	for _, typ := range []websocket.MessageType{websocket.MessageBinary, websocket.MessageText} {
		if err := conn.Write(ctx, typ, []byte(`{"type":"resize","cols":10,"rows":10}`)); err != nil {
			t.Fatal(err)
		}
	}
	sessions.mu.Lock()
	sessions.grown = 5
	sessions.mu.Unlock()
	if size := readSize(t, ctx, conn); size.Rows != 45 {
		t.Fatalf("a mudança não chegou: %+v", size)
	}
	waitFor(t, func() bool { return term.lastSize() == [2]uint16{120, 45} })
	term.mu.Lock()
	if len(term.typed) != 0 || len(term.sizes) != 1 {
		t.Fatalf("quem só vê mexeu na sessão: %q %v", term.typed, term.sizes)
	}
	term.mu.Unlock()
	conn.Close(websocket.StatusNormalClosure, "")
	select {
	case <-term.closed:
	case <-ctx.Done():
		t.Fatal("o terminal ficou aberto depois de a pessoa sair")
	}
}

// streamServer é um Relay que só atende o fluxo, com o que o teste mandar.
func streamServer(t *testing.T, serve func(context.Context, *websocket.Conn)) *httptest.Server {
	t.Helper()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		serve(r.Context(), conn)
	}))
	t.Cleanup(ts.Close)
	return ts
}

// O agentd descarta o que recebe mesmo que o Relay deixe de descartar.
func TestAgentdDescartaAEntradaSemContarComORelay(t *testing.T) {
	received := make(chan struct{})
	srv := streamServer(t, func(ctx context.Context, conn *websocket.Conn) {
		_, _, _ = conn.Read(ctx) // o tamanho
		_ = conn.Write(ctx, websocket.MessageBinary, []byte("rm -rf /\r"))
		_ = conn.Write(ctx, websocket.MessageText, []byte(`{"type":"resize","cols":10,"rows":10}`))
		close(received)
		conn.Close(websocket.StatusNormalClosure, "")
	})
	spawner := typedSpawner{make(chan *typedTerminal, 1)}
	agent, err := New(testConfig(t, srv), newFakeSessions("s1"), spawner, discardLog)
	if err != nil {
		t.Fatal(err)
	}
	if err := agent.serveWatch(testCtx(t), protocol.NewWatchTerminal("abc", "s1")); err != nil {
		t.Fatal(err)
	}
	<-received
	if term := <-spawner.spawned; len(term.typed) != 0 || len(term.sizes) != 0 {
		t.Fatalf("a entrada chegou à sessão: %q %v", term.typed, term.sizes)
	}
}

func TestAcompanharSessaoQueNaoExiste(t *testing.T) {
	srv, ts := startRelay(t)
	startAgent(t, srv, ts, newFakeSpawner())
	ctx := testCtx(t)
	conn := openWatch(t, ctx, wsBase(ts)+"/v1/sandboxes/sbx-1/sessions/sumiu/watch")
	if _, _, err := conn.Read(ctx); websocket.CloseStatus(err) != protocol.StatusSessionNotFound {
		t.Fatalf("fechamento: %v", err)
	}
}

func TestAcompanharSemConseguirAbrirOTerminal(t *testing.T) {
	srv, ts := startRelay(t)
	startAgentCommand(t, srv, ts) // sem comando: Spawn falha
	ctx := testCtx(t)
	conn := openWatch(t, ctx, wsBase(ts)+"/v1/sandboxes/sbx-1/sessions/s1/watch")
	if _, _, err := conn.Read(ctx); websocket.CloseStatus(err) != websocket.StatusTryAgainLater {
		t.Fatalf("fechamento: %v", err)
	}
}

func TestTamanhoDaTela(t *testing.T) {
	for in, want := range map[string][2]uint16{
		"120\t40\toff": {120, 40}, "120\t40\ton": {120, 41}, "120\t40\t3": {120, 43},
		"": {}, "0\t0\toff": {}, "a\t40\toff": {}, "120\t70000\toff": {},
	} {
		cols, rows, err := parseScreenSize(strings.Split(in, "\t"))
		if [2]uint16{cols, rows} != want || (err != nil) != (want == [2]uint16{}) {
			t.Errorf("%q = %dx%d, %v", in, cols, rows, err)
		}
	}
}

// visitedTmux é um tmux de mentira com uma sessão, com a atividade e os clientes
// que o teste diz.
func visitedTmux(t *testing.T) (tmux *TmuxSessions, activity *int64, clients *string) {
	t.Helper()
	fake, tmux := newFakeTmux()
	if _, err := tmux.Create(context.Background(), "s1", "", nil); err != nil {
		t.Fatal(err)
	}
	activity, clients = new(int64), new(string)
	*activity = 1700000100
	tmux.Run = func(ctx context.Context, args ...string) ([]byte, error) {
		at := strconv.FormatInt(*activity, 10)
		switch args[2] {
		case "list-sessions":
			return fmt.Appendf(nil, "s1\t1700000000\t%s\t%d\t%s\n", at, strings.Count(*clients, "\n"), fake.panes["s1"]), nil
		case "list-clients":
			return []byte(*clients), nil
		case "display-message":
			return []byte(fake.panes["s1"] + "\t" + at + "\t120\t40\toff\n"), nil
		}
		return fake.run(ctx, args...)
	}
	return tmux, activity, clients
}

func TestEntradaDeQuemVeNaoContaComoUso(t *testing.T) {
	tmux, activity, clients := visitedTmux(t)
	ctx := context.Background()
	used := time.Unix(*activity, 0).UTC()
	check := func(what string, attached int, want time.Time) {
		t.Helper()
		list, err := tmux.List(ctx)
		if err != nil || len(list) != 1 {
			t.Fatalf("%s: %v %v", what, list, err)
		}
		if list[0].Attached != attached || !list[0].LastActivity.Equal(want) {
			t.Errorf("%s: %d conectados, último uso %v; esperava %d, %v", what, list[0].Attached, list[0].LastActivity, attached, want)
		}
	}
	*clients = "0\ts1\n"
	for i := range 3 { // reconectar não acumula
		visit, err := tmux.Watch(ctx, "s1")
		if err != nil {
			t.Fatal(err)
		}
		*activity, *clients = time.Now().Unix(), "0\ts1\n1\ts1\n"
		check("entrando", 1, used)
		visit.Entered()
		check("vendo", 1, used)
		*clients = "0\ts1\n"
		visit.Left()
		check("saiu", 1, used)
		if i == 0 {
			visit.Left() // de novo: não desconta duas vezes
		}
	}
	*activity = time.Now().Unix() + 60
	check("o dono digitou", 1, time.Unix(*activity, 0).UTC())
	if len(tmux.visits) != 0 {
		t.Errorf("a entrada antiga continua guardada: %v", tmux.visits)
	}
}

func TestAcompanharSoSessaoDaPlataforma(t *testing.T) {
	tmux, _, _ := visitedTmux(t)
	if _, err := tmux.Watch(context.Background(), "por-fora"); !errors.Is(err, ErrSessionNotFound) {
		t.Errorf("sessão feita por fora: %v", err)
	}
	run := tmux.Run
	for msg, want := range map[string]error{"can't find session: s1": ErrSessionNotFound, "outra falha": nil} {
		tmux.Run = func(ctx context.Context, args ...string) ([]byte, error) {
			if args[2] == "display-message" {
				return nil, errors.New(msg)
			}
			return run(ctx, args...)
		}
		_, err := tmux.Watch(context.Background(), "s1")
		if err == nil || want != nil && !errors.Is(err, want) {
			t.Errorf("%s: %v", msg, err)
		}
	}
	// O nome é o mesmo, e o programa, outro.
	tmux.Run = func(context.Context, ...string) ([]byte, error) { return []byte("$9,%9,9\t1\t80\t24\toff\n"), nil }
	if _, err := tmux.Watch(context.Background(), "s1"); !errors.Is(err, ErrSessionNotFound) {
		t.Errorf("sessão trocada: %v", err)
	}
}

// Com o tmux de verdade: quem vê não encolhe a tela, não digita, não recebe a
// área de transferência, não é um terminal conectado e não adia a suspensão.
func TestAcompanharNoTmuxDeVerdade(t *testing.T) {
	tmux := realTmux(t)
	ctx := context.Background()
	// Repete o que lê, e na linha "copia" pede a cópia ao terminal.
	const agent = `echo pronto; while read -r l; do case $l in copia) printf '\033]52;c;c2VncmVkbw==\a';; esac; printf 'li:%s \033[38;2;1;2;3mcor\033[0m\n' "$l"; done`
	if _, err := tmux.Create(ctx, "s1", agent, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := tmux.run(ctx, "set-option", "-g", "set-clipboard", "on"); err != nil {
		t.Fatal(err)
	}
	if _, err := tmux.run(ctx, "set-option", "-g", "window-size", "latest"); err != nil {
		t.Fatal(err)
	}
	spawn := func(command []string, cols, rows uint16) (Terminal, *recorder) {
		t.Helper()
		term, err := PTYSpawner{Env: []string{"TERM=xterm-256color"}}.Spawn(command, cols, rows)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { term.Close() })
		rec := &recorder{}
		go rec.copy(term)
		return term, rec
	}
	screen := func() [2]uint16 {
		t.Helper()
		cols, rows, err := tmux.ScreenSize(ctx, "s1")
		if err != nil {
			t.Fatal(err)
		}
		return [2]uint16{cols, rows}
	}
	info := func() protocol.SessionInfo {
		t.Helper()
		list, err := tmux.List(ctx)
		if err != nil || len(list) != 1 {
			t.Fatalf("%v %v", list, err)
		}
		return list[0]
	}

	owner, ownerSees := spawn(tmux.AttachCommand("s1"), 120, 40)
	waitFor(t, func() bool { return screen() == [2]uint16{120, 40} && info().Attached == 1 })
	used := info().LastActivity

	enter := func() (Terminal, *recorder, Visit) {
		t.Helper()
		visit, err := tmux.Watch(ctx, "s1")
		if err != nil {
			t.Fatal(err)
		}
		term, sees := spawn(visit.Command, visit.Cols, visit.Rows)
		waitFor(t, func() bool { return sees.has("pronto") })
		visit.Entered()
		return term, sees, visit
	}
	time.Sleep(1100 * time.Millisecond) // o tmux conta em segundos
	guest, guestSees, visit := enter()
	raw, _ := tmux.run(ctx, "display-message", "-p", "-t", "=s1:", "#{session_activity} #{session_attached}")
	t.Logf("no tmux: %s; uso de verdade: %d", strings.TrimSpace(string(raw)), used.Unix())
	if got := info(); !got.LastActivity.Equal(used) || got.Attached != 1 {
		t.Errorf("a entrada contou como uso: %v e %d conectados; antes, %v", got.LastActivity, got.Attached, used)
	}
	if _, err := guest.Write([]byte("intruso\r")); err != nil {
		t.Fatal(err)
	}
	if _, err := owner.Write([]byte("copia\r")); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return ownerSees.has("li:copia") && guestSees.has("li:copia") })
	waitFor(t, func() bool { return ownerSees.has("\x1b]52;") })
	if guestSees.has("\x1b]52;") {
		t.Error("a área de transferência chegou a quem só vê")
	}
	if ownerSees.has("intruso") || guestSees.has("intruso") {
		t.Error("o que quem vê digitou chegou à sessão")
	}
	if !guestSees.has("38;2;1;2;3") {
		t.Error("quem vê perdeu as cores")
	}
	if got := screen(); got != [2]uint16{120, 40} {
		t.Errorf("a tela de quem usa mudou para %v", got)
	}

	// O dono fecha a aba: sozinho, quem vê não encolhe a tela nem mantém a sessão em uso.
	owner.Close()
	waitFor(t, func() bool { return info().Attached == 0 })
	if got := screen(); got != [2]uint16{120, 40} {
		t.Errorf("sozinho, quem vê mudou a tela para %v", got)
	}
	guest.Close()
	visit.Left()
	idle := info().LastActivity
	for range 2 {
		time.Sleep(1100 * time.Millisecond)
		guest, _, visit := enter()
		if got := info(); !got.LastActivity.Equal(idle) || got.Attached != 0 {
			t.Errorf("reconectar adiou a suspensão: %v e %d conectados; antes, %v", got.LastActivity, got.Attached, idle)
		}
		guest.Close()
		visit.Left()
	}
	time.Sleep(1100 * time.Millisecond)
	spawn(tmux.AttachCommand("s1"), 120, 40)
	waitFor(t, func() bool { got := info(); return got.Attached == 1 && got.LastActivity.After(idle) })
}

// recorder guarda tudo que um terminal mostrou.
type recorder struct {
	mu  sync.Mutex
	out strings.Builder
}

func (r *recorder) copy(term Terminal) {
	buf := make([]byte, readBufferSize)
	for {
		n, err := term.Read(buf)
		r.mu.Lock()
		r.out.Write(buf[:n])
		r.mu.Unlock()
		if err != nil {
			return
		}
	}
}

func (r *recorder) has(text string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return strings.Contains(r.out.String(), text)
}

// O tmux que falha ou responde outra coisa não vira uma tela aberta nem uso a menos.
func TestAcompanharComOTmuxComDefeito(t *testing.T) {
	tmux, _, _ := visitedTmux(t)
	ctx := context.Background()
	visit, err := tmux.Watch(ctx, "s1")
	if err != nil {
		t.Fatal(err)
	}
	defer visit.Left()
	run := tmux.Run
	broken := func(command string, out string, fail error) {
		tmux.Run = func(ctx context.Context, args ...string) ([]byte, error) {
			if args[2] == command {
				return []byte(out), fail
			}
			return run(ctx, args...)
		}
	}
	down := errors.New("tmux travou")
	broken("list-clients", "", down)
	if _, err := tmux.List(ctx); !errors.Is(err, down) {
		t.Errorf("listar: %v", err)
	}
	broken("display-message", "", down)
	if _, err := tmux.Watch(ctx, "s1"); !errors.Is(err, down) {
		t.Errorf("entrar: %v", err)
	}
	if _, _, err := tmux.ScreenSize(ctx, "s1"); !errors.Is(err, down) {
		t.Errorf("tamanho: %v", err)
	}
	broken("display-message", "%99\t0\t120\t40\toff\n", nil)
	if _, err := tmux.Watch(ctx, "s1"); !errors.Is(err, ErrSessionNotFound) {
		t.Errorf("outra sessão com o mesmo nome: %v", err)
	}
}
