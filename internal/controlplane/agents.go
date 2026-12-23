package controlplane

import (
	"cmp"
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"remote-agents/internal/adapter"
	"remote-agents/internal/protocol"
	"remote-agents/internal/shell"
)

// Formas de entregar a primeira mensagem ao agente.
const (
	PromptArgument = "argument" // como argumento: agente "mensagem"
	PromptOption   = "option"   // por uma opção: agente --prompt "mensagem"
	PromptNone     = "none"     // o agente não recebe mensagem ao abrir
)

// Estados da instalação de um agente cadastrado.
const (
	AgentBuilding = "building"
	AgentReady    = "ready"
	AgentFailed   = "failed"
)

// Agent é um client de agente que a plataforma sabe operar. O agente é
// escolhido na sessão: o blueprint define só o ambiente e, se quiser, o padrão.
type Agent struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Args são o executável e as opções fixas; a plataforma põe as aspas.
	Args []string `json:"args"`
	// Command é a linha que a plataforma digita na sessão, montada de Args.
	Command string `json:"command"`
	// Base é o agente conhecido de que este herda a integração com a
	// plataforma (um launcher do Claude Code, por exemplo); vazio, nenhum.
	Base string `json:"base,omitempty"`
	// Prompt é como a primeira mensagem chega (PromptArgument, PromptOption
	// ou PromptNone); PromptFlag é a opção, no caso de PromptOption.
	Prompt     string `json:"prompt"`
	PromptFlag string `json:"promptFlag,omitempty"`
	// Hosts são os destinos da internet de que ele precisa; entram na
	// allowlist enquanto ele estiver homologado.
	Hosts []string `json:"hosts"`
	// Env são as variáveis de que ele precisa (chaves de API), que cada
	// pessoa salva em Variáveis.
	Env []string `json:"env"`
	// InstallHosts são os destinos de que só a instalação precisa (de onde o
	// executável é baixado): entram na allowlist só enquanto ela roda.
	InstallHosts []string `json:"installHosts,omitempty"`
	// Login são o executável e as opções do comando que autentica a pessoa no
	// agente; vazio, ele não tem login próprio. Aparece na Nova sessão como um
	// agente à parte ("<nome>: entrar"), homologado junto com este.
	Login []string `json:"login,omitempty"`
	// StateEnv é a variável que diz ao agente onde guardar o estado dele (o
	// login, por exemplo). A plataforma a aponta para uma pasta no volume de
	// login da pessoa, que vale em todas as sandboxes dela.
	StateEnv string `json:"stateEnv,omitempty"`
	// LoginOf, na entrada de login, é o agente a que ela pertence.
	LoginOf string `json:"loginOf,omitempty"`
	// Install são os passos de instalação, no formato do Dockerfile. Viram uma
	// imagem própria, montada só para leitura em cada sandbox nova.
	Install string `json:"install,omitempty"`
	// Image é a imagem da última instalação que deu certo: é a que vale.
	Image string     `json:"image,omitempty"`
	Proof ImageProof `json:"-"`
	// Build é o estado da última instalação (AgentBuilding, AgentReady ou
	// AgentFailed) e BuildLog, o fim da saída dela.
	Build    string `json:"build,omitempty"`
	BuildLog string `json:"buildLog,omitempty"`
	// Custom diz se foi cadastrado pelo administrador (os outros vêm com a
	// plataforma e não mudam).
	Custom    bool      `json:"custom"`
	UpdatedBy string    `json:"updatedBy,omitempty"`
	UpdatedAt time.Time `json:"updatedAt,omitzero"`
	// CreatedAt desempata agentes de mesmo comando (ver blueprintAgent). Vazia nos
	// da plataforma e nos cadastrados antes de ela existir.
	CreatedAt time.Time `json:"createdAt,omitzero"`
	// Enabled diz se o administrador o homologou; Default, se é o das sessões
	// abertas sem escolha.
	Enabled bool `json:"enabled"`
	Default bool `json:"default"`
}

// builtinAgents são os clients que vêm com a plataforma, um por adaptador:
// estão na imagem base e o agentd os configura.
var builtinAgents = builtinCatalog()

func builtinCatalog() []Agent {
	var agents []Agent
	for _, ad := range adapter.All() {
		a := Agent{
			ID: ad.ID(), Name: ad.Name(), Args: []string{ad.Binary()}, Prompt: PromptArgument,
			Hosts: ad.Hosts(), Env: []string{},
		}
		if flag := ad.PromptFlag(); flag != "" {
			a.Prompt, a.PromptFlag = PromptOption, flag
		}
		a.Command = commandLine(a.Args)
		agents = append(agents, a)
	}
	return agents
}

// adapterOf é o adaptador do agente: o dele, se vem com a plataforma, ou o da
// base, num launcher. Sem nenhum, o genérico, que só abre o agente.
func adapterOf(a Agent) adapter.Adapter {
	id := a.ID
	if a.Custom {
		id = a.Base
	}
	ad, _ := adapter.ByID(id)
	return ad
}

// TakesMCP diz se o agente recebe os servidores MCP do cadastro.
func (a Agent) TakesMCP() bool {
	return a.LoginOf == "" && adapterOf(a).MCPConfig([]adapter.MCPServer{{}}) != nil
}

// AgentSettings são os agentes que o administrador homologou.
type AgentSettings struct {
	Enabled []string `json:"enabled"`
	Default string   `json:"default"`
}

// DefaultAgentSettings homologa os que vêm com a plataforma, com o Claude
// Code como padrão.
func DefaultAgentSettings() AgentSettings {
	ids := make([]string, len(builtinAgents))
	for i, a := range builtinAgents {
		ids[i] = a.ID
	}
	return AgentSettings{Enabled: ids, Default: builtinAgents[0].ID}
}

// plainWord é o que o shell lê como uma palavra só, sem aspas.
var plainWord = regexp.MustCompile(`^[A-Za-z0-9@%+=:,./_-]+$`)

// commandLine junta os argumentos numa linha de shell, com aspas onde preciso:
// nenhum argumento vira outro comando.
func commandLine(args []string) string {
	words := make([]string, len(args))
	for i, a := range args {
		words[i] = a
		if !plainWord.MatchString(a) {
			words[i] = shell.Quote(a)
		}
	}
	return strings.Join(words, " ")
}

// KnownAgentCommand diz se o comando é exatamente o de um agente que vem com
// a plataforma, sem opções. O comando é digitado num shell: aceitar
// "claude && bash" abriria esse shell para quem abrisse a sessão.
func KnownAgentCommand(command string) bool {
	return slices.ContainsFunc(builtinAgents, func(a Agent) bool { return a.Command == command })
}

// agentsOfCommand diz de quais agentes do catálogo é um comando já aceito: o
// próprio comando do agente, seguido ou não de opções. Vale o mais longo, que mais
// de um agente pode ter. Serve ao que não guarda o agente, como o comando do
// blueprint; uma sessão usa o id.
func agentsOfCommand(catalog []Agent, command string) []Agent {
	command = strings.TrimSpace(command)
	var found []Agent
	for _, a := range catalog {
		if command != a.Command && !strings.HasPrefix(command, a.Command+" ") {
			continue
		}
		switch {
		case len(found) == 0 || len(a.Command) > len(found[0].Command):
			found = []Agent{a}
		case len(a.Command) == len(found[0].Command):
			found = append(found, a)
		}
	}
	return found
}

// blueprintAgent escolhe, entre os agentes do comando do blueprint, o da sessão
// aberta sem escolha: só os homologados, e entre eles o padrão ou, sem ele, o mais
// antigo. O nome não conta: uma cópia não toma o lugar do original por vir antes na
// lista. Os sem data (da plataforma ou cadastrados antes de ela existir) são os mais
// antigos. Vazio se nenhum está homologado.
func (a AgentSettings) blueprintAgent(candidates []Agent) string {
	var chosen Agent
	for _, c := range candidates {
		if c.LoginOf != "" || !a.enabled(c) {
			continue
		}
		if c.ID == a.Default {
			return c.ID
		}
		if chosen.ID == "" || c.CreatedAt.Before(chosen.CreatedAt) {
			chosen = c
		}
	}
	return chosen.ID
}

// enabled diz se o agente está homologado; a entrada de login acompanha o dela.
func (a AgentSettings) enabled(agent Agent) bool {
	return slices.Contains(a.Enabled, cmp.Or(agent.LoginOf, agent.ID))
}

func (a AgentSettings) check(catalog []Agent) error {
	if len(a.Enabled) == 0 {
		return fmt.Errorf("%w: homologue ao menos um agente", ErrInvalidInput)
	}
	for i, id := range a.Enabled {
		agent := catalogAgent(catalog, id)
		// A entrada de login não se homologa sozinha: acompanha o agente dela.
		if agent.ID == "" || agent.LoginOf != "" {
			return fmt.Errorf("%w: a plataforma não conhece o agente %q", ErrInvalidInput, id)
		}
		if agent.Install != "" && agent.Image == "" {
			return fmt.Errorf("%w: o agente %q ainda não foi instalado", ErrInvalidInput, id)
		}
		if slices.Contains(a.Enabled[:i], id) {
			return fmt.Errorf("%w: o agente %q aparece duas vezes", ErrInvalidInput, id)
		}
	}
	if !slices.Contains(a.Enabled, a.Default) {
		return fmt.Errorf("%w: o agente padrão precisa estar homologado", ErrInvalidInput)
	}
	return nil
}

// agentSettings devolve os agentes homologados que estão valendo.
func (s *Service) agentSettings(ctx context.Context) (AgentSettings, error) {
	a, err := s.store.AgentSettings(ctx)
	if err != nil || a == nil {
		return DefaultAgentSettings(), err
	}
	return *a, nil
}

// Agents lista os agentes que a plataforma conhece, com os homologados marcados:
// primeiro os que vêm com ela, depois os cadastrados, por nome.
func (s *Service) Agents(ctx context.Context) ([]Agent, error) {
	settings, err := s.agentSettings(ctx)
	if err != nil {
		return nil, err
	}
	agents, err := s.agentCatalog(ctx)
	if err != nil {
		return nil, err
	}
	for i := range agents {
		agents[i].Enabled = settings.enabled(agents[i])
		agents[i].Default = agents[i].ID == settings.Default
	}
	return agents, nil
}

// agentCatalog são os agentes que vêm com a plataforma e os cadastrados.
func (s *Service) agentCatalog(ctx context.Context) ([]Agent, error) {
	custom, err := s.store.CustomAgents(ctx)
	if err != nil {
		return nil, err
	}
	slices.SortFunc(custom, func(a, b Agent) int { return cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) })
	catalog := slices.Clone(builtinAgents)
	for i := range catalog {
		catalog[i].Image = s.cfg.AgentImages[catalog[i].ID]
	}
	for _, a := range custom {
		catalog = append(catalog, a)
		if len(a.Login) > 0 {
			catalog = append(catalog, loginAgent(a))
		}
	}
	return catalog, nil
}

// loginSuffix forma o id da entrada de login de um agente.
const loginSuffix = "-login"

// loginAgent é a entrada com que a pessoa se autentica num agente que tem
// login próprio. Toda sessão é um agente, nunca um shell: sem esta entrada não
// haveria onde rodar o comando de login. Não recebe mensagem ao abrir.
func loginAgent(a Agent) Agent {
	return Agent{
		ID: a.ID + loginSuffix, Name: a.Name + ": entrar", Args: a.Login, Command: commandLine(a.Login),
		Prompt: PromptNone, Hosts: []string{}, Env: []string{}, Custom: true, LoginOf: a.ID,
		UpdatedBy: a.UpdatedBy, UpdatedAt: a.UpdatedAt, CreatedAt: a.CreatedAt,
	}
}

// SetAgents muda os agentes homologados; nil volta aos da instalação.
func (s *Service) SetAgents(ctx context.Context, user User, a *AgentSettings) error {
	if err := Authorize(user, ManageAgents, OrgWide); err != nil {
		return err
	}
	detail := "padrão da instalação"
	if a != nil {
		catalog, err := s.agentCatalog(ctx)
		if err != nil {
			return err
		}
		if err := a.check(catalog); err != nil {
			return err
		}
		detail = fmt.Sprintf("homologados: %s; padrão: %s", strings.Join(a.Enabled, ", "), a.Default)
	}
	if err := s.store.SetAgentSettings(ctx, a); err != nil {
		return err
	}
	s.Audit(ctx, user, "agents.update", "", detail)
	return nil
}

// AgentHosts são os destinos de que os agentes precisam.
type AgentHosts struct {
	// Running são os de uso dos homologados.
	Running []string
	// Installing são os de instalação dos que estão sendo instalados agora.
	Installing []string
}

// AgentHosts devolve os destinos dos agentes homologados e os das instalações em curso.
func (s *Service) AgentHosts(ctx context.Context) (AgentHosts, error) {
	agents, err := s.Agents(ctx)
	if err != nil {
		return AgentHosts{}, err
	}
	var hosts AgentHosts
	for _, a := range agents {
		if a.Enabled {
			hosts.Running = append(hosts.Running, a.Hosts...)
		}
		if a.Build == AgentBuilding {
			hosts.Installing = append(hosts.Installing, a.InstallHosts...)
		}
	}
	return hosts, nil
}

// ErrSandboxOutdated recusa a sessão numa sandbox cujo agentd não separa agentes de
// mesmo comando: ela poderia rodar a produção no lugar da homologação.
var ErrSandboxOutdated = fmt.Errorf("%w: esta sandbox é de uma versão anterior da plataforma e não separa agentes com o mesmo comando; "+
	"crie uma sandbox nova e, se ela também for recusada, salve uma versão nova do blueprint", ErrConflict)

// AgentLaunch é o que uma sessão abre: a linha de comando e o agente dela. O
// agente vai junto porque a linha não o identifica: dois podem ter a mesma.
type AgentLaunch struct {
	Command string
	// Agent é o que o agentd precisa saber para rodar a instalação e o login dele.
	Agent *protocol.SessionAgent
	// Ambiguous diz que outro agente de mesmo comando pode estar na sandbox: um
	// agentd que não conhece Agent poderia rodar o outro, e a sessão precisa ser
	// recusada. O outro é um homologado ou um mais antigo que o escolhido, que pode
	// ter sido desligado depois de a sandbox nascer. Uma cópia mais nova que nunca
	// foi homologada não está em nenhuma.
	Ambiguous bool

	agent Agent
}

// sessionAgentCommand escolhe o comando de uma sessão. Sem escolha, vale o
// agente do blueprint ou, se ele não tiver um homologado, o padrão. As opções do
// blueprint valem para todo agente que tem o comando dele.
func (s *Service) sessionAgentCommand(ctx context.Context, bp Blueprint, agent string) (AgentLaunch, error) {
	settings, err := s.agentSettings(ctx)
	if err != nil {
		return AgentLaunch{}, err
	}
	catalog, err := s.agentCatalog(ctx)
	if err != nil {
		return AgentLaunch{}, err
	}
	fromBlueprint := agentsOfCommand(catalog, bp.SessionInit)
	agent = cmp.Or(agent, settings.blueprintAgent(fromBlueprint), settings.Default)
	i := slices.IndexFunc(catalog, func(a Agent) bool { return a.ID == agent })
	if i < 0 || !settings.enabled(catalog[i]) {
		return AgentLaunch{}, fmt.Errorf("%w: o agente %q não está homologado", ErrInvalidInput, agent)
	}
	chosen := catalog[i]
	command := chosen.Command
	if slices.ContainsFunc(fromBlueprint, func(a Agent) bool { return a.ID == agent }) {
		command = strings.TrimSpace(bp.SessionInit)
	}
	return AgentLaunch{
		Command: withBaseOptions(chosen, command), Agent: s.sessionAgent(catalog, chosen), agent: chosen,
		Ambiguous: slices.ContainsFunc(catalog, func(a Agent) bool {
			return a.ID != agent && a.Command == chosen.Command && (settings.enabled(a) || a.CreatedAt.Before(chosen.CreatedAt))
		}),
	}, nil
}

// sessionAgent descreve o agente ao agentd. A entrada de login roda com a
// instalação e a pasta do agente dela.
func (s *Service) sessionAgent(catalog []Agent, a Agent) *protocol.SessionAgent {
	if a.LoginOf != "" {
		a = catalogAgent(catalog, a.LoginOf)
	}
	run := protocol.SessionAgent{ID: a.ID, Base: a.Base, Installed: a.Custom && a.Image != ""}
	if a.StateEnv != "" {
		run.StateEnv, run.StateDir = a.StateEnv, s.stateDir(a)
	}
	return &run
}

// withBaseOptions acrescenta ao comando do agente o que o agente-base precisa para
// falar com a plataforma (ex.: um launcher do Claude Code repassa o Platform MCP).
func withBaseOptions(a Agent, command string) string {
	if options := adapterOf(a).LauncherOptions(); a.Custom && options != "" {
		return command + " " + options
	}
	return command
}

// withPrompt acrescenta a mensagem ao comando do agente a, no formato dele.
func withPrompt(a Agent, command, prompt string) string {
	switch a.Prompt {
	case PromptOption:
		return shell.WithMessage(command+" "+a.PromptFlag, prompt)
	case PromptNone:
		return command
	default:
		return shell.WithMessage(command, prompt)
	}
}
