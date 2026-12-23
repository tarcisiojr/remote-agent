package agentd

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"

	"remote-agents/internal/adapter"
	"remote-agents/internal/protocol"
)

// PlatformTools liga as ferramentas (MCP) da plataforma aos agentes.
type PlatformTools struct {
	// Dir é a pasta, local à sandbox, onde ficam os arquivos gerados.
	Dir     string
	RelayCA string
	// MCP é o acesso local às ferramentas (LocalAccess.MCP), que põe o token.
	MCP func() (url string, headers map[string]string)
	// Servers são os servidores MCP do cadastro, além das ferramentas da plataforma.
	Servers []protocol.MCPServer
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

// servers são as ferramentas da plataforma e os servidores do cadastro, todos pelo acesso
// local. O nome da plataforma nunca é de outro: protocol.ValidMCPServerName o recusa.
func (p PlatformTools) servers() []adapter.MCPServer {
	url, headers := p.MCP()
	server := func(name, url string) adapter.MCPServer {
		return adapter.MCPServer{Name: name, URL: url, Headers: headers, SessionHeader: protocol.SessionHeader, SessionEnv: protocol.SessionEnv}
	}
	out := []adapter.MCPServer{server(protocol.PlatformMCPServer, url)}
	for _, s := range p.Servers {
		out = append(out, server(s.Name, url+"/"+s.ID))
	}
	return out
}

// Install grava a configuração MCP e devolve o caminho dela. O token não vai
// para o disco: quem o põe é o acesso local.
func (p PlatformTools) Install() (string, error) {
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
	return p.InstallMCP()
}

// InstallMCP grava só a configuração MCP que as sessões passam ao agente.
func (p PlatformTools) InstallMCP() (string, error) {
	data, err := json.MarshalIndent(adapter.Default().MCPConfig(p.servers()), "", "  ")
	if err != nil {
		return "", err
	}
	path := filepath.Join(p.Dir, "mcp.json")
	// De uma vez: uma sessão pode estar abrindo agora.
	if err := replaceFile(path, data); err != nil {
		return "", fmt.Errorf("gravando a configuração das ferramentas: %w", err)
	}
	return path, nil
}

// withTools liga as ferramentas da plataforma ao agente do comando, se ele as
// recebe pela linha de comando; os outros as leem da configuração dele.
func withTools(command, mcpConfig string) string {
	return adapter.Of(command).WithTools(command, mcpConfig)
}
