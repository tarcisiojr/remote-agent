package controlplane

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"remote-agents/internal/claudecode"
)

// Agent é um client de agente que a plataforma sabe operar. O agente é
// escolhido na sessão: o blueprint define só o ambiente e, se quiser, o padrão.
type Agent struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Command é o executável, que já está na imagem base.
	Command string `json:"command"`
	// Hosts são os destinos da internet de que ele precisa; entram na
	// allowlist enquanto ele estiver homologado.
	Hosts []string `json:"hosts"`
	// Enabled diz se o administrador o homologou; Default, se é o das sessões
	// abertas sem escolha.
	Enabled bool `json:"enabled"`
	Default bool `json:"default"`
}

// builtinAgents são os clients que a plataforma sabe instalar e configurar.
// Um novo entra aqui, na imagem base e no agentd.
var builtinAgents = []Agent{
	{ID: "claude", Name: "Claude Code", Command: "claude", Hosts: []string{".anthropic.com", ".claude.ai", ".claude.com"}},
	{ID: "opencode", Name: "OpenCode", Command: "opencode", Hosts: []string{"opencode.ai", ".opencode.ai"}},
}

// AgentSettings são os agentes que o administrador homologou.
type AgentSettings struct {
	Enabled []string `json:"enabled"`
	Default string   `json:"default"`
}

// DefaultAgentSettings homologa todos, com o Claude Code como padrão.
func DefaultAgentSettings() AgentSettings {
	ids := make([]string, len(builtinAgents))
	for i, a := range builtinAgents {
		ids[i] = a.ID
	}
	return AgentSettings{Enabled: ids, Default: builtinAgents[0].ID}
}

func builtinAgent(id string) (Agent, bool) {
	i := slices.IndexFunc(builtinAgents, func(a Agent) bool { return a.ID == id })
	if i < 0 {
		return Agent{}, false
	}
	return builtinAgents[i], true
}

// KnownAgentCommand diz se o comando é exatamente o de um agente que a
// plataforma conhece, sem opções. O comando é digitado num shell: aceitar
// "claude && bash" abriria esse shell para quem abrisse a sessão.
func KnownAgentCommand(command string) bool {
	return slices.ContainsFunc(builtinAgents, func(a Agent) bool { return a.Command == command })
}

// agentOfCommand diz de qual agente é um comando já aceito (o de um blueprint).
func agentOfCommand(command string) (Agent, bool) {
	fields := strings.Fields(command)
	if len(fields) == 0 {
		return Agent{}, false
	}
	i := slices.IndexFunc(builtinAgents, func(a Agent) bool { return a.Command == fields[0] })
	if i < 0 {
		return Agent{}, false
	}
	return builtinAgents[i], true
}

func (a AgentSettings) check() error {
	if len(a.Enabled) == 0 {
		return fmt.Errorf("%w: homologue ao menos um agente", ErrInvalidInput)
	}
	for i, id := range a.Enabled {
		if _, ok := builtinAgent(id); !ok {
			return fmt.Errorf("%w: a plataforma não conhece o agente %q", ErrInvalidInput, id)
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

// Agents lista os agentes que a plataforma conhece, com os homologados marcados.
func (s *Service) Agents(ctx context.Context) ([]Agent, error) {
	settings, err := s.agentSettings(ctx)
	if err != nil {
		return nil, err
	}
	agents := slices.Clone(builtinAgents)
	for i := range agents {
		agents[i].Enabled = slices.Contains(settings.Enabled, agents[i].ID)
		agents[i].Default = agents[i].ID == settings.Default
	}
	return agents, nil
}

// SetAgents muda os agentes homologados; nil volta aos da instalação.
func (s *Service) SetAgents(ctx context.Context, user User, a *AgentSettings) error {
	if !user.IsAdmin() {
		return ErrForbidden
	}
	detail := "padrão da instalação"
	if a != nil {
		if err := a.check(); err != nil {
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

// AgentHosts são os destinos de que os agentes homologados precisam.
func (s *Service) AgentHosts(ctx context.Context) ([]string, error) {
	agents, err := s.Agents(ctx)
	if err != nil {
		return nil, err
	}
	var hosts []string
	for _, a := range agents {
		if a.Enabled {
			hosts = append(hosts, a.Hosts...)
		}
	}
	return hosts, nil
}

// sessionAgentCommand escolhe o comando de uma sessão. Sem escolha, vale o
// agente do blueprint ou, se ele não tiver um homologado, o padrão. Escolhido o agente do
// próprio blueprint, ficam as opções dele.
func (s *Service) sessionAgentCommand(ctx context.Context, bp Blueprint, agent string) (string, error) {
	settings, err := s.agentSettings(ctx)
	if err != nil {
		return "", err
	}
	fromBlueprint, hasBlueprintAgent := agentOfCommand(bp.SessionInit)
	if agent == "" && hasBlueprintAgent && slices.Contains(settings.Enabled, fromBlueprint.ID) {
		agent = fromBlueprint.ID
	}
	if agent == "" {
		agent = settings.Default
	}
	chosen, ok := builtinAgent(agent)
	if !ok || !slices.Contains(settings.Enabled, agent) {
		return "", fmt.Errorf("%w: o agente %q não está homologado", ErrInvalidInput, agent)
	}
	if hasBlueprintAgent && fromBlueprint.ID == chosen.ID {
		return strings.TrimSpace(bp.SessionInit), nil
	}
	return chosen.Command, nil
}

// WithAgentPrompt acrescenta a primeira mensagem no formato do agente: o Claude
// Code a recebe como argumento; o OpenCode, por --prompt (o argumento dele é a
// pasta do projeto).
func WithAgentPrompt(command, prompt string) string {
	if a, ok := agentOfCommand(command); ok && a.ID == "opencode" {
		return claudecode.WithPrompt(command+" --prompt", prompt)
	}
	return claudecode.WithPrompt(command, prompt)
}
