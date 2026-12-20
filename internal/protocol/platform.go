package protocol

const (
	// AgentMCPPath é onde o Relay recebe as chamadas MCP dos agentes.
	AgentMCPPath = "/v1/agent/mcp"
	// PlatformMCPPath é a rota interna do control plane que as atende.
	PlatformMCPPath = "/internal/mcp"
	// AgentGitPath é onde o Relay recebe o git das sandboxes. Depois dele vêm o
	// host e o caminho do repositório.
	AgentGitPath = "/v1/agent/git/"
	// PlatformGitPath é a rota interna do control plane que acrescenta a credencial.
	PlatformGitPath = "/internal/git/"
	// SandboxHeader informa ao control plane qual sandbox o Relay autenticou.
	SandboxHeader = "X-Remote-Agents-Sandbox"
	// GoProxyPath é o espelho de módulos Go no proxy de saída
	// (GOPROXY=http://egress:3128/go).
	GoProxyPath = "/go/"
)
