package protocol

const (
	// AgentMCPPath é onde o Relay recebe as chamadas MCP dos agentes.
	AgentMCPPath = "/v1/agent/mcp"
	// PlatformMCPPath é a rota interna do control plane que as atende.
	PlatformMCPPath = "/internal/mcp"
	// SandboxHeader informa ao control plane qual sandbox o Relay autenticou.
	SandboxHeader = "X-Remote-Agents-Sandbox"
)
