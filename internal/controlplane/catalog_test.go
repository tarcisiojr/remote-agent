package controlplane

import (
	"errors"
	"path/filepath"
	"testing"
)

func TestParseCatalog(t *testing.T) {
	c, err := ParseCatalog([]byte(`
orgContext: "Use pt-BR."
blueprints:
  - id: linux-claude
    name: Linux + Claude
    sessionInit: claude
    memoryMb: 2048
`))
	if err != nil || c.OrgContext != "Use pt-BR." || len(c.Blueprints) != 1 {
		t.Fatalf("ParseCatalog = %+v, %v", c, err)
	}
	if b := c.Blueprints[0]; b.Source != BlueprintBuiltin || b.SessionInit != "claude" || b.MemoryMB != 2048 {
		t.Fatalf("blueprint: %+v", b)
	}
}

func TestParseCatalogInvalido(t *testing.T) {
	for _, yml := range []string{
		"blueprints: [",
		"blueprints: []",
		"blueprints:\n  - id: Invalido\n    name: X",
		"blueprints:\n  - id: a\n    name: A\n  - id: a\n    name: B",
		"blueprints:\n  - id: a",
	} {
		if _, err := ParseCatalog([]byte(yml)); !errors.Is(err, ErrInvalidInput) {
			t.Errorf("%q deveria ser recusado: %v", yml, err)
		}
	}
}

func TestLoadCatalogDoArquivoDoProjeto(t *testing.T) {
	c, err := LoadCatalog(filepath.Join("..", "..", "deploy", "blueprints.yaml"))
	if err != nil || len(c.Blueprints) < 1 || c.OrgContext == "" {
		t.Fatalf("o catálogo do projeto deveria ser válido: %+v %v", c, err)
	}
	if _, err := LoadCatalog(filepath.Join(t.TempDir(), "nao-existe.yaml")); err == nil {
		t.Fatal("arquivo ausente deveria falhar")
	}
}
