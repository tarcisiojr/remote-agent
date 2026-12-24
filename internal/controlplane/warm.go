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
// clonada e preparada com a conta connectionID, e a liga se estiver desligada. A que nasceu
// com outra escolha de variáveis não serve: a preparação pode ter guardado uma no disco.
// Sem reserva, devolve ErrNotFound e a tarefa cria uma sandbox nova. Um erro com
// a sandbox preenchida é de uma reserva já pega, que quem chama descarta.
func (s *Service) ClaimWarm(ctx context.Context, owner User, pool, blueprint, connectionID, title string, own VariableChoice) (Sandbox, error) {
	limits, err := s.Limits(ctx)
	if err != nil {
		return Sandbox{}, err
	}
	sb, err := s.store.ClaimWarmSandbox(ctx, pool, blueprint, connectionID, limits.RunningPerUser)
	if err != nil {
		return Sandbox{}, err
	}
	if err := s.CheckReserve(ctx, sb); err != nil {
		return sb, err
	}
	if !sb.BornWith(own) {
		return sb, fmt.Errorf("%w: a reserva é de antes de mudar as variáveis que as tarefas recebem", ErrInvalidInput)
	}
	if sb.State != StateSuspended { // a suspensa é conferida ao ligar
		if err := s.checkLogins(ctx, sb); err != nil {
			return sb, err
		}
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
		resumed, err := s.Resume(ctx, owner, sb.ID)
		if err != nil {
			return sb, fmt.Errorf("ligando a sandbox da reserva: %w", err)
		}
		return resumed, nil
	}
	if sb.TeamID != "" {
		// Só agora as variáveis do time chegam a ela; a sessão da tarefa abre depois.
		s.refreshVariables(ctx, []Sandbox{sb}, nil)
	}
	return sb, nil
}
