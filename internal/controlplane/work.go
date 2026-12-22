package controlplane

import (
	"context"
	"errors"
	"time"

	"remote-agents/internal/protocol"
)

// workTimeout é quanto se espera a sandbox dizer o que não foi enviado, antes de
// suspendê-la mesmo assim.
const workTimeout = 20 * time.Second

// saveWork pergunta à sandbox, que ainda está ligada, se há trabalho que só ela
// tem, e guarda a resposta: suspensa, ela não responde. Se a tarefa dela já foi
// concluída, guarda também o prazo em vigor, o único que a apaga sem aviso: a que
// só é concluída depois recebe o aviso. Se algo falha, ou se a plataforma
// reinicia no meio, fica "não se sabe".
func (s *Service) saveWork(ctx context.Context, sb Sandbox) {
	if sb.Pool != "" {
		return // reserva: nenhum agente trabalhou nela
	}
	done, doneErr := s.doneSandboxes(ctx) // antes da pergunta: vale o que era ao suspender
	if err := s.store.SetSandboxWork(ctx, sb.ID, s.askWork(ctx, sb.ID)); err != nil {
		s.log.WarnContext(ctx, "não foi possível guardar o estado do trabalho", "sandbox", sb.ID, "erro", err)
	}
	p, err := s.PolicyFor(ctx, sb.TeamID)
	if err = errors.Join(doneErr, err); err == nil && done[sb.ID] {
		err = s.store.SetSandboxAgreedKeep(ctx, sb.ID, 0, p.DoneKeep.Value)
	}
	if err != nil {
		s.log.WarnContext(ctx, "não foi possível guardar o prazo da sandbox; ela só sairá com aviso", "sandbox", sb.ID, "erro", err)
	}
}

func (s *Service) askWork(ctx context.Context, sandboxID string) WorkState {
	ctx, cancel := context.WithTimeout(ctx, workTimeout)
	defer cancel()
	live, connected, err := s.Live(ctx, sandboxID)
	if err != nil || !connected || s.workspace == nil {
		return WorkUnknown
	}
	for _, session := range live.Sessions {
		if session.Busy {
			return WorkUnknown // o agente ainda pode escrever depois da resposta
		}
	}
	var changes protocol.Changes
	if err := s.workspace.Workspace(ctx, sandboxID, "", &changes); err != nil {
		s.log.WarnContext(ctx, "a sandbox não disse se há trabalho não enviado", "sandbox", sandboxID, "erro", err)
		return WorkUnknown
	}
	switch {
	case changes.Unsent == nil: // agentd antigo, ou o git não respondeu
		return WorkUnknown
	case *changes.Unsent != (protocol.Unsent{}):
		return WorkUnsent
	}
	return WorkClean
}
