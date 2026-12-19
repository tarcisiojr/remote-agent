package controlplane

import (
	"fmt"
	"os"
	"strings"

	"gopkg.in/yaml.v3"

	"remote-agents/internal/protocol"
)

// Catalog é o conteúdo do arquivo de blueprints embutidos.
type Catalog struct {
	OrgContext string      `yaml:"orgContext"`
	Blueprints []Blueprint `yaml:"-"`
}

type catalogFile struct {
	OrgContext string `yaml:"orgContext"`
	Blueprints []struct {
		ID          string `yaml:"id"`
		Name        string `yaml:"name"`
		Description string `yaml:"description"`
		Image       string `yaml:"image"`
		SessionInit string `yaml:"sessionInit"`
		Context     string `yaml:"context"`
		Setup       string `yaml:"setup"`
		MemoryMB    int    `yaml:"memoryMb"`
	} `yaml:"blueprints"`
}

// LoadCatalog lê e valida o arquivo YAML de blueprints.
func LoadCatalog(path string) (Catalog, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Catalog{}, fmt.Errorf("lendo o catálogo de blueprints: %w", err)
	}
	return ParseCatalog(data)
}

// ParseCatalog interpreta o YAML do catálogo.
func ParseCatalog(data []byte) (Catalog, error) {
	var f catalogFile
	if err := yaml.Unmarshal(data, &f); err != nil {
		return Catalog{}, fmt.Errorf("%w: catálogo de blueprints: %v", ErrInvalidInput, err)
	}
	c := Catalog{OrgContext: f.OrgContext}
	seen := map[string]bool{}
	for _, b := range f.Blueprints {
		if !protocol.ValidID(b.ID) || seen[b.ID] || b.Name == "" {
			return Catalog{}, fmt.Errorf("%w: blueprint %q inválido ou repetido", ErrInvalidInput, b.ID)
		}
		if strings.TrimSpace(b.SessionInit) == "" {
			// Política: sessões são o agente, nunca um shell.
			return Catalog{}, fmt.Errorf("%w: o blueprint %q precisa de sessionInit (o agente)", ErrInvalidInput, b.ID)
		}
		seen[b.ID] = true
		c.Blueprints = append(c.Blueprints, Blueprint{
			ID: b.ID, Name: b.Name, Description: b.Description, Image: b.Image,
			SessionInit: b.SessionInit, Context: b.Context, Setup: b.Setup, MemoryMB: b.MemoryMB, Source: BlueprintBuiltin,
		})
	}
	if len(c.Blueprints) == 0 {
		return Catalog{}, fmt.Errorf("%w: o catálogo não tem blueprints", ErrInvalidInput)
	}
	return c, nil
}
