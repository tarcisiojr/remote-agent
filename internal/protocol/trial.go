package protocol

// A sandbox de teste confere uma versão de blueprint antes de ela valer: prepara
// o ambiente como qualquer outra, roda os comandos do blueprint e conta o
// resultado. Ninguém abre sessão nela.

// TrialPath é o caminho que, num pedido TypeWorkspace, pede o resultado do teste.
// Um agentd anterior o procura entre os arquivos mudados e responde que não existe.
const TrialPath = "remote-agents:trial"

// MaxTrialOutput é quanto da saída vai na resposta: o fim, onde está o erro.
const MaxTrialOutput = 64 << 10

// Etapas do teste.
const (
	TrialPrepare = "prepare" // o clone e o script de preparação
	TrialChecks  = "checks"  // os comandos do blueprint
)

// Trial é o resultado do teste, até onde ele chegou.
type Trial struct {
	// Done diz que terminou; antes disso, só Step vale.
	Done   bool   `json:"done"`
	Passed bool   `json:"passed"`
	Step   string `json:"step"`
	// Command e ExitCode são do comando que falhou; ExitCode é -1 quando ele não
	// chegou a terminar.
	Command  string `json:"command,omitempty"`
	ExitCode int    `json:"exitCode,omitempty"`
	TimedOut bool   `json:"timedOut,omitempty"`
	// Error é o motivo de uma preparação que falhou.
	Error string `json:"error,omitempty"`
	// Updated diz que o workspace salvo foi levado ao código do remoto, quando pedido. Um
	// agentd anterior ao recurso nunca o diz, e o workspace dele não é salvo.
	Updated bool `json:"updated,omitempty"`
	// Commit é o do repositório testado, se havia um.
	Commit string `json:"commit,omitempty"`
	Output string `json:"output,omitempty"`
}
