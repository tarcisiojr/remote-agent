package controlplane

import (
	"context"
	"fmt"
)

// MaxWarm é o máximo de sandboxes de reserva por gatilho: cada uma conta no
// limite de sandboxes do dono e ocupa disco.
const MaxWarm = 2

// ChooseBlueprint diz qual blueprint uma sandbox nova do repositório usaria
// agora, para a reserva ser do mesmo.
func (s *Service) ChooseBlueprint(ctx context.Context, user User, requested, repoURL string) (string, error) {
	bp, err := s.blueprints.Choose(ctx, user, requested, repoURL)
	return bp.ID, err
}

// ClaimWarm entrega a uma tarefa uma sandbox da reserva do gatilho pool, já
// clonada e preparada com a conta connectionID, e a liga se estiver desligada.
// Sem reserva, devolve ErrNotFound e a tarefa cria uma sandbox nova.
func (s *Service) ClaimWarm(ctx context.Context, owner User, pool, blueprint, connectionID, title string) (Sandbox, error) {
	sb, err := s.store.ClaimWarmSandbox(ctx, pool, blueprint, connectionID)
	if err != nil {
		return Sandbox{}, err
	}
	s.Audit(ctx, owner, "sandbox.claim", sb.ID, "reserva="+pool)
	if title, err := cleanTitle(title); err == nil && title != "" {
		if err := s.store.SetSandboxTitle(ctx, sb.ID, title, false); err != nil {
			return sb, err
		}
		sb.Title = title
	}
	if sb.State == StateSuspended {
		// Ao ligar, o agentd traz o código novo do remoto (a reserva parou intocada).
		if sb, err = s.Resume(ctx, owner, sb.ID); err != nil {
			return sb, fmt.Errorf("ligando a sandbox da reserva: %w", err)
		}
	}
	return sb, nil
}
