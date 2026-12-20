package agentd

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"remote-agents/internal/protocol"
)

// commandSessions guarda o comando de cada sessão aberta.
type commandSessions struct {
	SessionManager
	open map[string]string
	hook string // opção --settings da última sessão aberta
	err  error
}

var settingsPattern = regexp.MustCompile(`'--settings=[^ ]*' `)

func (f *commandSessions) Create(_ context.Context, name, command string) (string, error) {
	if f.err != nil {
		return "", f.err
	}
	// O hook tem teste próprio; aqui ele só atrapalharia a leitura.
	if hook := settingsPattern.FindString(command); hook != "" {
		f.hook = hook
		command = strings.Replace(command, hook, "", 1)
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
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	hooks := &ClaudeHooks{SessionManager: fake, InitCommand: "claude --model opus", Dir: filepath.Join(dir, "avisos"), Agentd: "/bin/agent d", Log: log}
	hooks.Reset()
	return &ClaudeResume{
		SessionManager: hooks, Current: hooks.Conversation, InitCommand: "claude --model opus", StatePath: filepath.Join(dir, "sessoes.json"), ConfigDir: dir,
		Log: log,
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

// notify roda o hook da última sessão aberta, como o Claude Code faria.
func notify(t *testing.T, f *commandSessions, event, input string) {
	t.Helper()
	path, err := exec.Command("bash", "-c", "printf %s "+f.hook).Output() // o shell desfaz as aspas, como no tmux
	if err != nil {
		t.Fatal(err)
	}
	var settings struct {
		Hooks map[string][]struct {
			Hooks []struct{ Type, Command string }
		}
	}
	data, err := os.ReadFile(strings.TrimPrefix(string(path), "--settings="))
	if err == nil {
		err = json.Unmarshal(data, &settings)
	}
	if err != nil || len(settings.Hooks[event]) != 1 {
		t.Fatalf("%s: %v %s", event, err, data)
	}
	args, _ := exec.Command("bash", "-c", `printf '%s\n' `+settings.Hooks[event][0].Hooks[0].Command).Output()
	parts := strings.Split(strings.TrimSpace(string(args)), "\n")
	if len(parts) != 3 || parts[0] != "/bin/agent d" || parts[1] != "hook" {
		t.Fatalf("comando do hook: %q", parts)
	}
	_ = RunHook(parts[2], strings.NewReader(strings.Replace(input, "{", `{"hook_event_name":"`+event+`",`, 1)))
}

func TestVoltaAConversaAtualENaoAQueAbriuASessao(t *testing.T) {
	const other = "99999999-2222-4333-8444-555555555555"
	ctx, dir := context.Background(), filepath.Join(t.TempDir(), "d'agua")
	_ = os.MkdirAll(dir, 0o700)
	c, fake := resumeIn(dir)
	if _, err := c.Create(ctx, "a", ""); err != nil {
		t.Fatal(err)
	}
	first := c.known[0].Conversation
	for _, ignored := range []string{"x", `{"session_id":"x;bash"}`, `{"session_id":"` + other + `","agent_id":"sub"}`} {
		notify(t, fake, "SessionStart", ignored)
		_, _ = c.List(ctx)
		if got := c.known[0].Conversation; got != first {
			t.Fatalf("%s: %s", ignored, got)
		}
	}
	notify(t, fake, "SessionStart", `{"session_id":"`+other+`","source":"clear"}`)
	_, _ = c.List(ctx)

	c, fake = resumeIn(dir)
	c.Restore(ctx)
	if got := fake.open["a"]; got != "claude --session-id="+other+" --model opus" {
		t.Fatalf("retomada: %s", got)
	}
	// Depois de retomada, a sessão continua sendo acompanhada.
	notify(t, fake, "SessionStart", `{"session_id":"`+first+`","source":"resume"}`)
	_, _ = c.List(ctx)
	if got := c.known[0].Conversation; got != first {
		t.Fatalf("segunda mudança: %s", got)
	}
	delete(fake.open, "a")
	_, _ = c.List(ctx)
	if left, _ := os.ReadDir(filepath.Join(dir, "avisos")); len(left) != 0 {
		t.Fatalf("avisos de sessões encerradas: %v", left)
	}
}
