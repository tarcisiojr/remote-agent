package controlplane

import (
	"context"
	"errors"
	"fmt"
	"time"
)

const (
	// usageKeepDays é por quantos dias o uso fica guardado: dá para comparar um mês
	// com o mesmo mês do ano anterior.
	usageKeepDays = 400
	// usagePurgeBatch é quantos registros de cada tipo saem por rodada.
	usagePurgeBatch = 5000
)

// StartUsage acerta o uso com o que aconteceu enquanto a plataforma esteve fora do
// ar. Chame ao subir, antes de Reconcile e de WatchLost, que mudam as sandboxes.
func (s *Service) StartUsage(ctx context.Context) error {
	last, err := s.store.StartUsage(ctx)
	if err != nil {
		return fmt.Errorf("reparando o uso: %w", err)
	}
	s.lastBeat = last
	list, err := s.store.ListSandboxes(ctx, Everything)
	if err != nil {
		return err
	}
	var errs []error
	for _, sb := range list {
		// A de um backup restaurado volta como suspending, e pode estar ligada.
		if sb.State != StateRunning && sb.State != StateSuspending || sb.CPUs != 0 || sb.MemoryMB != 0 {
			continue
		}
		bp, err := s.blueprints.ByID(ctx, sb.Blueprint)
		if err != nil {
			continue // sem o blueprint, não se sabe quanto ela reserva
		}
		res, err := s.resourcesFor(ctx, sb, bp)
		if err == nil {
			err = s.store.SetSandboxResources(ctx, sb.ID, res.CPUs, res.MemoryMB)
		}
		if err != nil && !errors.Is(err, ErrNotFound) {
			errs = append(errs, fmt.Errorf("recursos de %s: %w", sb.ID, err))
		}
	}
	return errors.Join(errs...)
}

// WatchUsage registra a cada interval que a plataforma está no ar e apaga o uso
// antigo, até ctx terminar.
func (s *Service) WatchUsage(ctx context.Context, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		err := errors.Join(s.store.BeatUsage(ctx), s.store.PurgeUsage(ctx, s.now().AddDate(0, 0, -usageKeepDays), usagePurgeBatch))
		s.routineDone(ctx, RoutineUsage, "registro do uso falhou", err)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// reserveResources guarda quanto a sandbox vai reservar, antes de ligar. A falha
// não a impede de ligar: o uso fica com o que se sabia.
func (s *Service) reserveResources(ctx context.Context, id string, cpus, memoryMB int) {
	if err := s.store.SetSandboxResources(ctx, id, cpus, memoryMB); err != nil {
		s.log.WarnContext(ctx, "recursos da sandbox não registrados no uso", "sandbox", id, "erro", err)
	}
}

// endAtLastBeat termina o trecho da sandbox que caiu junto com a plataforma: dali
// em diante ninguém viu se ela estava ligada.
func (s *Service) endAtLastBeat(ctx context.Context, sb Sandbox, outage bool) error {
	if !outage || s.lastBeat.IsZero() {
		return nil
	}
	return s.store.EndRun(ctx, sb.ID, s.lastBeat)
}
