package agentd

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"

	"remote-agents/internal/adapter"
)

// InstallOpenCode grava a configuração global do OpenCode em configDir: as
// ferramentas da plataforma, as instruções da empresa e o que não pode valer
// numa sandbox. O OpenCode não aceita a configuração pela linha de comando,
// como o Claude Code; o arquivo é refeito a cada início do agentd.
//
// O token não vai para o disco: quem o põe é o acesso local.
func (p PlatformTools) InstallOpenCode(configDir, instructions string) (string, error) {
	openCode := adapter.Of(adapter.OpenCodeBinary)
	config := map[string]any{
		"$schema": "https://opencode.ai/config.json",
		// A versão é a da imagem; atualizar sozinho mudaria o agente no meio do trabalho.
		"update": "disable",
		// Compartilhar publica a conversa num link externo, fora da plataforma.
		"share": "disabled",
		// As skills dos perfis; as do repositório e as da pessoa seguem valendo.
		"skills": []string{openCode.SkillsDir()},
	}
	maps.Copy(config, openCode.MCPConfig(p.servers()))
	if instructions != "" {
		config["instructions"] = []string{instructions}
	}
	data, err := json.MarshalIndent(config, "", "  ")
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(configDir, 0o700); err != nil {
		return "", fmt.Errorf("criando a pasta do OpenCode: %w", err)
	}
	path := filepath.Join(configDir, "opencode.json")
	if err := replaceFile(path, data); err != nil {
		return "", fmt.Errorf("gravando a configuração do OpenCode: %w", err)
	}
	return path, nil
}
