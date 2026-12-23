package blueprints

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/devcontainer"
	"remote-agents/internal/protocol"
)

const (
	catalogSuffix  = ".devcontainer.json"
	orgContextFile = "org-context.md"
)

// Catalog são os blueprints embutidos e as instruções da empresa.
type Catalog struct {
	OrgContext string
	Blueprints []cp.Blueprint
}

// LoadCatalog lê uma pasta com um arquivo <id>.devcontainer.json por blueprint
// e, se houver, org-context.md com as instruções para todos os agentes. A
// pasta não tem subpastas para caber num ConfigMap.
func LoadCatalog(dir string) (Catalog, error) {
	var c Catalog
	org, err := os.ReadFile(filepath.Join(dir, orgContextFile))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return Catalog{}, fmt.Errorf("lendo as instruções da empresa: %w", err)
	}
	c.OrgContext = string(org)
	files, err := filepath.Glob(filepath.Join(dir, "*"+catalogSuffix))
	if err != nil {
		return Catalog{}, fmt.Errorf("lendo o catálogo de blueprints: %w", err)
	}
	for _, path := range files {
		data, err := os.ReadFile(path)
		if err != nil {
			return Catalog{}, fmt.Errorf("lendo o catálogo de blueprints: %w", err)
		}
		b, err := catalogBlueprint(strings.TrimSuffix(filepath.Base(path), catalogSuffix), data)
		if err != nil {
			return Catalog{}, fmt.Errorf("%w: %s: %v", cp.ErrInvalidInput, filepath.Base(path), err)
		}
		c.Blueprints = append(c.Blueprints, b)
	}
	if len(c.Blueprints) == 0 {
		return Catalog{}, fmt.Errorf("%w: nenhum blueprint (*%s) em %s", cp.ErrInvalidInput, catalogSuffix, dir)
	}
	return c, nil
}

func catalogBlueprint(id string, data []byte) (cp.Blueprint, error) {
	f, _, err := devcontainer.Parse(data)
	switch {
	case err != nil:
		return cp.Blueprint{}, err
	case !protocol.ValidID(id) || f.Name == "":
		return cp.Blueprint{}, errors.New("identificador inválido ou sem nome")
	case f.Build:
		return cp.Blueprint{}, errors.New("o catálogo usa imagens prontas (image); Dockerfile só pela interface")
	case strings.TrimSpace(f.Agent) == "":
		// Política: sessões são o agente, nunca um shell.
		return cp.Blueprint{}, errors.New("falta customizations.remote-agents.agent")
	}
	return cp.Blueprint{
		ID: id, Name: f.Name, Description: f.Description, Image: f.Image, SessionInit: f.Agent,
		Context: f.Instructions, Setup: f.Setup, MemoryMB: f.MemoryMB, CPUs: f.CPUs, DiskGB: f.DiskGB, Size: f.Size, Docker: f.Docker, Browser: f.Browser, Source: cp.BlueprintBuiltin,
	}, nil
}
