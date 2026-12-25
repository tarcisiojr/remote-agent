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
	// AgentRenewPath é onde o agentd troca a credencial dele por um token novo.
	AgentRenewPath = "/v1/agent/renew"
	// PlatformRenewPath é a rota interna do control plane que faz a troca.
	PlatformRenewPath = "/internal/agent/renew"
	// PlatformBootPath é a rota interna em que o Relay pergunta se o token do
	// ambiente do container ainda vale.
	PlatformBootPath = "/internal/agent/boot"
	// BootIssuedParam é quando o token foi emitido, em milissegundos; falta nos
	// tokens que não o dizem.
	BootIssuedParam = "issued"
	// SandboxHeader informa ao control plane qual sandbox o Relay autenticou.
	SandboxHeader = "X-Remote-Agents-Sandbox"
	// EditorHeader diz que o git vem de um editor no navegador, e de qual. O Relay o tira do
	// token e descarta o que vier no pedido.
	EditorHeader = "X-Remote-Agents-Editor"
	// SessionHeader diz de qual sessão vem a chamada do agente. Vem da própria
	// sandbox (a variável SessionEnv), então só vale dentro dela.
	SessionHeader = "X-Remote-Agents-Session"
	// SessionEnv é a variável com o nome da sessão, que o agentd põe em cada uma.
	SessionEnv = "AGENTD_SESSION"
	// GitSessionPrefix começa o usuário com que o git de uma sessão se apresenta
	// ao Relay: "session.s1". O ponto não existe num id.
	GitSessionPrefix = "session."
	// AgentsDir é onde cada agente cadastrado é montado na sandbox, só para
	// leitura (AgentsDir/<id>); o que estiver em bin/ entra no PATH das sessões.
	AgentsDir = "/opt/agents"
	// EgressPolicyPath é a rota interna do control plane que o proxy de saída
	// consulta: envia os destinos da instalação e os bloqueios, recebe a
	// allowlist que vale.
	EgressPolicyPath = "/internal/egress"
	// EgressCallerPath é onde o proxy pergunta de quem é um endereço.
	EgressCallerPath = "/internal/egress/caller"
	// GoProxyPath é o espelho de módulos Go no proxy de saída
	// (GOPROXY=http://egress:3128/go).
	GoProxyPath = "/go/"
)

// RenewRequest pede um token novo em troca da credencial de renovação.
type RenewRequest struct {
	Credential string `json:"credential"`
}

// RenewReply traz o token e a credencial da próxima vez. A anterior continua
// valendo até esta ser usada: uma resposta que se perde não tranca a sandbox.
type RenewReply struct {
	Token      string `json:"token"`
	Credential string `json:"credential"`
	// ExpiresIn é a validade do token, em segundos. É uma duração, e não uma data,
	// para não depender do relógio da sandbox.
	ExpiresIn int64 `json:"expiresIn"`
}

// MaxRenewBody limita as mensagens da renovação.
const MaxRenewBody = 4 << 10
