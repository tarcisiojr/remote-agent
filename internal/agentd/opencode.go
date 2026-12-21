package agentd

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"remote-agents/internal/protocol"
)

// OpenCodeBinary é o executável do OpenCode.
const OpenCodeBinary = "opencode"

// IsOpenCode informa se o comando abre o OpenCode.
func IsOpenCode(command string) bool {
	fields := strings.Fields(command)
	return len(fields) > 0 && fields[0] == OpenCodeBinary
}

// InstallOpenCode grava a configuração global do OpenCode em configDir: as
// ferramentas da plataforma, as instruções da empresa e o que não pode valer
// numa sandbox. O OpenCode não aceita a configuração pela linha de comando,
// como o Claude Code; o arquivo é refeito a cada início do agentd.
//
// O token não vai para o disco: o arquivo cita {env:AGENTD_TOKEN}, que o
// OpenCode lê do ambiente da sessão.
func (p PlatformTools) InstallOpenCode(configDir, instructions string) (string, error) {
	u, err := relayHTTPURL(p.RelayURL)
	if err != nil {
		return "", err
	}
	config := map[string]any{
		"$schema": "https://opencode.ai/config.json",
		// A versão é a da imagem; atualizar sozinho mudaria o agente no meio do trabalho.
		"update": "disable",
		// Compartilhar publica a conversa num link externo, fora da plataforma.
		"share": "disabled",
		"mcp": map[string]any{"servers": map[string]any{platformServer: map[string]any{
			"type":    "remote",
			"url":     u.JoinPath(protocol.AgentMCPPath).String(),
			"oauth":   false,
			"headers": map[string]string{"Authorization": "Bearer {env:AGENTD_TOKEN}", protocol.SessionHeader: "{env:" + protocol.SessionEnv + "}"},
		}}},
	}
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
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return "", fmt.Errorf("gravando a configuração do OpenCode: %w", err)
	}
	return path, nil
}
