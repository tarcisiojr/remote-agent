package images

import (
	"context"
	"time"

	cp "remote-agents/internal/controlplane"
)

// Watch cuida das imagens a cada interval, até ctx terminar.
func (s *Service) Watch(ctx context.Context, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		err := s.Maintain(ctx)
		if ctx.Err() != nil { // o desligamento não é falha
			return
		}
		s.Meter.Routine(cp.RoutineImages, err)
		if err != nil {
			s.Log.WarnContext(ctx, "rotina das imagens falhou", "erro", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
