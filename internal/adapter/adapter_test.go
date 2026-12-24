package adapter

import (
	"encoding/json"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestCatalogoDosAdaptadores(t *testing.T) {
	if Default().ID() != "claude" || !slices.Equal(IDs(), []string{"claude", "opencode"}) {
		t.Fatalf("catálogo: %v", IDs())
	}
	all := All()
	all[0] = nil
	if All()[0] == nil {
		t.Fatal("All devolve uma cópia")
	}
	for _, a := range All() {
		got, ok := ByID(a.ID())
		if !ok || got != a || Of(a.Binary()+" --x") != a || a.Name() == "" || len(a.Hosts()) == 0 {
			t.Errorf("%s: ByID/Of/Name/Hosts", a.ID())
		}
	}
	if a, ok := ByID("codex"); ok || a != (generic{}) {
		t.Fatal("id desconhecido vira o genérico")
	}
	for _, command := range []string{"", "  ", "claude-outro", "codex --x"} {
		if Of(command) != (generic{}) {
			t.Errorf("%q deveria ser o genérico", command)
		}
	}
}

func TestClaudeCode(t *testing.T) {
	c, _ := ByID("claude")
	if !c.Conversations() || c.PromptFlag() != "" {
		t.Fatal("o Claude guarda a conversa e recebe a mensagem como argumento")
	}
	for got, want := range map[string]string{
		c.TaskOptions(ModeAutonomous, "c1", false):   "--session-id=c1 --permission-mode bypassPermissions",
		c.TaskOptions(ModeDefault, "c1", true):       "--resume=c1",
		c.TaskOptions("inventado", "c1", true):       "--resume=c1",
		c.Attach("e7be4f3b"):                         "claude attach e7be4f3b",
		c.WithTools("claude --model x", "/t/m.json"): "claude '--mcp-config=/t/m.json' --model x",
		c.WithTools("claude", ""):                    "claude",
		c.WithTools("claude attach e7", "/t/m.json"): "claude attach e7",
		c.LauncherOptions():                          `--mcp-config="$AGENTD_MCP_CONFIG"`,
	} {
		if got != want {
			t.Errorf("%q, esperado %q", got, want)
		}
	}
	if got, ok := c.ContinueLatest("claude --model x"); !ok || got != "claude --continue --model x" {
		t.Fatalf("continuar: %q", got)
	}
	env := c.Env("/home", "/login")
	if env["CLAUDE_CONFIG_DIR"] != "/home/claude" || env["CLAUDE_SECURESTORAGE_CONFIG_DIR"] != "/login/claude" {
		t.Fatalf("pastas: %v", env)
	}
	if c.LoginFile() != "claude/.credentials.json" || !strings.Contains(c.AccountHint(), "claude auth status") {
		t.Fatalf("o login: %q %q", c.LoginFile(), c.AccountHint())
	}
	if _, found := c.LoginAccount([]byte(`{}`)); found {
		t.Fatal("arquivo sem login")
	}
	if full, same := c.SameAccount("org", "org/ana"); full != "org/ana" || !same {
		t.Fatalf("a mesma conta: %q %v", full, same)
	}
	if !ValidPermissionMode(ModeAutonomous) || ValidPermissionMode("tudo") {
		t.Fatal("modos de permissão")
	}
}

// Os que não guardam a conversa só abrem o agente e recebem a mensagem.
func TestAgentesQueSoAbrem(t *testing.T) {
	open, _ := ByID("opencode")
	for _, a := range []Adapter{open, generic{}} {
		_, continues := a.ContinueLatest("x")
		if a.Conversations() || continues || a.TaskOptions(ModeAutonomous, "c1", false) != "" || a.Attach("e7") != "" ||
			a.WithTools("x --y", "/t/m.json") != "x --y" || a.LauncherOptions() != "" || a.Env("/h", "/l") != nil {
			t.Errorf("%T não deveria ter opções", a)
		}
		if _, found := a.LoginAccount([]byte("x")); found || a.LoginFile() != "" || a.AccountHint() != "" {
			t.Errorf("%T não divide o login entre as sandboxes", a)
		}
		if _, same := a.SameAccount("org", "org/ana"); same {
			t.Errorf("%T: sem saber a forma do id, só o igual é o mesmo", a)
		}
	}
	if open.PromptFlag() != "--prompt" || (generic{}).ID() != "" || (generic{}).Name() != "" || (generic{}).Binary() != "" ||
		(generic{}).Hosts() != nil || (generic{}).PromptFlag() != "" {
		t.Fatal("OpenCode recebe a mensagem por --prompt; o genérico não tem nada")
	}
}

func TestPastasDeSkills(t *testing.T) {
	if (generic{}).SkillsDir() != "" || !slices.Equal(SkillsDirs(), []string{SharedSkillsDir, "/etc/claude-code/.claude/skills"}) {
		t.Fatalf("%v", SkillsDirs())
	}
	for _, a := range All() {
		if !slices.Contains(SkillsDirs(), a.SkillsDir()) {
			t.Errorf("%s: %q", a.ID(), a.SkillsDir())
		}
	}
}

// Cada agente lê os servidores MCP no formato dele; o genérico diz que não os recebe.
func TestServidoresMCP(t *testing.T) {
	s := []MCPServer{{Name: "docs", URL: "http://127.0.0.1:1/mcp/a", Headers: map[string]string{"K": "v"}, SessionHeader: "S", SessionEnv: "ENV"}}
	for name, c := range map[string]struct {
		of   Adapter
		want string
	}{
		"claude":   {claude{}, `{"mcpServers":{"docs":{"headers":{"K":"v","S":"${ENV:-}"},"type":"http","url":"http://127.0.0.1:1/mcp/a"}}}`},
		"opencode": {openCode{}, `{"mcp":{"servers":{"docs":{"headers":{"K":"v","S":"{env:ENV}"},"oauth":false,"type":"remote","url":"http://127.0.0.1:1/mcp/a"}}}}`},
		"genérico": {generic{}, "null"},
	} {
		if got, _ := json.Marshal(c.of.MCPConfig(s)); string(got) != c.want {
			t.Errorf("%s: %s", name, got)
		}
	}
	if len(s[0].Headers) != 1 {
		t.Error("os cabeçalhos de quem chamou mudaram")
	}
}

// O control plane pergunta ao adaptador: as regras do Claude Code não voltam
// a se espalhar por ele.
func TestControlPlaneNaoConheceOClaudeCode(t *testing.T) {
	root := filepath.Join("..", "controlplane")
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") {
			return err
		}
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		for _, imp := range file.Imports {
			if p, _ := strconv.Unquote(imp.Path.Value); p == "remote-agents/internal/claudecode" {
				t.Errorf("%s importa o claudecode: use o adaptador", path)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
