package adapter

import (
	"regexp"
	"slices"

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

// MCPConfig é o arquivo de --mcp-config.
func (claude) MCPConfig(servers []MCPServer) map[string]any {
	out := map[string]any{}
	for _, s := range servers {
		out[s.Name] = map[string]any{"type": "http", "url": s.URL, "headers": s.headers("${" + s.SessionEnv + ":-}")}
	}
	return map[string]any{"mcpServers": out}
}

// LauncherOptions repassa a configuração do Platform MCP, que o agentd informa
// a cada sessão em AGENTD_MCP_CONFIG.
func (claude) LauncherOptions() string { return `--mcp-config="$AGENTD_MCP_CONFIG"` }

// Env separa o login, compartilhado entre as sandboxes da pessoa, do resto da
// pasta, que é da sandbox.
func (claude) Env(home, login string) map[string]string {
	return map[string]string{claudecode.EnvConfigDir: home + "/claude", claudecode.EnvLoginDir: login + "/claude"}
}

// SkillsDir é a pasta gerenciada, que vale mais do que as skills da pessoa e as
// do repositório com o mesmo nome. A do login não serve: é compartilhada.
func (claude) SkillsDir() string { return "/etc/claude-code/.claude/skills" }

func (claude) SteeringEnv() []string {
	return []string{"CLAUDE_*", "ANTHROPIC_BASE_URL", "ANTHROPIC_BEDROCK_*", "ANTHROPIC_VERTEX_*", "ANTHROPIC_FOUNDRY_*", "ANTHROPIC_CUSTOM_HEADERS", "ANTHROPIC_UNIX_SOCKET", "ANTHROPIC_CONFIG_DIR"}
}

// LoginEnv: com uma destas, o Claude Code deixa de usar a assinatura de quem entrou. A
// terceira, CLAUDE_CODE_OAUTH_TOKEN, já está em SteeringEnv.
func (claude) LoginEnv() []string { return []string{"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN"} }

// LoginFile é o arquivo que o Claude Code grava na pasta de Env.
func (claude) LoginFile() string { return "claude/" + claudecode.LoginFile }

// SameAccount junta a organização com e sem a pessoa.
func (claude) SameAccount(known, seen string) (string, bool) {
	return claudecode.SameAccount(known, seen)
}

func (claude) LoginAccount(file []byte) (string, bool) { return claudecode.LoginAccount(file) }

func (claude) AccountHint() string {
	return "Onde a sua conta estiver aberta no Claude Code, claude auth status mostra o orgId dela, que é a primeira parte do id."
}

// skillCommand é a marca de um comando que o Claude Code roda ao abrir a skill,
// antes de o agente lê-la: !`comando` ou um bloco ```!. Vale em qualquer ponto
// da linha: ele também a reconhece depois de um texto ou num item de lista. Um
// "!" colado a uma palavra ou a uma crase é texto: `println!`, `save!`, `!`.
var skillCommand = regexp.MustCompile("(^|[^\\pL\\pN_`])!`|(```|~~~)[ \t]*!")

// SkillRunsAlone diz se a skill faz algum agente da plataforma executar
// comandos, ou dispensar a aprovação deles, sem ninguém pedir. fields são os
// campos do cabeçalho do SKILL.md, e text é o arquivo inteiro: o agente pode
// discordar de onde o cabeçalho termina.
func SkillRunsAlone(fields []string, text string) bool {
	return slices.Contains(fields, "hooks") || slices.Contains(fields, "allowed-tools") || skillCommand.MatchString(text)
}
