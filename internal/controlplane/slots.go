package controlplane

import (
	"context"
	"errors"
	"fmt"
	"slices"
)

// Este arquivo cuida do limite de sandboxes ligadas ao mesmo tempo.

// OnSandbox é uma sandbox ligada, na recusa de ligar mais uma.
type OnSandbox struct {
	ID    string `json:"id"`
	Title string `json:"title,omitempty"`
}

// RunningLimitError é a recusa de ligar além do limite da pessoa. É um
// ErrConflict.
type RunningLimitError struct {
	Limit int
	// Sandboxes são as ligadas que quem pediu pode ver, para suspender uma.
	Sandboxes []OnSandbox
}

// Error não diz quais são: o texto também chega a agentes, e o título é escrito
// por outros.
func (e *RunningLimitError) Error() string {
	return fmt.Sprintf("o limite é de %d sandboxes ligadas ao mesmo tempo por pessoa; suspenda uma para continuar", e.Limit)
}

func (e *RunningLimitError) Unwrap() error { return ErrConflict }

// Check diz se cabe mais uma sandbox ligada para quem tem owned, com on ligadas
// e mais warm reservas ligadas. Os stores a chamam com a pessoa travada.
func (q Quota) Check(owned, on, warm int) error {
	if q.Reserve {
		on += warm + 1
	}
	if q.Owned > 0 && owned >= q.Owned {
		return &SandboxLimitError{q.Owned}
	}
	if q.Running > 0 && on >= q.Running {
		return &RunningLimitError{Limit: q.Running}
	}
	return nil
}

// PinLimitError é a recusa de fixar além do limite da pessoa.
func PinLimitError(limit int) error {
	if limit <= 0 {
		return fmt.Errorf("%w: o administrador não permite fixar sandboxes", ErrConflict)
	}
	return fmt.Errorf("%w: limite de %d sandboxes fixadas por pessoa; solte uma antes", ErrConflict, limit)
}

// quota é o que a pessoa pode ter. extra é quantas a mais cabem por um instante,
// na troca em que a anterior some no fim.
func (l Limits) quota(extra int) Quota {
	q := Quota{Owned: l.SandboxesPerUser + extra, Running: l.RunningPerUser}
	if q.Running > 0 {
		q.Running += extra
	}
	return q
}

// nameRunning completa a recusa com as ligadas do dono que quem pediu vê.
func (s *Service) nameRunning(ctx context.Context, user User, ownerID string, err error) error {
	var full *RunningLimitError
	if !errors.As(err, &full) {
		return err
	}
	list, listErr := s.store.ListSandboxes(ctx, OwnedBy(ownerID))
	if listErr != nil {
		s.log.WarnContext(ctx, "não foi possível listar as sandboxes ligadas", "erro", listErr)
		return err
	}
	named := &RunningLimitError{Limit: full.Limit}
	for _, sb := range list {
		if sb.State.On() && sb.Pool == "" && Can(user, ViewSandbox, sb.Resource()) {
			named.Sandboxes = append(named.Sandboxes, OnSandbox{sb.ID, sb.Title})
		}
	}
	return named
}

// HasSlot diz se a pessoa pode ligar mais uma sandbox agora. Quem decide é o
// banco, ao ligar: isto só evita a tentativa que não daria certo.
func (s *Service) HasSlot(ctx context.Context, ownerID string) (bool, error) {
	limits, err := s.Limits(ctx)
	if err != nil || limits.RunningPerUser == 0 {
		return err == nil, err
	}
	list, err := s.store.ListSandboxes(ctx, OwnedBy(ownerID))
	if err != nil {
		return false, err
	}
	on := 0
	for _, sb := range list {
		if sb.State.On() && sb.Pool == "" {
			on++
		}
	}
	return on < limits.RunningPerUser, nil
}

// YieldReserves suspende as reservas prontas do dono que, com as sandboxes dele,
// passam do limite de ligadas. A que ainda não conectou está clonando ou sendo
// preparada: ela é apagada, porque pela metade não serve a nenhuma tarefa. A que
// ainda está subindo cede na próxima rodada. As de teste cedem antes das outras, e são
// sempre apagadas: a rodada abre outra quando houver vaga.
func (s *Service) YieldReserves(ctx context.Context, ownerID string) error {
	limits, err := s.Limits(ctx)
	if err != nil || limits.RunningPerUser == 0 {
		return err
	}
	list, err := s.store.ListSandboxes(ctx, OwnedBy(ownerID))
	if err != nil {
		return err
	}
	slices.SortStableFunc(list, func(a, b Sandbox) int {
		if a.Trial() == b.Trial() {
			return 0
		} else if a.Trial() {
			return -1
		}
		return 1
	})
	over := -limits.RunningPerUser
	for _, sb := range list {
		if sb.State.On() {
			over++
		}
	}
	for _, sb := range list {
		if over <= 0 {
			break
		}
		if sb.Pool == "" || sb.State != StateRunning {
			continue
		}
		connected := false
		if !sb.Trial() {
			_, connected, err = s.Live(ctx, sb.ID)
		}
		if err == nil && connected {
			err = s.SuspendReserve(ctx, platformUser, sb)
		} else if err == nil {
			err = s.DeleteReserve(ctx, platformUser, sb)
		}
		if errors.Is(err, ErrConflict) || errors.Is(err, ErrNotFound) {
			continue // uma tarefa a pegou, ou ela já mudou, depois da lista
		}
		if err != nil {
			return err
		}
		over--
	}
	return nil
}

// SuspendReserve suspende a reserva; ErrConflict se uma tarefa a pegou depois de
// sb ser lida.
func (s *Service) SuspendReserve(ctx context.Context, user User, sb Sandbox) error {
	_, err := s.suspend(ctx, user, sb.ID, "sandbox.suspend", "", func(now Sandbox) error {
		return s.store.YieldReserve(ctx, sb.ID, sb.Pool, now.State, StateSuspending)
	})
	return err
}

// DeleteReserve apaga a reserva, com a mesma condição.
func (s *Service) DeleteReserve(ctx context.Context, user User, sb Sandbox) error {
	return s.remove(ctx, user, sb.ID, func(now Sandbox) error {
		return s.store.YieldReserve(ctx, sb.ID, sb.Pool, now.State, StateDeleting)
	})
}

// yieldReserves abre espaço para a que a pessoa acabou de ligar.
func (s *Service) yieldReserves(ctx context.Context, sb Sandbox) {
	if sb.Pool != "" {
		return
	}
	if err := s.YieldReserves(ctx, sb.OwnerID); err != nil {
		s.log.WarnContext(ctx, "as reservas não cederam a vaga", "dono", sb.OwnerID, "erro", err)
	}
}
