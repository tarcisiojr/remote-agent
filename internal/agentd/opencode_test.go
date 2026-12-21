package agentd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"remote-agents/internal/protocol"
	"strings"
	"testing"
)

func TestConfiguracaoDoOpenCode(t *testing.T) {
	t.Setenv("AGENTD_TOKEN", "segredo")
	dir := filepath.Join(t.TempDir(), "opencode")
	tools := PlatformTools{Dir: t.TempDir(), RelayURL: "wss://relay:8080"}

	path, err := tools.InstallOpenCode(dir, "/etc/claude-code/CLAUDE.md")
	if err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	if strings.Contains(string(data), "segredo") {
		t.Fatal("o token não vai para o disco")
	}
	var cfg struct {
		Update       string   `json:"update"`
		Share        string   `json:"share"`
		Instructions []string `json:"instructions"`
		MCP          struct {
			Servers map[string]struct {
				Type    string            `json:"type"`
				URL     string            `json:"url"`
				Headers map[string]string `json:"headers"`
			} `json:"servers"`
		} `json:"mcp"`
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		t.Fatal(err)
	}
	server := cfg.MCP.Servers[platformServer]
	if cfg.Update != "disable" || cfg.Share != "disabled" || cfg.Instructions[0] != "/etc/claude-code/CLAUDE.md" ||
		server.Type != "remote" || server.URL != "https://relay:8080/v1/agent/mcp" ||
		server.Headers["Authorization"] != "Bearer {env:AGENTD_TOKEN}" || server.Headers[protocol.SessionHeader] != "{env:AGENTD_SESSION}" {
		t.Fatalf("configuração: %s", data)
	}
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
		t.Fatalf("permissão: %v", info.Mode())
	}

	if path, err = tools.InstallOpenCode(dir, ""); err != nil {
		t.Fatal(err)
	}
	if data, _ = os.ReadFile(path); strings.Contains(string(data), "instructions") {
		t.Fatalf("sem instruções, sem a chave: %s", data)
	}

	file := filepath.Join(t.TempDir(), "arquivo")
	_ = os.WriteFile(file, nil, 0o600)
	for name, c := range map[string]struct {
		tools PlatformTools
		dir   string
	}{
		"endereço inválido": {PlatformTools{RelayURL: "://"}, dir},
		"pasta é arquivo":   {tools, filepath.Join(file, "x")},
	} {
		if _, err := c.tools.InstallOpenCode(c.dir, ""); err == nil {
			t.Errorf("%s: deveria falhar", name)
		}
	}
}

func TestReconheceOOpenCode(t *testing.T) {
	for command, want := range map[string]bool{
		"opencode": true, "opencode --model opencode/x": true, "  opencode": true,
		"opencode-outro": false, "claude": false, "": false,
	} {
		if IsOpenCode(command) != want {
			t.Errorf("%q: %v", command, !want)
		}
	}
}
