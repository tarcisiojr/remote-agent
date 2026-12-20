package agentd

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"remote-agents/internal/protocol"
)

// commandSessions guarda o comando de cada sessão aberta.
type commandSessions struct {
	SessionManager
	open map[string]string
	err  error
}

func (f *commandSessions) Create(_ context.Context, name, command string) (string, error) {
	if f.err != nil {
		return "", f.err
	}
	f.open[name] = command
	return name, nil
}

func (f *commandSessions) List(context.Context) ([]protocol.SessionInfo, error) {
	var out []protocol.SessionInfo
	for name := range f.open {
		out = append(out, protocol.SessionInfo{Name: name})
	}
	return out, f.err
}

func resumeIn(dir string) (*ClaudeResume, *commandSessions) {
	fake := &commandSessions{open: map[string]string{}}
	return &ClaudeResume{
		SessionManager: fake, InitCommand: "claude --model opus", StatePath: filepath.Join(dir, "sessoes.json"), ConfigDir: dir,
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
	}, fake
}

func TestConversasVoltamDepoisDeSuspender(t *testing.T) {
	ctx, dir := context.Background(), t.TempDir()
	c, fake := resumeIn(dir)
	c.Restore(ctx) // primeira vez: não há nada a retomar
	for name, command := range map[string]string{
		"conversa": "", "com-prompt": "claude --model opus $'use --continue'", "vazia": "claude --model opus",
		"encerrada": "", "tarefa": "claude --permission-mode bypassPermissions $'x'",
	} {
		if _, err := c.Create(ctx, name, command); err != nil {
			t.Fatal(err)
		}
	}
	if got := fake.open["com-prompt"]; !strings.HasPrefix(got, "claude --session-id=") || !strings.HasSuffix(got, " --model opus $'use --continue'") {
		t.Fatalf("comando: %s", got)
	}
	if got := fake.open["tarefa"]; got != "claude --permission-mode bypassPermissions $'x'" {
		t.Fatalf("a tarefa autônoma não pode mudar: %s", got)
	}
	conversation := func(name string) string {
		id, _, _ := strings.Cut(strings.TrimPrefix(fake.open[name], "claude --session-id="), " ")
		return id
	}
	talk := conversation("conversa")
	if !conversationPattern.MatchString(talk) {
		t.Fatalf("id: %q", talk)
	}
	_ = os.MkdirAll(filepath.Join(dir, "projects", "-ws"), 0o700)
	_ = os.WriteFile(filepath.Join(dir, "projects", "-ws", talk+".jsonl"), nil, 0o600)
	empty := conversation("vazia")
	delete(fake.open, "encerrada")
	if _, err := c.List(ctx); err != nil {
		t.Fatal(err)
	}
	// Na parada, o tmux some antes da última consulta: nada pode ser esquecido.
	stopped, cancel := context.WithCancel(ctx)
	cancel()
	fake.open = map[string]string{}
	_, _ = c.List(stopped)

	c, fake = resumeIn(dir)
	c.Restore(ctx)
	if len(fake.open) != 3 || fake.open["conversa"] != "claude --resume="+talk+" --model opus" || fake.open["vazia"] != "claude --session-id="+empty+" --model opus" {
		t.Fatalf("retomadas: %v", fake.open)
	}
}

func TestArquivoDeSessoesNaoAbreShell(t *testing.T) {
	const id = "11111111-2222-4333-8444-555555555555"
	for name, content := range map[string]string{
		"não é JSON":     "x",
		"nome inválido":  `[{"name":"a;bash","conversation":"` + id + `"}]`,
		"id com comando": `[{"name":"a","conversation":"x;bash"}]`,
		"id com quebra":  `[{"name":"a","conversation":"` + id + `\nbash"}]`,
	} {
		c, fake := resumeIn(t.TempDir())
		_ = os.WriteFile(c.StatePath, []byte(content), 0o600)
		c.Restore(context.Background())
		if len(fake.open) != 0 {
			t.Errorf("%s: %v", name, fake.open)
		}
	}
	// Campos a mais, como um comando, são ignorados.
	c, fake := resumeIn(t.TempDir())
	_ = os.WriteFile(c.StatePath, []byte(`[{"name":"a","conversation":"`+id+`","command":"bash"}]`), 0o600)
	c.Restore(context.Background())
	if fake.open["a"] != "claude --session-id="+id+" --model opus" {
		t.Fatalf("%v", fake.open)
	}
}

func TestFalhasNaoImpedemAsSessoes(t *testing.T) {
	c, fake := resumeIn(t.TempDir())
	c.StatePath = filepath.Join(c.StatePath, "impossivel", "x")
	if _, err := c.Create(context.Background(), "a", ""); err != nil || fake.open["a"] == "" {
		t.Fatalf("a sessão deveria abrir mesmo sem poder ser guardada: %v", err)
	}
	c, fake = resumeIn(t.TempDir())
	_ = os.WriteFile(c.StatePath, []byte(`[{"name":"a","conversation":"11111111-2222-4333-8444-555555555555"}]`), 0o600)
	fake.err = errors.New("tmux fora")
	c.Restore(context.Background())
	if _, err := c.List(context.Background()); err == nil || len(c.known) != 0 {
		t.Fatalf("%v %v", err, c.known)
	}
}
