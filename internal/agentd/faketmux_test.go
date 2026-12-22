package agentd

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeTmux responde como o tmux, para as regras das sessões valerem também
// onde ele não está instalado. O tmux de verdade é usado em sessions_test.go.
type fakeTmux struct {
	// mu protege o resto: num teste com o agente inteiro, ele lista as sessões ao
	// fundo.
	mu    sync.Mutex
	panes map[string]string // terminal de cada sessão
	calls [][]string
	// fail é a mensagem de erro por comando do tmux.
	fail  map[string]string
	below string // o que a tela mostra no fim
}

func newFakeTmux() (*fakeTmux, *TmuxSessions) {
	f := &fakeTmux{panes: map[string]string{}, fail: map[string]string{}}
	return f, &TmuxSessions{Socket: "x", InitCommand: "claude", Run: f.run}
}

func (f *fakeTmux) run(_ context.Context, args ...string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	args = args[2:] // -L socket
	f.calls = append(f.calls, args)
	if msg := f.fail[args[0]]; msg != "" {
		return nil, errors.New(msg)
	}
	switch args[0] {
	case "list-sessions":
		var out strings.Builder
		for name, pane := range f.panes {
			fmt.Fprintf(&out, "%s\t1700000000\t1700000100\t0\t%s\n", name, pane)
		}
		return []byte(out.String()), nil
	case "new-session":
		name := args[slices.Index(args, "-s")+1]
		f.panes[name] = fmt.Sprintf("$%d,%%1,100", len(f.panes))
		return []byte(f.panes[name] + "\n"), nil
	case "capture-pane":
		return []byte("Tests 42 passed\n" + f.below), nil
	case "kill-session":
		delete(f.panes, strings.TrimPrefix(args[2], "="))
	}
	return nil, nil
}

// log devolve as chamadas até agora, numa linha só.
func (f *fakeTmux) log() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return fmt.Sprint(f.calls)
}

func (f *fakeTmux) last() string { return strings.Join(f.calls[len(f.calls)-1], " ") }

func TestSessaoDoComecoAoFim(t *testing.T) {
	fake, tmux := newFakeTmux()
	tmux.Dir, tmux.MCPConfig = "/workspace", "/plataforma/mcp.json"
	ctx := context.Background()
	name, err := tmux.Create(ctx, "", "", nil)
	if err != nil || name != "s1" {
		t.Fatalf("Create = %q, %v", name, err)
	}
	for _, want := range []string{"-c /workspace", "AGENTD_SESSION=s1", "AGENTD_MCP_CONFIG=/plataforma/mcp.json", "claude"} {
		if !strings.Contains(fake.last(), want) {
			t.Errorf("faltou %q em %s", want, fake.last())
		}
	}
	list, err := tmux.List(ctx)
	if err != nil || len(list) != 1 || list[0].Name != "s1" || strings.Join(list[0].Preview, "") != "Tests 42 passed" {
		t.Fatalf("List = %+v, %v", list, err)
	}
	if err := tmux.SendInput(ctx, "s1", "Enter"); err != nil {
		t.Fatal(err)
	}
	// O texto vai literal, e só depois a tecla: "Enter" digitado não é a tecla.
	if n := len(fake.calls); strings.Join(fake.calls[n-2], " ") != "send-keys -t =s1: -l Enter" || fake.last() != "send-keys -t =s1: Enter" {
		t.Fatalf("digitação: %v", fake.calls[n-2:])
	}
	if err := tmux.Kill(ctx, "s1"); err != nil {
		t.Fatal(err)
	}
	if list, _ := tmux.List(ctx); len(list) != 0 {
		t.Fatalf("a sessão encerrada continua: %+v", list)
	}
}

func TestSessaoRecusada(t *testing.T) {
	fake, tmux := newFakeTmux()
	tmux.LookPath = func(file string) (string, error) {
		if file == "claude" {
			return "/usr/bin/claude", nil
		}
		return "", errors.New("não achei")
	}
	ctx := context.Background()
	if _, err := tmux.Create(ctx, "a", "", nil); err != nil {
		t.Fatal(err)
	}
	fake.panes["por-fora"] = "$9,%9,9" // feita direto no tmux: poderia ser um shell
	for name, c := range map[string]struct {
		session, command string
		want             error
	}{
		"nome repetido":     {"a", "", ErrSessionExists},
		"nome inválido":     {"Não vale", "", ErrInvalidSessionName},
		"agente não existe": {"b", "outro --opcao", ErrAgentMissing},
		"comando em branco": {"b", "  ", ErrNoAgentCommand},
	} {
		if _, err := tmux.Create(ctx, c.session, c.command, nil); !errors.Is(err, c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := tmux.SendInput(ctx, "por-fora", "x"); !errors.Is(err, ErrSessionNotFound) {
		t.Errorf("digitar em sessão de fora: %v", err)
	}
	fake.fail["new-session"] = "duplicate session: por-fora"
	if _, err := tmux.Create(ctx, "por-fora", "", nil); !errors.Is(err, ErrSessionExists) {
		t.Errorf("nome ocupado por fora: %v", err)
	}
}

func TestSessoesQuandoOTmuxFalha(t *testing.T) {
	fake, tmux := newFakeTmux()
	ctx := context.Background()
	if _, err := tmux.Create(ctx, "a", "", nil); err != nil {
		t.Fatal(err)
	}
	fake.fail["capture-pane"] = "can't find pane"
	if list, err := tmux.List(ctx); err != nil || len(list) != 1 || len(list[0].Preview) != 0 {
		t.Errorf("sem a tela, a sessão continua na lista: %+v %v", list, err)
	}
	fake.fail["send-keys"] = "sem espaço"
	if err := tmux.SendInput(ctx, "a", "x"); err == nil || !strings.Contains(err.Error(), "sem espaço") {
		t.Errorf("SendInput: %v", err)
	}
	fake.fail = map[string]string{}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if err := tmux.SendInput(canceled, "a", "x"); !errors.Is(err, context.Canceled) {
		t.Errorf("SendInput cancelado: %v", err)
	}
	for _, msg := range []string{"can't find session: a", "no server running on /tmp/x"} {
		fake.fail["kill-session"] = msg
		if err := tmux.Kill(ctx, "a"); !errors.Is(err, ErrSessionNotFound) {
			t.Errorf("Kill com %q: %v", msg, err)
		}
	}
	fake.fail["list-sessions"] = "error connecting to /tmp/x"
	if list, err := tmux.List(ctx); err != nil || len(list) != 0 {
		t.Errorf("sem servidor, não há sessões: %v %v", list, err)
	}
}

// Dois textos ao mesmo tempo, da automação e da plataforma, não se misturam.
func TestUmTextoPorVezEmCadaSessao(t *testing.T) {
	fake, tmux := newFakeTmux()
	ctx := context.Background()
	for _, name := range []string{"a", "b"} {
		if _, err := tmux.Create(ctx, name, "", nil); err != nil {
			t.Fatal(err)
		}
	}
	var wg sync.WaitGroup
	for _, text := range []string{"um", "dois", "três"} {
		wg.Go(func() {
			if err := tmux.SendInput(ctx, "a", text); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	var keys []string
	for _, call := range fake.calls {
		if call[0] == "send-keys" {
			keys = append(keys, call[len(call)-1])
		}
	}
	if len(keys) != 6 || keys[1] != "Enter" || keys[3] != "Enter" || keys[5] != "Enter" {
		t.Errorf("os textos se misturaram: %q", keys)
	}
	// Quem desiste de esperar não digita, e a outra sessão não espera.
	done, err := tmux.startTyping(ctx, "a")
	if err != nil {
		t.Fatal(err)
	}
	defer done()
	short, cancel := context.WithTimeout(ctx, 20*time.Millisecond)
	defer cancel()
	if err := tmux.SendInput(short, "a", "quatro"); !errors.Is(err, context.DeadlineExceeded) || strings.Contains(fake.log(), "quatro") {
		t.Errorf("sem a vez: %v", err)
	}
	if err := tmux.SendInput(ctx, "b", "x"); err != nil {
		t.Errorf("outra sessão: %v", err)
	}
}
