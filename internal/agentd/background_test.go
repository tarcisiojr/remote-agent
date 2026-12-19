package agentd

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"remote-agents/internal/protocol"
)

// fixedSessions é um SessionManager com lista fixa.
type fixedSessions struct {
	SessionManager
	list   []protocol.SessionInfo
	err    error
	killed []string
}

func (f *fixedSessions) List(context.Context) ([]protocol.SessionInfo, error) {
	return slices.Clone(f.list), f.err
}

func (f *fixedSessions) Kill(_ context.Context, name string) error {
	f.killed = append(f.killed, name)
	return ErrSessionNotFound
}

const agentsJSON = `[
 {"kind":"interactive","name":"principal","status":"idle"},
 {"id":"e7be4f3b","kind":"background","name":"Conta\u001b[2J de 1 a 5","status":"busy","startedAt":1797713983758},
 {"id":"aaaaaaaa","kind":"background","name":"Aberta","status":"idle","startedAt":1797713983758},
 {"id":"; rm -rf","kind":"background","name":"inválida"}]`

func TestSessoesEmSegundoPlanoAparecemNaLista(t *testing.T) {
	ctx := context.Background()
	tmux := &fixedSessions{list: []protocol.SessionInfo{{Name: "principal"}, {Name: "bg-aaaaaaaa"}}}
	var calls []string
	out, cliErr, active := agentsJSON, error(nil), true
	bg := &ClaudeBackground{
		SessionManager: tmux, Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Active: func() bool { return active },
		Claude: func(_ context.Context, args ...string) ([]byte, error) {
			calls = append(calls, strings.Join(args, " "))
			return []byte(out), cliErr
		},
	}
	list, err := bg.List(ctx)
	if err != nil || len(list) != 3 {
		t.Fatalf("lista: %+v %v", list, err)
	}
	if list[1].Title != "Aberta" || list[1].Background {
		t.Fatalf("a já aberta é uma sessão comum, com título: %+v", list[1])
	}
	got := list[2]
	if got.Name != "bg-e7be4f3b" || got.Title != "Conta[2J de 1 a 5" || !got.Background || time.Since(got.LastActivity) > time.Minute {
		t.Fatalf("segundo plano: %+v", got)
	}
	if _, _ = bg.List(ctx); len(calls) != 1 {
		t.Fatalf("deveria reaproveitar a consulta: %v", calls)
	}

	// Falha do CLI mantém a última lista; parada, a atividade não avança.
	bg.at, cliErr = time.Time{}, errors.New("falhou")
	if list, _ = bg.List(ctx); len(list) != 3 {
		t.Fatalf("falha perdeu a lista: %+v", list)
	}
	bg.at, cliErr, out = time.Time{}, nil, strings.Replace(agentsJSON, `"busy"`, `"idle"`, 1)
	if list, _ = bg.List(ctx); !list[2].LastActivity.Equal(got.LastActivity) {
		t.Fatalf("atividade: %v, antes %v", list[2].LastActivity, got.LastActivity)
	}

	if err := bg.Kill(ctx, "bg-e7be4f3b"); err != nil || calls[len(calls)-1] != "stop e7be4f3b" {
		t.Fatalf("encerrar: %v %v", calls, err)
	}
	if err := bg.Kill(ctx, "principal"); !errors.Is(err, ErrSessionNotFound) || !slices.Equal(tmux.killed, []string{"bg-e7be4f3b", "principal"}) {
		t.Fatalf("encerrar comum: %v %v", tmux.killed, err)
	}
	cliErr = errors.New("falhou")
	if err := bg.Kill(ctx, "bg-e7be4f3b"); err == nil {
		t.Fatal("falha ao encerrar precisa aparecer")
	}

	active = false
	if list, _ = bg.List(ctx); len(list) != 2 {
		t.Fatalf("sem supervisor não há segundo plano: %+v", list)
	}
	tmux.err = errors.New("tmux")
	if _, err := bg.List(ctx); err == nil {
		t.Fatal("erro do tmux precisa aparecer")
	}
}

func TestDetectaOSupervisorDoClaude(t *testing.T) {
	proc := t.TempDir()
	write := func(pid, cmdline string) {
		dir := filepath.Join(proc, pid)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "cmdline"), []byte(cmdline), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("10", "claude\x00--mcp-config=x\x00")
	if claudeDaemonRunning(proc) {
		t.Fatal("sessão comum não é o supervisor")
	}
	write("11", "/home/dev/.local/bin/claude\x00daemon\x00run\x00--origin\x00")
	if !claudeDaemonRunning(proc) {
		t.Fatal("supervisor não encontrado")
	}
	if got := cleanTitle(strings.Repeat("á", protocol.MaxTitleLength+9)); len([]rune(got)) != protocol.MaxTitleLength {
		t.Fatalf("título com %d caracteres", len([]rune(got)))
	}
}
