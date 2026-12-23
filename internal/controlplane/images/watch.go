package images

import (
	"context"
	"errors"
	"time"

	cp "remote-agents/internal/controlplane"
)

// Watch cuida das assinaturas, das versões que esperam e das exceções a cada interval,
// até ctx terminar.
func (s *Service) Watch(ctx context.Context, interval time.Duration) {
	s.every(ctx, interval, nil, cp.RoutineImages, func(ctx context.Context) error {
		return errors.Join(s.Maintain(ctx), s.ExpireExceptions(ctx), s.Settle(ctx))
	})
}

// WatchScans mantém a base de falhas e verifica as imagens, até ctx terminar. Fica à
// parte de Watch porque um download ou uma verificação demora minutos.
func (s *Service) WatchScans(ctx context.Context, interval time.Duration) {
	s.every(ctx, interval, s.woken, cp.RoutineImageScans, func(ctx context.Context) error {
		return errors.Join(s.UpdateDB(ctx), s.ScanDue(ctx), s.Settle(ctx))
	})
}

func (s *Service) every(ctx context.Context, interval time.Duration, woken <-chan struct{}, name string, run func(context.Context) error) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		err := run(ctx)
		if ctx.Err() != nil { // o desligamento não é falha
			return
		}
		s.Meter.Routine(name, err)
		if err != nil {
			s.Log.WarnContext(ctx, "rotina das imagens falhou", "rotina", name, "erro", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-woken:
		}
	}
}

// WatchCleanup religa o registry que uma queda deixou parado, relata e apaga as imagens
// sem uso e recupera o disco, até ctx terminar.
func (s *Service) WatchCleanup(ctx context.Context, interval time.Duration) {
	s.every(ctx, interval, s.cleanWoken, cp.RoutineImageCleanup, s.Clean)
}

// wake adianta a próxima rodada de WatchScans.
func (s *Service) wake() { signal(s.woken) }

func signal(c chan struct{}) {
	select {
	case c <- struct{}{}:
	default: // já há uma pedida
	}
}
