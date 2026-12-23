package network

import (
	"context"
	"errors"
	"fmt"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/notify"
)

// noticeAhead é a antecedência do aviso de que uma liberação vai vencer.
const noticeAhead = 7 * 24 * time.Hour

// Watch cuida dos prazos a cada interval, até ctx terminar.
func (s *Service) Watch(ctx context.Context, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		err := s.Maintain(ctx)
		if ctx.Err() != nil { // o desligamento não é falha
			return
		}
		if s.Meter != nil {
			s.Meter.Routine(cp.RoutineNetwork, err)
		}
		if err != nil {
			s.log.WarnContext(ctx, "rotina da rede falhou", "erro", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// Maintain vence pedidos e liberações e avisa o que está para vencer. Uma liberação para de
// valer sozinha na hora: aqui ela só é registrada e apagada.
func (s *Service) Maintain(ctx context.Context) error {
	return errors.Join(s.answerCovered(ctx, platform), s.expireRequests(ctx), s.expireGrants(ctx), s.noticeGrants(ctx))
}

func (s *Service) expireRequests(ctx context.Context) error {
	now := s.now().UTC()
	expired, err := s.store.SweepNetworkRequests(ctx, now, now.Add(-requestKept))
	for _, q := range expired {
		s.notify(q.RequestedBy, fmt.Sprintf("O pedido de %s venceu sem resposta. Se ainda precisa, peça de novo.", q.Host))
	}
	return err
}

func (s *Service) expireGrants(ctx context.Context) error {
	over, err := s.store.SweepNetworkGrants(ctx, s.now().UTC())
	if err != nil || len(over) == 0 {
		return err
	}
	names, err := s.blueprintNames(ctx)
	for _, g := range over {
		s.audit.Audit(ctx, platform, "network.grant_expire", g.Host, "blueprint "+names.of(g.BlueprintID))
	}
	return err
}

func (s *Service) noticeGrants(ctx context.Context) error {
	list, err := s.store.NetworkGrants(ctx, "")
	if err != nil {
		return err
	}
	now := s.now()
	var names blueprintNames
	for _, g := range list {
		// Uma liberação curta não é avisada logo ao nascer.
		ahead := min(noticeAhead, g.ExpiresAt.Sub(g.CreatedAt)/2)
		if g.Noticed || g.ExpiresAt.IsZero() || !g.Active(now) || now.Before(g.ExpiresAt.Add(-ahead)) {
			continue
		}
		if names == nil {
			if names, err = s.blueprintNames(ctx); err != nil {
				return err
			}
		}
		// Marcar vem antes de avisar: com dois control planes, só um avisa.
		first, err := s.store.NoticeNetworkGrant(ctx, g.BlueprintID, g.Host)
		if err != nil {
			return err
		}
		if !first {
			continue
		}
		text := fmt.Sprintf("O acesso a %s no blueprint %s vence em %s.", g.Host, notify.Plain(names.of(g.BlueprintID)), g.ExpiresAt.Format(dateFormat))
		s.notify(g.RequestedBy, text)
		s.notifyManagers(ctx, text, g.RequestedBy)
	}
	return nil
}
