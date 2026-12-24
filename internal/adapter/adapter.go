// Package adapter reúne o que a plataforma sabe de cada agente de código que
// vem com ela. O control plane e o agentd perguntam ao adaptador, em vez de
// conferir se o agente é o Claude Code: um agente novo é um adaptador novo.
//
//	a := adapter.Of("claude --model opus")
//	if a.Conversations() {
//		command += " " + a.TaskOptions(adapter.ModeAutonomous, id, false)
//	}
package adapter

import (
	"maps"
	"slices"
	"strings"
)

// Adapter traduz o que a plataforma pede (tarefa, retomada, ferramentas) para
// a linha de comando de um agente.
type Adapter interface {
	// ID é o identificador no catálogo, também usado como base dos launchers.
	ID() string
	Name() string
	// Binary é o executável, a primeira palavra do comando.
	Binary() string
	// Hosts são os endereços de que o agente precisa na allowlist.
	Hosts() []string
	// PromptFlag é a opção que recebe a primeira mensagem; vazia, a mensagem
	// vai como argumento.
	PromptFlag() string
	// Conversations diz se o agente guarda a conversa pelo id e recebe o modo
	// de permissão: as tarefas continuam a mesma conversa.
	Conversations() bool
	// TaskOptions são as opções de uma tarefa autônoma: a conversa (nova ou
	// retomada) e o modo de permissão. Vazias se o agente não as aceita.
	TaskOptions(permissionMode, conversation string, resume bool) string
	// ContinueLatest é o comando que continua a conversa mais recente da pasta;
	// ok é falso se o agente não sabe continuar.
	ContinueLatest(command string) (continued string, ok bool)
	// Attach é o comando que abre um agente em segundo plano; vazio se não há.
	Attach(id string) string
	// WithTools liga as ferramentas da plataforma (MCP) pela linha de comando.
	// O agente que as lê de um arquivo de configuração volta igual.
	WithTools(command, mcpConfig string) string
	// MCPConfig é o trecho da configuração do agente com estes servidores MCP, no formato
	// dele; nil se ele não os recebe da plataforma.
	MCPConfig(servers []MCPServer) map[string]any
	// LauncherOptions é o que um launcher baseado neste agente acrescenta para
	// falar com a plataforma; o valor é lido do ambiente da sessão.
	LauncherOptions() string
	// Env são as pastas de configuração e de login do agente, dentro dos
	// volumes da pessoa: home é da sandbox, login é de todas as dela.
	Env(home, login string) map[string]string
	// SkillsDir é a pasta da sandbox, só da plataforma, em que o agente procura
	// skills no formato Agent Skills. Vazia, ele não as conhece: recebe um índice
	// delas nas instruções, com o caminho em SharedSkillsDir.
	SkillsDir() string
	// SteeringEnv são as variáveis que mudam para onde o agente fala ou como ele roda;
	// "NOME_*" é um prefixo. Uma variável de time não pode ter esses nomes: ela
	// mandaria no agente de cada membro, com o login dele.
	SteeringEnv() []string
	// LoginEnv são as variáveis que tomam o lugar do login da pessoa no agente. Também
	// não valem num time: cada membro passaria a usar, e a gastar, a conta de outro.
	LoginEnv() []string
	// LoginFile é o arquivo do login na pasta comum às sandboxes da pessoa, a login de Env.
	// Vazio, o agente não o guarda lá: o login acaba com a sandbox, e outra não o recebe.
	LoginFile() string
	// LoginAccount lê o LoginFile. account é o id da conta, sem token nem senha; vazio, o
	// arquivo não diz de quem é o login. found é falso se não há login nele.
	LoginAccount(file []byte) (account string, found bool)
	// SameAccount diz se duas contas de LoginAccount são a mesma e devolve a mais completa: um
	// client pode passar a informar mais, ou menos, sem que a conta mude.
	SameAccount(known, seen string) (account string, same bool)
	// AccountHint diz à pessoa como ver, no agente, o id que LoginAccount devolve.
	AccountHint() string
}

// MCPServer é um servidor MCP como o agente o alcança: pelo acesso local da sandbox.
type MCPServer struct {
	Name, URL string
	Headers   map[string]string
	// SessionHeader leva o nome da sessão, que o agente lê da variável SessionEnv.
	SessionHeader, SessionEnv string
}

// headers são os cabeçalhos com o da sessão, escrito como o agente lê uma variável.
func (s MCPServer) headers(variable string) map[string]string {
	out := map[string]string{s.SessionHeader: variable}
	maps.Copy(out, s.Headers)
	return out
}

// SharedSkillsDir é onde as skills dos perfis ficam para qualquer agente.
const SharedSkillsDir = "/etc/remote-agents/skills"

// SkillsDirs são todas as pastas de skills, sem repetir: o agente é escolhido em
// cada sessão, e qualquer um precisa achar as dele.
func SkillsDirs() []string {
	dirs := []string{SharedSkillsDir}
	for _, a := range builtin {
		if dir := a.SkillsDir(); !slices.Contains(dirs, dir) {
			dirs = append(dirs, dir)
		}
	}
	return dirs
}

// builtin são os agentes que vêm com a plataforma, na ordem do catálogo: o
// primeiro é o padrão das instalações novas.
var builtin = []Adapter{claude{}, openCode{}}

// All devolve os adaptadores da plataforma.
func All() []Adapter { return append([]Adapter(nil), builtin...) }

// Default é o agente das instalações novas.
func Default() Adapter { return builtin[0] }

// ByID devolve o adaptador do id e se ele existe. Sem adaptador, vale o
// genérico, que só abre o agente.
func ByID(id string) (Adapter, bool) {
	for _, a := range builtin {
		if a.ID() == id {
			return a, true
		}
	}
	return generic{}, false
}

// Of devolve o adaptador do agente que o comando abre, ou o genérico.
func Of(command string) Adapter {
	fields := strings.Fields(command)
	for _, a := range builtin {
		if len(fields) > 0 && fields[0] == a.Binary() {
			return a
		}
	}
	return generic{}
}

// IDs lista os ids dos adaptadores, para as mensagens de erro.
func IDs() []string {
	ids := make([]string, len(builtin))
	for i, a := range builtin {
		ids[i] = a.ID()
	}
	return ids
}

// generic é o agente que a plataforma só sabe abrir: um cadastrado sem base.
type generic struct{}

func (generic) ID() string                              { return "" }
func (generic) Name() string                            { return "" }
func (generic) Binary() string                          { return "" }
func (generic) Hosts() []string                         { return nil }
func (generic) PromptFlag() string                      { return "" }
func (generic) Conversations() bool                     { return false }
func (generic) TaskOptions(string, string, bool) string { return "" }
func (generic) ContinueLatest(string) (string, bool)    { return "", false }
func (generic) Attach(string) string                    { return "" }
func (generic) WithTools(command, _ string) string      { return command }
func (generic) MCPConfig([]MCPServer) map[string]any    { return nil }
func (generic) LauncherOptions() string                 { return "" }
func (generic) Env(string, string) map[string]string    { return nil }
func (generic) SkillsDir() string                       { return "" }
func (generic) SteeringEnv() []string                   { return nil }
func (generic) LoginEnv() []string                      { return nil }
func (generic) LoginFile() string                       { return "" }
func (generic) LoginAccount([]byte) (string, bool)      { return "", false }
func (generic) AccountHint() string                     { return "" }

// SameAccount: sem saber como o client forma o id, só o igual é o mesmo.
func (generic) SameAccount(known, seen string) (string, bool) { return known, known == seen }
