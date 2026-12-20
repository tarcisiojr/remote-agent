package agentd

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"remote-agents/internal/protocol"
)

// PlatformTools liga as ferramentas (MCP) da plataforma aos agentes.
type PlatformTools struct {
	// Dir é a pasta, local à sandbox, onde ficam os arquivos gerados.
	Dir      string
	RelayURL string
	RelayCA  string
}

// CAFile é onde Install grava a CA do Relay; vazio se ela for pública.
func (p PlatformTools) CAFile() string {
	if p.RelayCA == "" {
		return ""
	}
	return filepath.Join(p.Dir, "relay-ca.pem")
}

// relayHTTPURL converte o endereço WebSocket do Relay em HTTP.
func relayHTTPURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return nil, fmt.Errorf("endereço do relay inválido: %q", raw)
	}
	switch u.Scheme {
	case "ws":
		u.Scheme = "http"
	case "wss":
		u.Scheme = "https"
	}
	return u, nil
}

// Install grava a configuração MCP e devolve o caminho dela. O token não vai
// para o disco: o arquivo só cita a variável AGENTD_TOKEN, que o cliente expande.
func (p PlatformTools) Install() (string, error) {
	u, err := relayHTTPURL(p.RelayURL)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(p.Dir, 0o700); err != nil {
		return "", fmt.Errorf("criando a pasta das ferramentas: %w", err)
	}
	if ca := p.CAFile(); ca != "" {
		bundle := p.RelayCA
		// Preserva as CAs extras que a pessoa já tenha configurado.
		if current := os.Getenv("NODE_EXTRA_CA_CERTS"); current != "" && current != ca {
			if extra, err := os.ReadFile(current); err == nil {
				bundle += "\n" + string(extra)
			}
		}
		if err := os.WriteFile(ca, []byte(bundle), 0o600); err != nil {
			return "", fmt.Errorf("gravando a CA do relay: %w", err)
		}
		// Soma a CA às do sistema; as sessões herdam o ambiente do agentd.
		if err := os.Setenv("NODE_EXTRA_CA_CERTS", ca); err != nil {
			return "", err
		}
	}
	data, err := json.MarshalIndent(map[string]any{"mcpServers": map[string]any{"remote-agents": map[string]any{
		"type":    "http",
		"url":     u.JoinPath(protocol.AgentMCPPath).String(),
		"headers": map[string]string{"Authorization": "Bearer ${AGENTD_TOKEN}"},
	}}}, "", "  ")
	if err != nil {
		return "", err
	}
	path := filepath.Join(p.Dir, "mcp.json")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return "", fmt.Errorf("gravando a configuração das ferramentas: %w", err)
	}
	return path, nil
}

// withTools acrescenta a configuração MCP ao comando do Claude Code; outros
// agentes ficam como estão. A forma "--opção=valor" importa: a opção aceita
// vários arquivos e, separada por espaço, engoliria o prompt que vem depois.
func withTools(command, mcpConfig string) string {
	rest, ok := strings.CutPrefix(strings.TrimSpace(command), "claude")
	// "claude attach" liga a um agente que já tem a própria configuração.
	if mcpConfig == "" || !ok || (rest != "" && rest[0] != ' ') || strings.HasPrefix(rest, " attach ") {
		return command
	}
	return "claude '--mcp-config=" + strings.ReplaceAll(mcpConfig, "'", `'\''`) + "'" + rest
}
