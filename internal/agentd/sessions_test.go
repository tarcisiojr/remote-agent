package agentd

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"testing"
	"time"

	"remote-agents/internal/protocol"
)

// realTmux devolve sessões tmux num socket exclusivo do teste, encerrado no fim.
func realTmux(t *testing.T) *TmuxSessions {
	t.Helper()
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux não instalado")
	}
	socket := fmt.Sprintf("ra-test-%d", time.Now().UnixNano())
	t.Cleanup(func() { _ = exec.Command("tmux", "-L", socket, "kill-server").Run() })
	return &TmuxSessions{Socket: socket, Dir: t.TempDir(), PreviewLines: 3}
}

func TestTmuxCicloDeVidaDaSessao(t *testing.T) {
	tmux := realTmux(t)
	tmux.InitCommand = "echo pronto-para-trabalhar"
	ctx := context.Background()

	if list, err := tmux.List(ctx); err != nil || len(list) != 0 {
		t.Fatalf("sem servidor deveria listar vazio: %v %v", list, err)
	}
	name, err := tmux.Create(ctx, "", "")
	if err != nil || name != "s1" {
		t.Fatalf("Create sem nome = %q, %v", name, err)
	}
	if _, err := tmux.Create(ctx, "fix-auth", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := tmux.Create(ctx, "fix-auth", ""); !errors.Is(err, ErrSessionExists) {
		t.Fatalf("nome repetido deveria falhar com ErrSessionExists: %v", err)
	}
	if _, err := tmux.Create(ctx, "Invalido", ""); !errors.Is(err, ErrInvalidSessionName) {
		t.Fatalf("nome inválido deveria falhar: %v", err)
	}

	waitFor(t, func() bool {
		list, _ := tmux.List(ctx)
		for _, s := range list {
			if s.Name == "s1" && strings.Contains(strings.Join(s.Preview, "\n"), "pronto-para-trabalhar") {
				return true
			}
		}
		return false
	})
	list, _ := tmux.List(ctx)
	if len(list) != 2 || list[0].CreatedAt.IsZero() || list[0].LastActivity.IsZero() {
		t.Fatalf("lista inesperada: %+v", list)
	}

	// Sessão com comando próprio e texto digitado depois.
	if _, err := tmux.Create(ctx, "tarefa", "echo comando-proprio"); err != nil {
		t.Fatal(err)
	}
	if err := tmux.SendInput(ctx, "tarefa", "echo 'continua aqui'"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool {
		list, _ := tmux.List(ctx)
		for _, s := range list {
			joined := strings.Join(s.Preview, "\n")
			if s.Name == "tarefa" && strings.Contains(joined, "continua aqui") {
				return true
			}
		}
		return false
	})
	if err := tmux.SendInput(ctx, "nao-existe", "x"); !errors.Is(err, ErrSessionNotFound) {
		t.Fatalf("sessão inexistente: %v", err)
	}
	if err := tmux.Kill(ctx, "s1"); err != nil {
		t.Fatal(err)
	}
	if err := tmux.Kill(ctx, "s1"); !errors.Is(err, ErrSessionNotFound) {
		t.Fatalf("encerrar de novo deveria dar ErrSessionNotFound: %v", err)
	}
	if got := tmux.AttachCommand("fix-auth"); strings.Join(got, " ") != "tmux -L "+tmux.Socket+" attach-session -t =fix-auth" {
		t.Fatalf("AttachCommand = %v", got)
	}
}

func TestTmuxPropagaErrosInesperados(t *testing.T) {
	boom := errors.New("tmux quebrado")
	tmux := &TmuxSessions{Socket: "x", Run: func(context.Context, ...string) ([]byte, error) { return nil, boom }}
	ctx := context.Background()
	if _, err := tmux.List(ctx); !errors.Is(err, boom) {
		t.Fatalf("List: %v", err)
	}
	if _, err := tmux.Create(ctx, "a", ""); !errors.Is(err, boom) {
		t.Fatalf("Create: %v", err)
	}
	if err := tmux.Kill(ctx, "a"); !errors.Is(err, boom) {
		t.Fatalf("Kill: %v", err)
	}
}

func TestTmuxFalhaNoComandoInicial(t *testing.T) {
	calls := 0
	tmux := &TmuxSessions{Socket: "x", InitCommand: "claude", Run: func(_ context.Context, args ...string) ([]byte, error) {
		calls++
		switch args[2] {
		case "list-sessions":
			return nil, errors.New("no server running on /tmp/x")
		case "send-keys":
			return nil, errors.New("falhou")
		}
		return nil, nil
	}}
	name, err := tmux.Create(context.Background(), "a", "")
	if name != "a" || err == nil {
		t.Fatalf("Create = %q, %v; esperava sessão criada com erro do comando inicial", name, err)
	}
}

func TestParseSessionList(t *testing.T) {
	out := []byte("fix-auth\t1700000000\t1700000100\t1\nInvalido\t1\t2\t0\nlinha quebrada\ns2\tx\ty\tz\n")
	got := parseSessionList(out)
	if len(got) != 2 {
		t.Fatalf("esperava 2 sessões, veio %+v", got)
	}
	if got[0].Name != "fix-auth" || got[0].Attached != 1 || got[0].LastActivity.Unix() != 1700000100 {
		t.Fatalf("sessão mal interpretada: %+v", got[0])
	}
	if !got[1].CreatedAt.IsZero() {
		t.Fatalf("data inválida deveria virar zero: %+v", got[1])
	}
}

func TestLastLines(t *testing.T) {
	screen := "linha 1\n\nlinha 2   \n\n\nlinha 3\n\n"
	if got := lastLines(screen, 2); strings.Join(got, "|") != "linha 2|linha 3" {
		t.Fatalf("lastLines = %q", got)
	}
	// Decoração do Claude Code e de outros TUIs não entra no preview.
	tui := "Editing src/auth/token.ts\n" +
		"────────────────────────────\n" +
		".......████.......................\n" +
		"❯\n" +
		"  ⎿  ok\n" +
		"Tests 42 passed\n"
	if got := lastLines(tui, 3); strings.Join(got, "|") != "Editing src/auth/token.ts|Tests 42 passed" {
		t.Fatalf("decoração não foi filtrada: %q", got)
	}
	long := strings.Repeat("é", protocol.MaxPreviewLineSize) // 2 bytes cada
	got := lastLines(long, 1)[0]
	if len(got) > protocol.MaxPreviewLineSize || !strings.HasPrefix(long, got) {
		t.Fatalf("truncamento quebrou o UTF-8: %d bytes", len(got))
	}
}

func TestPreviewLinesPadrao(t *testing.T) {
	for _, n := range []int{0, -1, protocol.MaxPreviewLines + 1} {
		if got := (&TmuxSessions{PreviewLines: n}).previewLines(); got != 3 {
			t.Errorf("previewLines(%d) = %d", n, got)
		}
	}
}

func TestNextSessionName(t *testing.T) {
	existing := []protocol.SessionInfo{{Name: "s1"}, {Name: "s3"}}
	if got := nextSessionName(existing); got != "s2" {
		t.Fatalf("nextSessionName = %q", got)
	}
}
