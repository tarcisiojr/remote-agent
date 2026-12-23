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
	// Como na imagem da sandbox: o bash do tmux.conf e um terminal em UTF-8.
	t.Setenv("SHELL", "/bin/bash")
	t.Setenv("LC_ALL", "C.UTF-8")
	socket := fmt.Sprintf("ra-test-%d", time.Now().UnixNano())
	t.Cleanup(func() { _ = exec.Command("tmux", "-L", socket, "kill-server").Run() })
	return &TmuxSessions{Socket: socket, Dir: t.TempDir(), PreviewLines: 3}
}

func TestTmuxCicloDeVidaDaSessao(t *testing.T) {
	tmux := realTmux(t)
	// O "agente" do teste: escreve e fica vivo lendo a entrada, como um REPL.
	tmux.InitCommand = "echo pronto-para-trabalhar; cat"
	tmux.MCPConfig = "/plataforma/mcp.json"
	ctx := context.Background()

	if list, err := tmux.List(ctx); err != nil || len(list) != 0 {
		t.Fatalf("sem servidor deveria listar vazio: %v %v", list, err)
	}
	name, err := tmux.Create(ctx, "", "", nil)
	if err != nil || name != "s1" {
		t.Fatalf("Create sem nome = %q, %v", name, err)
	}
	if _, err := tmux.Create(ctx, "fix-auth", "", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := tmux.Create(ctx, "fix-auth", "", nil); !errors.Is(err, ErrSessionExists) {
		t.Fatalf("nome repetido deveria falhar com ErrSessionExists: %v", err)
	}
	if _, err := tmux.Create(ctx, "Invalido", "", nil); !errors.Is(err, ErrInvalidSessionName) {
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
	if _, err := tmux.Create(ctx, "tarefa", "echo comando-proprio $AGENTD_SESSION $AGENTD_MCP_CONFIG; cat", nil); err != nil {
		t.Fatal(err)
	}
	if err := tmux.SendInput(ctx, "tarefa", "continua aqui"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool {
		list, _ := tmux.List(ctx)
		for _, s := range list {
			joined := strings.Join(s.Preview, "\n")
			// A sessão se identifica ao Platform MCP pela variável.
			if s.Name == "tarefa" && strings.Contains(joined, "comando-proprio tarefa /plataforma/mcp.json") && strings.Contains(joined, "continua aqui") {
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

func TestSessaoSemAgenteERecusadaEAgenteQueSaiEncerraASessao(t *testing.T) {
	tmux := realTmux(t)
	ctx := context.Background()
	if _, err := tmux.Create(ctx, "sem-agente", "", nil); !errors.Is(err, ErrNoAgentCommand) {
		t.Fatalf("sessão sem agente deveria ser recusada: %v", err)
	}
	// Um "agente" que termina depois de usado: a sessão some, sem cair num
	// shell (SECONDS adianta o relógio do bash; sair na hora seguraria a tela).
	if _, err := tmux.Create(ctx, "efemera", "SECONDS=60; true", nil); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool {
		list, _ := tmux.List(ctx)
		for _, s := range list {
			if s.Name == "efemera" {
				return false
			}
		}
		return true
	})
}

func TestSessoesFeitasPorForaNaoAparecem(t *testing.T) {
	tmux := realTmux(t)
	ctx := context.Background()
	raw := func(args ...string) {
		t.Helper()
		if _, err := tmux.run(ctx, args...); err != nil {
			t.Fatal(err)
		}
	}
	names := func() string {
		list, err := tmux.List(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, s := range list {
			out = append(out, s.Name)
		}
		return strings.Join(out, " ")
	}
	for _, name := range []string{"dividida", "janela", "normal", "trocada"} {
		if _, err := tmux.Create(ctx, name, "cat", nil); err != nil {
			t.Fatal(err)
		}
	}
	raw("new-session", "-d", "-s", "shell", "sh")
	if got := names(); got != "dividida janela normal trocada" {
		t.Fatalf("sessão feita por fora: %q", got)
	}
	if _, err := tmux.Create(ctx, "shell", "cat", nil); !errors.Is(err, ErrSessionExists) {
		t.Fatalf("nome ocupado por fora: %v", err)
	}
	if err := tmux.SendInput(ctx, "shell", "x"); !errors.Is(err, ErrSessionNotFound) {
		t.Fatalf("digitar numa sessão de fora: %v", err)
	}
	// Trocar o agente por um shell dentro de uma sessão nossa também a esconde.
	raw("respawn-pane", "-k", "-t", "=trocada:", "sh")
	raw("split-window", "-t", "=dividida:", "sh")
	raw("new-window", "-t", "=janela:", "sh")
	if got := names(); got != "normal" {
		t.Fatalf("sessões adulteradas: %q", got)
	}
}

func TestTmuxPropagaErrosInesperados(t *testing.T) {
	boom := errors.New("tmux quebrado")
	tmux := &TmuxSessions{Socket: "x", InitCommand: "claude", Run: func(context.Context, ...string) ([]byte, error) { return nil, boom }}
	ctx := context.Background()
	if _, err := tmux.List(ctx); !errors.Is(err, boom) {
		t.Fatalf("List: %v", err)
	}
	if _, err := tmux.Create(ctx, "a", "", nil); !errors.Is(err, boom) {
		t.Fatalf("Create: %v", err)
	}
	if err := tmux.SendInput(ctx, "a", "x"); !errors.Is(err, boom) {
		t.Fatalf("SendInput: %v", err)
	}
	if err := tmux.Kill(ctx, "a"); !errors.Is(err, boom) {
		t.Fatalf("Kill: %v", err)
	}
}

func TestParseSessionList(t *testing.T) {
	out := []byte("fix-auth\t1700000000\t1700000100\t1\tp\nInvalido\t1\t2\t0\tp\nlinha quebrada\ns2\tx\ty\tz\tp\npor-fora\t1\t2\t0\tq\n")
	got := parseSessionList(out, func(_, pane string) bool { return pane == "p" })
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

func TestSessaoDeAgenteQueNaoEstaNaSandbox(t *testing.T) {
	var calls int
	tmux := &TmuxSessions{
		Socket: "x", InitCommand: "claude",
		Run: func(context.Context, ...string) ([]byte, error) { calls++; return nil, nil },
		LookPath: func(file string) (string, error) {
			if file == "claude" {
				return "/usr/local/bin/claude", nil
			}
			return "", errors.New("não achou")
		},
	}
	ctx := context.Background()
	if _, err := tmux.Create(ctx, "a", "acme launch claude", nil); !errors.Is(err, ErrAgentMissing) || !strings.Contains(err.Error(), "acme") || calls != 0 {
		t.Fatalf("sem o executável, a sessão nem abre: %v (%d chamadas)", err, calls)
	}
	if _, err := tmux.Create(ctx, "a", "", nil); err != nil {
		t.Fatalf("o agente padrão está instalado: %v", err)
	}
}

func TestSessaoConfereAsVariaveisAntesDeAbrir(t *testing.T) {
	var line string
	missing, fail := false, error(nil)
	tmux := &TmuxSessions{
		Socket: "x", InitCommand: "claude", Env: &EnvFile{Path: "/tmp/env"},
		Variables: func(context.Context) (bool, error) { return missing, fail },
		Run:       func(_ context.Context, args ...string) ([]byte, error) { line = args[len(args)-1]; return nil, nil },
	}
	ctx := context.Background()
	if _, err := tmux.Create(ctx, "a", "", nil); err != nil || strings.Contains(line, "sem as variáveis") {
		t.Fatalf("%q %v", line, err)
	}
	missing = true
	if _, err := tmux.Create(ctx, "a", "", nil); err != nil || strings.Index(line, "sem as variáveis do time") > strings.Index(line, "/tmp/env") || !strings.Contains(line, "sem as variáveis do time") {
		t.Fatalf("o aviso vem antes de o agente abrir: %q %v", line, err)
	}
	line, fail = "", errors.New("disco cheio")
	if _, err := tmux.Create(ctx, "a", "", nil); err == nil || strings.Contains(line, "claude") {
		t.Fatalf("abriu sem saber: %q %v", line, err)
	}
}

func TestSessaoQueMorreMostraOMotivo(t *testing.T) {
	tmux := realTmux(t)
	ctx := context.Background()
	preview := func(name string) (string, bool) {
		list, _ := tmux.List(ctx)
		for _, s := range list {
			if s.Name == name {
				return strings.Join(s.Preview, "\n"), true
			}
		}
		return "", false
	}
	shows := func(name, text string) func() bool {
		return func() bool { got, _ := preview(name); return strings.Contains(got, text) }
	}
	gone := func(name string) func() bool {
		return func() bool { _, open := preview(name); return !open }
	}

	// Sai com erro depois de dizer por quê: a mensagem fica na tela.
	if _, err := tmux.Create(ctx, "erro", "echo sem-login; SECONDS=60; (exit 3)", nil); err != nil {
		t.Fatal(err)
	}
	waitFor(t, shows("erro", "O agente terminou (código 3)"))
	if got, _ := preview("erro"); !strings.Contains(got, "sem-login") {
		t.Fatalf("o que o agente disse continua visível: %q", got)
	}
	if err := tmux.SendInput(ctx, "erro", ""); err != nil {
		t.Fatal(err)
	}
	waitFor(t, gone("erro"))

	// Morre com o cursor no meio da tela: nada do que ele desenhou fica abaixo do aviso.
	if _, err := tmux.Create(ctx, "morto", `printf 'entrada\nrodapé\nfim\033[2A'; SECONDS=60; (exit 137)`, nil); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { got, _ := preview("morto"); return agentEnded(strings.Split(got, "\n")) })

	// Sai na hora, mesmo sem erro: também não chegou a abrir.
	if _, err := tmux.Create(ctx, "relampago", "true", nil); err != nil {
		t.Fatal(err)
	}
	waitFor(t, shows("relampago", "O agente terminou (código 0)"))

	// Fechado pela pessoa depois de usado: a sessão acaba, como sempre.
	if _, err := tmux.Create(ctx, "normal", "SECONDS=60; true", nil); err != nil {
		t.Fatal(err)
	}
	waitFor(t, gone("normal"))
}
