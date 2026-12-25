package controlplane

import (
	"context"
	"errors"
	"time"
)

// platformUser assina na auditoria as ações que a própria plataforma toma.
var platformUser = User{ID: "platform", Name: "Plataforma", Role: RoleAdmin}

// SuspendIdle suspende as sandboxes rodando sem terminal conectado e sem
// atividade do agente há mais tempo do que a política de cada uma permite;
// devolve quantas suspendeu.
//
// Suspender encerra as sessões, então na dúvida nada acontece: sandboxes que o
// Relay não vê, ou um Relay fora do ar, são ignoradas.
func (s *Service) SuspendIdle(ctx context.Context) (int, error) {
	if s.live == nil {
		return 0, nil
	}
	policies, err := s.Policies(ctx)
	if err != nil {
		return 0, err
	}
	live, err := s.live.List(ctx)
	if err != nil {
		return 0, err
	}
	count := 0
	for _, l := range live {
		sb, err := s.store.GetSandbox(ctx, l.ID)
		if errors.Is(err, ErrNotFound) {
			continue
		}
		if err != nil {
			return count, err
		}
		p := policies(sb.TeamID)
		if sb.Locked() || sb.State != StateRunning || p.IdleSuspend.Value == 0 || !p.idle(sb, l, p.IdleSuspend, s.now()) {
			continue
		}
		if _, err := s.suspend(ctx, platformUser, sb.ID, "sandbox.suspend_idle", "", nil); err != nil {
			s.log.WarnContext(ctx, "suspensão por ociosidade falhou", "sandbox", sb.ID, "erro", err)
			continue
		}
		s.meter.Decision(DecisionSuspendIdle)
		count++
	}
	return count, nil
}

// idle informa se nada aconteceu na sandbox no tempo dado, e se ninguém mandou
// mantê-la ligada.
func (p Policy) idle(sb Sandbox, live LiveSandbox, after Setting, now time.Time) bool {
	last, awake := p.lastUse(sb, live, now)
	return awake == "" && !p.keptUntil(sb).After(now) && !last.After(now.Add(-time.Duration(after.Value)*time.Second))
}

// agentImagesEvery é o intervalo entre as tentativas de apagar as sobras de agentes.
const agentImagesEvery = time.Hour

// WatchIdle roda SuspendIdle a cada interval até ctx terminar, com o tempo que
// o administrador escolheu.
func (s *Service) WatchIdle(ctx context.Context, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	var pruned time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			_, err := s.SuspendIdle(ctx)
			s.routineDone(ctx, RoutineIdle, "verificação de ociosidade falhou", err)
			s.routineDone(ctx, RoutineRepoBases, "limpeza das bases de repositório falhou", s.PruneRepoBases(ctx))
			s.routineDone(ctx, RoutinePrints, "limpeza dos prints falhou", s.PrunePrints(ctx))
			// Cada tentativa lê o uso de todas as imagens, e uma sobra pode ficar presa meses.
			err = nil
			if now := s.now(); now.Sub(pruned) >= agentImagesEvery {
				if err = s.PruneAgentImages(ctx); err == nil {
					pruned = now
				}
			}
			s.routineDone(ctx, RoutineAgentImages, "limpeza das imagens de agentes falhou", err)
		}
	}
}

// Retire dá o próximo passo para liberar a sandbox de uma tarefa concluída.
func (s *Service) Retire(ctx context.Context, sb Sandbox, p Policy) error {
	if sb.State == StateSuspended {
		return s.reclaim(ctx, sb, p.deletionOf(sb, true))
	}
	if sb.State != StateRunning {
		return nil
	}
	live, ok, err := s.Live(ctx, sb.ID)
	if err != nil || !ok || !p.idle(sb, live, p.DoneSuspend, s.now()) {
		return err
	}
	if _, err = s.suspend(ctx, platformUser, sb.ID, "sandbox.suspend_done", "", nil); err == nil {
		s.meter.Decision(DecisionSuspendDone)
	}
	return err
}
