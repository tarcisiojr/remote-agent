package agentd

import (
	"context"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/coder/websocket"

	"remote-agents/internal/protocol"
)

func TestQuemConduzDigitaENaoMudaOTamanho(t *testing.T) {
	srv := streamServer(t, func(ctx context.Context, conn *websocket.Conn) {
		_, _, _ = conn.Read(ctx) // o tamanho
		_ = conn.Write(ctx, websocket.MessageText, []byte(`{"type":"resize","cols":10,"rows":10}`))
		_ = conn.Write(ctx, websocket.MessageBinary, []byte("\x1b[I")) // o terminal respondeu sozinho
		_ = conn.Write(ctx, websocket.MessageBinary, []byte("l"))
		_ = conn.Write(ctx, websocket.MessageBinary, []byte("s\r"))
		conn.Close(websocket.StatusNormalClosure, "")
	})
	spawner := typedSpawner{make(chan *typedTerminal, 1)}
	cfg := testConfig(t, srv)
	var mu sync.Mutex
	var seen []string
	note := func(what string) { mu.Lock(); defer mu.Unlock(); seen = append(seen, what) }
	cfg.OnDriver = func(name string) { note("por " + name) }
	cfg.OnInput = func(session string, data []byte) { note(session + " " + string(data)) }
	agent, err := New(cfg, newFakeSessions("s1"), spawner, discardLog)
	if err != nil {
		t.Fatal(err)
	}
	if err := agent.serveDrive(testCtx(t), protocol.NewDriveTerminal("abc", "s1", "Bia")); err != nil {
		t.Fatal(err)
	}
	if term := <-spawner.spawned; string(term.typed) != "ls\r" || len(term.sizes) != 0 {
		t.Errorf("na sessão: %q %v", term.typed, term.sizes)
	}
	// O que passou por resposta do terminal não seguiu. A marca vem antes da primeira tecla, e uma vez.
	if want := []string{"por Bia", "s1 l", "s1 s\r"}; !slices.Equal(seen, want) {
		t.Errorf("anotado: %q", seen)
	}
}

// Com o tmux de verdade: quem conduz digita, sem mudar o tamanho da tela do dono.
func TestConduzirNoTmuxDeVerdade(t *testing.T) {
	tmux := realTmux(t)
	ctx := context.Background()
	if _, err := tmux.Create(ctx, "s1", `echo pronto; while read -r l; do echo "li:$l"; done`, nil); err != nil {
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
	_, ownerSees := spawn(tmux.AttachCommand("s1"), 120, 40)
	waitFor(t, func() bool {
		cols, rows, err := tmux.ScreenSize(ctx, "s1")
		return err == nil && cols == 120 && rows == 40
	})
	visit, err := tmux.Drive(ctx, "s1")
	if err != nil {
		t.Fatal(err)
	}
	guest, guestSees := spawn(visit.Command, 60, 10)
	waitFor(t, func() bool { return guestSees.has("pronto") })
	visit.Entered()
	if _, err := guest.Write([]byte("oi\r")); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return ownerSees.has("li:oi") })
	if cols, rows, err := tmux.ScreenSize(ctx, "s1"); err != nil || cols != 120 || rows != 40 {
		t.Errorf("a tela do dono mudou: %dx%d %v", cols, rows, err)
	}
	guest.Close()
	visit.Left()
	if _, err := tmux.Drive(ctx, "nao"); err == nil {
		t.Error("conduziu uma sessão que não existe")
	}
}

func TestCommitsDizemQuemConduziu(t *testing.T) {
	g := newSandboxGit(t)
	g.marks.AddDriver("Bia")
	g.marks.AddDriver("Bia")
	g.marks.AddDriver("")
	message := func(what string) string {
		t.Helper()
		if out, err := g.run(g.session, "", "commit", "-q", "--allow-empty", "-m", what); err != nil {
			t.Fatalf("%s %v", out, err)
		}
		out, err := g.run(g.session, "", "log", "-1", "--format=%B")
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	if got := message("um"); strings.Count(got, "Driven-By: Bia") != 1 || !strings.Contains(got, "Agent: ") {
		t.Errorf("mensagem:\n%s", got)
	}
	// Emendar não repete a marca, e troca a antiga pela de agora.
	g.marks.AddDriver("Caio")
	g.marks.AddDriver("Duda")
	if out, err := g.run(g.session, "", "commit", "-q", "--amend", "--allow-empty", "--no-edit"); err != nil {
		t.Fatalf("%s %v", out, err)
	}
	got, _ := g.run(g.session, "", "log", "-1", "--format=%B")
	if strings.Count(got, "Driven-By: ") != 2 || strings.Count(got, "Agent: ") != 1 || !strings.Contains(got, "Driven-By: mais 2 pessoas") {
		t.Errorf("emendado:\n%s", got)
	}
}

// Sem a marca da sessão, que a política desliga, quem conduziu também não aparece. E
// ninguém entra nela com um nome que injete outra linha.
func TestMarcaDeQuemConduziuSegueADaSessao(t *testing.T) {
	marks := GitMarks{Dir: t.TempDir(), Log: slog.New(slog.DiscardHandler)}
	marks.AddDriver("Bia")
	env := map[string]string{protocol.SessionEnv: "s1", GitMarksEnv: marks.Dir}
	if got := sessionTrailers(func(k string) string { return env[k] }); got != nil {
		t.Errorf("sessão sem marca: %q", got)
	}
	full := make([]string, protocol.MaxTrailers)
	for i := range full {
		full[i] = "Agent: x"
	}
	if got := withDrivers(full, []string{"Bia"}); len(got) != protocol.MaxTrailers {
		t.Errorf("passou do limite: %d linhas", len(got))
	}
	(GitMarks{Dir: "/dev/null/x", Log: marks.Log}).AddDriver("Bia") // sem onde gravar, só avisa
}
