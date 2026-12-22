package agentd

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"remote-agents/internal/protocol"
)

// mountAgents monta uma instalação por agente, todas com o mesmo executável, que
// diz de quem é, onde está o login e de quem é o auxiliar que ele chama pelo nome.
func mountAgents(t *testing.T, binary string, ids ...string) {
	t.Helper()
	root := t.TempDir()
	for _, id := range ids {
		bin := filepath.Join(root, id, "bin")
		if err := os.MkdirAll(bin, 0o755); err != nil {
			t.Fatal(err)
		}
		script := "#!/bin/sh\necho instalacao=" + id + " login=$ACME_HOME opcoes=$* auxiliar=$(auxiliar)\ncat\n"
		for name, content := range map[string]string{binary: script, "auxiliar": "#!/bin/sh\necho " + id + "\n"} {
			if err := os.WriteFile(filepath.Join(bin, name), []byte(content), 0o755); err != nil { //nolint:gosec // executável do teste
				t.Fatal(err)
			}
		}
	}
	old := agentsDir
	agentsDir = root
	t.Cleanup(func() { agentsDir = old })
	for name := range toolchainEnv("x", "y") {
		t.Setenv(name, "")
	}
	t.Setenv("PATH", os.Getenv("PATH"))
	if err := UseToolchain(t.TempDir()); err != nil {
		t.Fatal(err)
	}
}

func screenOf(ctx context.Context, tmux *TmuxSessions, name string) string {
	list, _ := tmux.List(ctx)
	for _, s := range list {
		if s.Name == name {
			return strings.Join(s.Preview, "\n")
		}
	}
	return ""
}

func TestDoisAgentesComOMesmoExecutavelRodamCadaUmOSeu(t *testing.T) {
	tmux := realTmux(t)
	tmux.LookPath = exec.LookPath
	mountAgents(t, "acme", "acme", "acme-homolog")
	t.Setenv("ACME_HOME", "/login/acme") // a da sandbox, de quem não diz o agente
	ctx := context.Background()
	for _, id := range []string{"acme", "acme-homolog"} {
		agent := &protocol.SessionAgent{ID: id, Installed: true, StateEnv: "ACME_HOME", StateDir: "/login/" + id}
		if _, err := tmux.Create(ctx, id, "acme --modo 'a b'", agent); err != nil {
			t.Fatal(err)
		}
		want := "instalacao=" + id + " login=/login/" + id + " opcoes=--modo a b auxiliar=" + id
		waitFor(t, func() bool { return strings.Contains(screenOf(ctx, tmux, id), want) })
	}
}

// O mesmo, com o tmux simulado: o que muda na linha e nas variáveis da sessão.
func TestSessaoLevaAInstalacaoEOLoginDoAgente(t *testing.T) {
	fake, tmux := newFakeTmux()
	tmux.LookPath = exec.LookPath
	mountAgents(t, "acme", "acme", "acme-homolog")
	agent := &protocol.SessionAgent{ID: "acme-homolog", Installed: true, StateEnv: "ACME_HOME", StateDir: "/login/acme-homolog"}
	if _, err := tmux.Create(context.Background(), "a", "acme --x", agent); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(agentsDir, "acme-homolog", "bin")
	for _, want := range []string{bin + "/acme --x; code", "-e ACME_HOME=/login/acme-homolog", ":" + bin + ":" + filepath.Join(agentsDir, "acme", "bin")} {
		if !strings.Contains(fake.last(), want) {
			t.Errorf("faltou %q em %s", want, fake.last())
		}
	}
}

// Sem a instalação dele na sandbox, a sessão não abre: rodar a do outro agente
// seria usar a versão errada sem avisar.
func TestInstalacaoQueFaltaNaoViraADoOutro(t *testing.T) {
	_, tmux := newFakeTmux()
	tmux.LookPath = exec.LookPath
	mountAgents(t, "acme", "acme")
	ctx := context.Background()
	if _, err := tmux.Create(ctx, "a", "acme", &protocol.SessionAgent{ID: "acme-homolog", Installed: true}); !errors.Is(err, ErrAgentMissing) {
		t.Fatalf("a instalação não está na sandbox: %v", err)
	}
	if _, err := tmux.Create(ctx, "a", "acme", &protocol.SessionAgent{ID: "acme-leve"}); err != nil {
		t.Fatalf("sem instalação própria, vale o PATH: %v", err)
	}
}

func TestPathDaSessaoPoeOAgenteNaFrenteDosOutros(t *testing.T) {
	old := agentsDir
	agentsDir = "/opt/agents"
	t.Cleanup(func() { agentsDir = old })
	path := "/usr/bin:/opt/agents/acme/bin:/opt/agents/beta/bin:/opt/agents/claude/bin:/bin"
	for name, c := range map[string]struct {
		agent protocol.SessionAgent
		want  string
	}{
		"o dele, depois o da base": {protocol.SessionAgent{ID: "beta", Base: "claude"}, "/usr/bin:/bin:/opt/agents/beta/bin:/opt/agents/claude/bin:/opt/agents/acme/bin"},
		"sem pasta, só a base":     {protocol.SessionAgent{ID: "zeta", Base: "claude"}, "/usr/bin:/bin:/opt/agents/claude/bin:/opt/agents/acme/bin:/opt/agents/beta/bin"},
		"sem base":                 {protocol.SessionAgent{ID: "zeta"}, "/usr/bin:/bin:/opt/agents/acme/bin:/opt/agents/beta/bin:/opt/agents/claude/bin"},
	} {
		if got := agentPath(path, &c.agent); got != c.want {
			t.Errorf("%s: %s", name, got)
		}
	}
}

func TestAgentesDaSandboxSaoConferidos(t *testing.T) {
	if got := ParseAgents(`[{"id":"acme","installed":true},{"id":"../x"},{"id":"b","stateEnv":"A B","stateDir":"/x"}]`); len(got) != 1 || got[0].ID != "acme" {
		t.Fatalf("só os válidos: %+v", got)
	}
	if ParseAgents("") != nil || ParseAgents("{") != nil {
		t.Fatal("ilegível vale como nenhum")
	}
}
