package agentd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFerramentasFicamNoVolumeDoWorkspace(t *testing.T) {
	for name := range toolchainEnv("x", "y") {
		t.Setenv(name, "")
	}
	t.Setenv("PATH", "/usr/bin")
	t.Setenv("CARGO_HOME", "/da/pessoa")
	repo := t.TempDir()
	if got := ToolsDir(repo); strings.Contains(got, ".git") {
		t.Fatalf("sem repositório não há .git: %s", got)
	}
	_ = os.Mkdir(filepath.Join(repo, ".git"), 0o755)
	if err := UseToolchain(repo); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(repo, ".git", "remote-agents", "tools")
	if os.Getenv("MISE_DATA_DIR") != filepath.Join(dir, "mise") || os.Getenv("CARGO_HOME") != "/da/pessoa" {
		t.Fatalf("ambiente: %q %q", os.Getenv("MISE_DATA_DIR"), os.Getenv("CARGO_HOME"))
	}
	if path := os.Getenv("PATH"); !strings.HasPrefix(path, filepath.Join(dir, "mise", "shims")) || !strings.HasSuffix(path, ":/usr/bin") {
		t.Fatalf("PATH: %s", path)
	}
	file := filepath.Join(t.TempDir(), "arquivo")
	_ = os.WriteFile(file, nil, 0o600)
	if UseToolchain(file) == nil {
		t.Fatal("pasta que não pode ser criada")
	}
}

func TestAgentesMontadosEntramNoFimDoPath(t *testing.T) {
	root := t.TempDir()
	for _, dir := range []string{"acme/bin", "vazio", "beta/bin", "claude/bin"} {
		_ = os.MkdirAll(filepath.Join(root, dir), 0o755)
	}
	_ = os.MkdirAll(filepath.Join(root, "arquivo"), 0o755)
	_ = os.WriteFile(filepath.Join(root, "arquivo", "bin"), nil, 0o600)
	old := agentsDir
	agentsDir = root
	t.Cleanup(func() { agentsDir = old })
	for name := range toolchainEnv("x", "y") {
		t.Setenv(name, "")
	}
	t.Setenv("PATH", "/usr/bin")
	if err := UseToolchain(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	want := ":/usr/bin:" + filepath.Join(root, "claude", "bin") + ":" + filepath.Join(root, "acme", "bin") + ":" + filepath.Join(root, "beta", "bin")
	if path := os.Getenv("PATH"); !strings.HasSuffix(path, want) {
		t.Fatalf("PATH: %s", path)
	}
}
