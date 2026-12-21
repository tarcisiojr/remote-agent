package controlplane

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"remote-agents/internal/claudecode"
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

// TaskCommand monta o comando que abre o agente de uma tarefa. O Claude Code,
// e os launchers dele, guardam a conversa pelo id e recebem o modo de
// permissão; os outros agentes recebem só a mensagem, no formato de cada um.
func (s *Service) TaskCommand(ctx context.Context, sb Sandbox, req TaskCommandRequest) (string, error) {
	command, err := s.agentCommand(ctx, sb, req.Agent)
	if err != nil {
		return "", err
	}
	catalog, err := s.agentCatalog(ctx)
	if err != nil {
		return "", err
	}
	a, _ := agentOfCommand(catalog, command)
	if claudeFamily(a) {
		conversation := claudecode.NewConversation(req.Conversation)
		if req.Resume {
			conversation = claudecode.Resume(req.Conversation)
		}
		return claudecode.WithPrompt(command+" "+claudecode.Options(req.PermissionMode, conversation), req.Prompt), nil
	}
	if a.Prompt == PromptNone {
		return "", fmt.Errorf("%w: o agente %q não recebe instruções e não executa tarefas", ErrInvalidInput, a.Name)
	}
	prompt := req.Prompt
	if req.Resume && req.Fresh != "" {
		prompt = req.Fresh
	}
	return withPrompt(a, command, prompt), nil
}

// claudeFamily diz se o agente é o Claude Code ou um launcher dele.
func claudeFamily(a Agent) bool {
	return a.ID == builtinAgents[0].ID || a.Custom && a.Base == builtinAgents[0].ID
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
	case a.Prompt == PromptNone && !claudeFamily(a):
		return fmt.Errorf("%w: o agente %q não recebe instruções e não executa tarefas", ErrInvalidInput, a.Name)
	}
	return nil
}
