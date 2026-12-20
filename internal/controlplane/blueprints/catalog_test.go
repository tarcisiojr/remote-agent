package blueprints

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	cp "remote-agents/internal/controlplane"
)

func catalogDir(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, text := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestLoadCatalog(t *testing.T) {
	c, err := LoadCatalog(catalogDir(t, map[string]string{
		"org-context.md": "Use pt-BR.",
		"linux-claude.devcontainer.json": `{"name": "Linux + Claude", "features": {"ghcr.io/devcontainers/features/docker-in-docker:2": {}}, "postStartCommand": "npm ci",
			"hostRequirements": {"memory": "2gb"}, "customizations": {"remote-agents": {"agent": "claude"}}}`,
	}))
	if err != nil || c.OrgContext != "Use pt-BR." || len(c.Blueprints) != 1 {
		t.Fatalf("LoadCatalog = %+v, %v", c, err)
	}
	b := c.Blueprints[0]
	if b.ID != "linux-claude" || b.Source != cp.BlueprintBuiltin || b.SessionInit != "claude" || b.MemoryMB != 2048 || !b.Docker || b.Setup != "npm ci" {
		t.Fatalf("blueprint: %+v", b)
	}
}

func TestLoadCatalogInvalido(t *testing.T) {
	const agent = `"customizations": {"remote-agents": {"agent": "claude"}}`
	for name, text := range map[string]string{
		"a.devcontainer.json":        "{",
		"b.devcontainer.json":        `{"name": "Sem agente"}`,
		"c.devcontainer.json":        "{" + agent + "}",
		"Invalido.devcontainer.json": `{"name": "X", ` + agent + "}",
		"d.devcontainer.json":        `{"name": "X", "build": {"dockerfile": "Dockerfile"}, ` + agent + "}",
		"outro.json":                 "{}",
	} {
		if _, err := LoadCatalog(catalogDir(t, map[string]string{name: text})); !errors.Is(err, cp.ErrInvalidInput) {
			t.Errorf("%s: %q deveria ser recusado: %v", name, text, err)
		}
	}
	for _, unreadable := range []string{"org-context.md", "a.devcontainer.json"} {
		dir := t.TempDir()
		if err := os.Mkdir(filepath.Join(dir, unreadable), 0o755); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadCatalog(dir); err == nil || errors.Is(err, cp.ErrInvalidInput) {
			t.Errorf("%s ilegível: %v", unreadable, err)
		}
	}
}

func TestLoadCatalogDoProjeto(t *testing.T) {
	c, err := LoadCatalog(filepath.Join("..", "..", "..", "deploy", "blueprints"))
	if err != nil || len(c.Blueprints) < 1 || c.OrgContext == "" {
		t.Fatalf("o catálogo do projeto deveria ser válido: %+v %v", c, err)
	}
}
