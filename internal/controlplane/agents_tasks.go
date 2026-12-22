package controlplane

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"remote-agents/internal/adapter"
	"remote-agents/internal/shell"
)

// TaskCommandRequest descreve o comando de uma tarefa autônoma.
type TaskCommandRequest struct {
	// Agent é o agente escolhido no gatilho; vazio, o padrão da sandbox.
	Agent          string
	PermissionMode string
	// Conversation é o id (UUID) da conversa da tarefa, e Resume diz se ela
	// continua em vez de começar.
	Conversation string
	Resume       bool
	Prompt       string
	// Fresh é a mensagem para um agente que não retoma conversas pelo id: ao
	// continuar, ele precisa saber de onde partir. Vazia, vale Prompt.
	Fresh string
}

// TaskCommand monta o comando que abre o agente de uma tarefa. O agente que
// guarda a conversa pelo id (e os launchers dele) recebe a conversa e o modo
// de permissão; os outros recebem só a mensagem, no formato de cada um.
func (s *Service) TaskCommand(ctx context.Context, sb Sandbox, req TaskCommandRequest) (AgentLaunch, error) {
	launch, err := s.agentCommand(ctx, sb, req.Agent)
	if err != nil {
		return AgentLaunch{}, err
	}
	a := launch.agent
	if ad := adapterOf(a); ad.Conversations() {
		launch.Command = shell.WithMessage(launch.Command+" "+ad.TaskOptions(req.PermissionMode, req.Conversation, req.Resume), req.Prompt)
		return launch, nil
	}
	if a.Prompt == PromptNone {
		return AgentLaunch{}, fmt.Errorf("%w: o agente %q não recebe instruções e não executa tarefas", ErrInvalidInput, a.Name)
	}
	prompt := req.Prompt
	if req.Resume && req.Fresh != "" {
		prompt = req.Fresh
	}
	launch.Command = withPrompt(a, launch.Command, prompt)
	return launch, nil
}

// checkSessionAgent confere o agente de uma sessão que o próprio agente abre:
// homologado e não a entrada de login, que espera a pessoa no terminal. O erro
// lista os homologados, para o agente escolher de novo.
func (s *Service) checkSessionAgent(ctx context.Context, id string) error {
	if id == "" {
		return nil
	}
	agents, err := s.Agents(ctx)
	if err != nil {
		return err
	}
	var enabled []string
	for _, a := range agents {
		if a.Enabled && a.LoginOf == "" {
			enabled = append(enabled, a.ID)
		}
	}
	if !slices.Contains(enabled, id) {
		return fmt.Errorf("%w: o agente %q não está homologado; use um destes: %s", ErrInvalidInput, id, strings.Join(enabled, ", "))
	}
	return nil
}

// CheckTaskAgent confere o agente escolhido para as tarefas de um gatilho:
// homologado e capaz de receber a instrução. Vazio vale o padrão da sandbox.
func (s *Service) CheckTaskAgent(ctx context.Context, id string) error {
	if id == "" {
		return nil
	}
	agents, err := s.Agents(ctx)
	if err != nil {
		return err
	}
	a := catalogAgent(agents, id)
	switch {
	case a.ID == "" || !a.Enabled || a.LoginOf != "":
		return fmt.Errorf("%w: o agente %q não está homologado", ErrInvalidInput, id)
	case a.Prompt == PromptNone && !adapterOf(a).Conversations():
		return fmt.Errorf("%w: o agente %q não recebe instruções e não executa tarefas", ErrInvalidInput, a.Name)
	}
	return nil
}

// ContinueCommand abre o agente da sandbox na conversa mais recente da pasta,
// com a mensagem. O agente que não sabe continuar recebe a mensagem numa
// conversa nova.
func (s *Service) ContinueCommand(ctx context.Context, sb Sandbox, prompt string) (AgentLaunch, error) {
	launch, err := s.AgentCommand(ctx, sb)
	if err != nil {
		return AgentLaunch{}, err
	}
	if continued, ok := adapter.Of(launch.Command).ContinueLatest(launch.Command); ok {
		launch.Command = shell.WithMessage(continued, prompt)
	} else {
		launch.Command = withPrompt(launch.agent, launch.Command, prompt)
	}
	return launch, nil
}
