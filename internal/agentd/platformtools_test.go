package agentd

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"remote-agents/internal/protocol"
)

// localTools é o acesso local, sem ele rodando.
func localTools() (string, map[string]string) {
	return "http://127.0.0.1:4100/mcp", map[string]string{LocalHeader: "chave"}
}

func TestInstalarFerramentasDaPlataforma(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "ra")
	extra := filepath.Join(t.TempDir(), "extra.pem")
	if err := os.WriteFile(extra, []byte("ca-da-pessoa"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("NODE_EXTRA_CA_CERTS", extra)

	path, err := PlatformTools{Dir: dir, RelayCA: "ca-do-relay", MCP: localTools}.Install()
	if err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	if !strings.Contains(string(data), `"http://127.0.0.1:4100/mcp"`) || !strings.Contains(string(data), `"X-Remote-Agents-Local": "chave"`) || !strings.Contains(string(data), "${AGENTD_SESSION:-}") || strings.Contains(string(data), "Authorization") {
		t.Fatalf("configuração: %s", data)
	}
	bundle, _ := os.ReadFile(os.Getenv("NODE_EXTRA_CA_CERTS"))
	if string(bundle) != "ca-do-relay\nca-da-pessoa" {
		t.Fatalf("CAs: %q", bundle)
	}

	if _, err := (PlatformTools{Dir: path, MCP: localTools}).Install(); err == nil {
		t.Error("pasta que é arquivo deveria falhar")
	}
}

// Os servidores do cadastro entram na configuração dos dois agentes pelo acesso local, sem
// endereço nem credencial deles, e saem dela quando deixam de valer.
func TestServidoresDoCadastroNaConfiguracao(t *testing.T) {
	dir := t.TempDir()
	tools := PlatformTools{Dir: dir, MCP: localTools, Servers: []protocol.MCPServer{{ID: "mcp-1", Name: "docs"}}}
	install := func() (claude, openCode string) {
		t.Helper()
		a, err := tools.InstallMCP()
		if err != nil {
			t.Fatal(err)
		}
		b, err := tools.InstallOpenCode(filepath.Join(dir, "opencode"), "")
		if err != nil {
			t.Fatal(err)
		}
		return read(t, a), read(t, b)
	}
	claude, openCode := install()
	for agent, text := range map[string]string{"claude": claude, "opencode": openCode} {
		if !strings.Contains(text, `"docs"`) || !strings.Contains(text, `"http://127.0.0.1:4100/mcp/mcp-1"`) || !strings.Contains(text, `"`+platformServer+`"`) {
			t.Errorf("%s: %s", agent, text)
		}
	}
	tools.Servers = nil
	for _, text := range func() []string { a, b := install(); return []string{a, b} }() {
		if strings.Contains(text, "docs") || !strings.Contains(text, platformServer) {
			t.Errorf("depois de tirar: %s", text)
		}
	}
}

func TestFerramentasSoEntramNoClaude(t *testing.T) {
	const cfg = "'--mcp-config=/x/mcp.json'"
	for in, want := range map[string]string{
		"claude":                     "claude " + cfg,
		"claude --model opus 'faça'": "claude " + cfg + " --model opus 'faça'",
		"claude-outro":               "claude-outro",
		"claude attach e7be4f3b":     "claude attach e7be4f3b",
		"codex":                      "codex",
	} {
		if got := withTools(in, "/x/mcp.json"); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
	if got := withTools("claude", ""); got != "claude" {
		t.Errorf("sem configuração: %q", got)
	}

	var created []string
	tmux := &TmuxSessions{Socket: "x", MCPConfig: "/x/mcp.json", Run: func(_ context.Context, args ...string) ([]byte, error) {
		if slices.Contains(args, "new-session") {
			created = args
		}
		return nil, nil
	}}
	if _, err := tmux.Create(context.Background(), "a", "claude", nil); err != nil || created[len(created)-1] != keepFailure("claude "+cfg) {
		t.Fatalf("sessão: %v %v", created, err)
	}
}
