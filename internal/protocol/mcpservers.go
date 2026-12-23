package protocol

import (
	"fmt"
	"regexp"
)

const (
	// AgentMCPServersPath é onde o Relay recebe as chamadas dos agentes aos servidores MCP
	// do cadastro. Depois dele vem o id do servidor.
	AgentMCPServersPath = AgentMCPPath + "/"
	// PlatformMCPServersPath é a rota interna do control plane que as atende.
	PlatformMCPServersPath = "/internal/mcp-servers/"
	// PlatformMCPServer é o nome das ferramentas da própria plataforma na configuração dos
	// agentes.
	PlatformMCPServer = "remote-agents"
)

// MCPServer é um servidor MCP do cadastro que a sandbox recebe. O endereço e a credencial
// ficam na plataforma: o agente só conhece o nome e o id.
type MCPServer struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

var mcpServerName = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// ValidMCPServerName confere o nome, que vira uma chave na configuração de cada agente.
func ValidMCPServerName(name string) bool {
	return mcpServerName.MatchString(name) && name != PlatformMCPServer
}

func checkMCPServers(servers []MCPServer) error {
	for _, s := range servers {
		if !ValidMCPServerName(s.Name) || !ValidID(s.ID) {
			return fmt.Errorf("%w: servidor MCP %q", ErrInvalidMessage, s.Name)
		}
	}
	return nil
}
