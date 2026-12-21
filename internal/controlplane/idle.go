package controlplane

import (
	"context"
	"errors"
	"time"
)

// platformUser assina na auditoria as ações que a própria plataforma toma.
var platformUser = User{ID: "platform", Name: "Plataforma", Role: RoleAdmin}

// SuspendIdle suspende as sandboxes rodando sem terminal conectado e sem
// atividade do agente há mais de timeout; devolve quantas suspendeu.
//
// Suspender encerra as sessões, então na dúvida nada acontece: sandboxes que o
// Relay não vê, ou um Relay fora do ar, são ignoradas.
func (s *Service) SuspendIdle(ctx context.Context, timeout time.Duration) (int, error) {
	if s.live == nil {
		return 0, nil
	}
	live, err := s.live.List(ctx)
	if err != nil {
		return 0, err
	}
	cutoff := s.now().Add(-timeout)
	count := 0
	for _, l := range live {
		sb, err := s.store.GetSandbox(ctx, l.ID)
		if errors.Is(err, ErrNotFound) {
			continue
		}
		if err != nil {
			return count, err
		}
		if sb.State != StateRunning || !idleSince(sb, l, cutoff) {
			continue
		}
		if _, err := s.suspend(ctx, platformUser, sb.ID, "sandbox.suspend_idle"); err != nil {
			s.log.Warn("suspensão por ociosidade falhou", "sandbox", sb.ID, "erro", err)
			continue
		}
		count++
	}
	return count, nil
}

// idleSince informa se nada aconteceu na sandbox depois de cutoff. UpdatedAt
// cobre a que acabou de ser criada ou retomada e ainda não tem sessões.
func idleSince(sb Sandbox, live LiveSandbox, cutoff time.Time) bool {
	if sb.UpdatedAt.After(cutoff) {
		return false
	}
	for _, session := range live.Sessions {
		if session.Attached > 0 || session.LastActivity.After(cutoff) {
			return false
		}
	}
	return true
}

// WatchIdle roda SuspendIdle a cada interval até ctx terminar, com o tempo que
// o administrador escolheu; 0 desliga.
func (s *Service) WatchIdle(ctx context.Context, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			limits, err := s.Limits(ctx)
			if err == nil && limits.IdleSuspend != 0 {
				_, err = s.SuspendIdle(ctx, time.Duration(limits.IdleSuspend)*time.Second)
			}
			if err != nil && ctx.Err() == nil {
				s.log.Warn("verificação de ociosidade falhou", "erro", err)
			}
			if err := s.PruneRepoBases(ctx); err != nil && ctx.Err() == nil {
				s.log.Warn("limpeza das bases de repositório falhou", "erro", err)
			}
			if err := s.PruneAgentImages(ctx); err != nil && ctx.Err() == nil {
				s.log.Warn("limpeza das imagens de agentes falhou", "erro", err)
			}
		}
	}
}

// Retire dá o próximo passo para liberar uma sandbox que já cumpriu o papel.
func (s *Service) Retire(ctx context.Context, sb Sandbox, limits Limits) error {
	keep := time.Duration(limits.DoneKeep) * time.Second
	if sb.State == StateSuspended && keep != 0 && s.now().Sub(sb.UpdatedAt) > keep {
		return s.Delete(ctx, platformUser, sb.ID)
	}
	if sb.State != StateRunning {
		return nil
	}
	live, ok, err := s.Live(ctx, sb.ID)
	if err != nil || !ok || !idleSince(sb, live, s.now().Add(-time.Duration(limits.DoneSuspend)*time.Second)) {
		return err
	}
	_, err = s.suspend(ctx, platformUser, sb.ID, "sandbox.suspend_done")
	return err
}
