package agentd

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestInstalarFerramentasDaPlataforma(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "ra")
	extra := filepath.Join(t.TempDir(), "extra.pem")
	if err := os.WriteFile(extra, []byte("ca-da-pessoa"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("NODE_EXTRA_CA_CERTS", extra)
	t.Setenv("AGENTD_TOKEN", "segredo")

	path, err := PlatformTools{Dir: dir, RelayURL: "wss://relay:8080", RelayCA: "ca-do-relay"}.Install()
	if err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	if !strings.Contains(string(data), `"https://relay:8080/v1/agent/mcp"`) || !strings.Contains(string(data), "${AGENTD_TOKEN}") || !strings.Contains(string(data), "${AGENTD_SESSION:-}") || strings.Contains(string(data), "segredo") {
		t.Fatalf("configuração: %s", data)
	}
	bundle, _ := os.ReadFile(os.Getenv("NODE_EXTRA_CA_CERTS"))
	if string(bundle) != "ca-do-relay\nca-da-pessoa" {
		t.Fatalf("CAs: %q", bundle)
	}

	if path, err = (PlatformTools{Dir: dir, RelayURL: "ws://relay:8080"}).Install(); err != nil {
		t.Fatal(err)
	}
	if data, _ = os.ReadFile(path); !strings.Contains(string(data), `"http://relay:8080/v1/agent/mcp"`) {
		t.Fatalf("sem TLS: %s", data)
	}

	file := filepath.Join(dir, "mcp.json")
	for name, p := range map[string]PlatformTools{
		"sem endereço":      {Dir: dir},
		"pasta é arquivo":   {Dir: file, RelayURL: "ws://relay"},
		"endereço inválido": {Dir: dir, RelayURL: "://"},
	} {
		if _, err := p.Install(); err == nil {
			t.Errorf("%s: deveria falhar", name)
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
	if _, err := tmux.Create(context.Background(), "a", "claude"); err != nil || created[len(created)-1] != keepFailure("claude "+cfg) {
		t.Fatalf("sessão: %v %v", created, err)
	}
}
