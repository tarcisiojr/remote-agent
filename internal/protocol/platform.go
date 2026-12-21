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
	// SessionHeader diz de qual sessão vem a chamada do agente. Vem da própria
	// sandbox (a variável SessionEnv), então só vale dentro dela.
	SessionHeader = "X-Remote-Agents-Session"
	// SessionEnv é a variável com o nome da sessão, que o agentd põe em cada uma.
	SessionEnv = "AGENTD_SESSION"
	// AgentsDir é onde cada agente cadastrado é montado na sandbox, só para
	// leitura (AgentsDir/<id>); o que estiver em bin/ entra no PATH das sessões.
	AgentsDir = "/opt/agents"
	// EgressPolicyPath é a rota interna do control plane que o proxy de saída
	// consulta: envia os destinos da instalação e os bloqueios, recebe a
	// allowlist que vale.
	EgressPolicyPath = "/internal/egress"
	// GoProxyPath é o espelho de módulos Go no proxy de saída
	// (GOPROXY=http://egress:3128/go).
	GoProxyPath = "/go/"
)
