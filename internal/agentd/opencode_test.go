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
	dir := filepath.Join(t.TempDir(), "opencode")
	tools := PlatformTools{Dir: t.TempDir(), MCP: localTools}

	path, err := tools.InstallOpenCode(dir, "/etc/claude-code/CLAUDE.md")
	if err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	if strings.Contains(string(data), "Authorization") {
		t.Fatal("o token não vai para o disco")
	}
	var cfg struct {
		Update       string   `json:"update"`
		Share        string   `json:"share"`
		Instructions []string `json:"instructions"`
		Skills       []string `json:"skills"`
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
	if cfg.Update != "disable" || cfg.Share != "disabled" || cfg.Instructions[0] != "/etc/claude-code/CLAUDE.md" || cfg.Skills[0] != "/etc/remote-agents/skills" ||
		server.Type != "remote" || server.URL != "http://127.0.0.1:4100/mcp" ||
		server.Headers[LocalHeader] != "chave" || server.Headers[protocol.SessionHeader] != "{env:AGENTD_SESSION}" {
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
	if _, err := tools.InstallOpenCode(filepath.Join(file, "x"), ""); err == nil {
		t.Error("pasta que é arquivo deveria falhar")
	}
}
