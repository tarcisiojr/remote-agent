package adapter

import (
	"remote-agents/internal/claudecode"
	"remote-agents/internal/shell"
)

// Modos de permissão das tarefas autônomas. Valem para os agentes que guardam
// a conversa (Conversations); os nomes são os do Claude Code.
const (
	// ModeAutonomous dispensa as aprovações: é o padrão das tarefas, que rodam
	// sem ninguém por perto, isoladas na sandbox.
	ModeAutonomous = claudecode.ModeBypass
	ModeDefault    = claudecode.ModeDefault
)

// ValidPermissionMode informa se o modo é aceito numa tarefa autônoma.
func ValidPermissionMode(mode string) bool { return claudecode.ValidPermissionMode(mode) }

// claude é o Claude Code. O que só ele faz no agentd (hooks dos alertas,
// agentes em segundo plano e retomada depois de suspender) fica nos tipos
// Claude* do agentd.
type claude struct{}

func (claude) ID() string         { return "claude" }
func (claude) Name() string       { return "Claude Code" }
func (claude) Binary() string     { return claudecode.Binary }
func (claude) PromptFlag() string { return "" }
func (claude) Hosts() []string {
	return []string{".anthropic.com", ".claude.ai", ".claude.com"}
}
func (claude) Conversations() bool { return true }

func (claude) TaskOptions(permissionMode, conversation string, resume bool) string {
	option := claudecode.NewConversation(conversation)
	if resume {
		option = claudecode.Resume(conversation)
	}
	return claudecode.Options(permissionMode, option)
}

func (claude) ContinueLatest(command string) (string, bool) {
	return claudecode.WithOption(command, claudecode.Continue), true
}

func (claude) Attach(id string) string { return claudecode.Attach(id) }

// WithTools usa a forma "--opção=valor": a opção aceita vários arquivos e,
// separada por espaço, engoliria o prompt que vem depois. "attach" liga a um
// agente já aberto, que tem a própria configuração.
func (claude) WithTools(command, mcpConfig string) string {
	if mcpConfig == "" || !claudecode.Starts(command) {
		return command
	}
	return claudecode.WithOption(command, shell.Quote("--mcp-config="+mcpConfig))
}

// LauncherOptions repassa a configuração do Platform MCP, que o agentd informa
// a cada sessão em AGENTD_MCP_CONFIG.
func (claude) LauncherOptions() string { return `--mcp-config="$AGENTD_MCP_CONFIG"` }

// Env separa o login, compartilhado entre as sandboxes da pessoa, do resto da
// pasta, que é da sandbox.
func (claude) Env(home, login string) map[string]string {
	return map[string]string{claudecode.EnvConfigDir: home + "/claude", claudecode.EnvLoginDir: login + "/claude"}
}
