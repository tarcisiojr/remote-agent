package controlplane

import (
	"cmp"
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
	// OwnerName é de quem ela é; ausente, de quem pediu.
	OwnerName string `json:"ownerName,omitempty"`
}

// OnCount escreve quantas sandboxes ligadas: "1 sandbox ligada".
func OnCount(n int) string {
	if n == 1 {
		return "1 sandbox ligada"
	}
	return fmt.Sprintf("%d sandboxes ligadas", n)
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
	return fmt.Sprintf("o limite é de %s ao mesmo tempo por pessoa; suspenda uma para continuar", OnCount(e.Limit))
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
	q := Quota{Owned: l.SandboxesPerUser + extra, Running: l.RunningPerUser, Extra: extra}
	if q.Running > 0 {
		q.Running += extra
	}
	return q
}

// nameRunning completa a recusa: no limite da pessoa, com as ligadas do dono que quem
// pediu vê; na quota do time, com as do time que ele pode suspender.
func (s *Service) nameRunning(ctx context.Context, user User, ownerID, teamID string, err error) error {
	var team *TeamRunningLimitError
	if errors.As(err, &team) {
		list, listErr := s.store.ListSandboxes(ctx, sharedWith(teamID))
		if listErr != nil {
			s.log.WarnContext(ctx, "não foi possível listar as sandboxes ligadas do time", "erro", listErr)
			return err
		}
		return &TeamRunningLimitError{TeamName: team.TeamName, Limit: team.Limit, Sandboxes: s.occupying(ctx, list, user, SuspendSandbox)}
	}
	var full *RunningLimitError
	if !errors.As(err, &full) {
		return err
	}
	list, listErr := s.store.ListSandboxes(ctx, OwnedBy(ownerID))
	if listErr != nil {
		s.log.WarnContext(ctx, "não foi possível listar as sandboxes ligadas", "erro", listErr)
		return err
	}
	return &RunningLimitError{Limit: full.Limit, Sandboxes: s.occupying(ctx, list, user, ViewSandbox)}
}

// occupying são as que ocupam vaga e em que a pessoa pode fazer a ação: as dela vêm
// antes, e as outras dizem de quem são, para ninguém parar o trabalho alheio sem saber.
func (s *Service) occupying(ctx context.Context, list []Sandbox, user User, action Action) []OnSandbox {
	var mine, others []OnSandbox
	names := s.OwnerNames(ctx)
	for _, sb := range list {
		switch {
		case !sb.State.On() || sb.Pool != "" || !Can(user, action, sb.Resource()):
		case sb.OwnerID == user.ID:
			mine = append(mine, OnSandbox{ID: sb.ID, Title: sb.Title})
		default:
			others = append(others, OnSandbox{ID: sb.ID, Title: sb.Title, OwnerName: cmp.Or(names(sb.OwnerID), "outra pessoa")})
		}
	}
	return append(mine, others...)
}

// YieldReserves suspende as reservas prontas do dono que, com as sandboxes dele,
// passam do limite de ligadas. A que ainda não conectou está clonando ou sendo
// preparada: ela é apagada, porque pela metade não serve a nenhuma tarefa. A que
// ainda está subindo cede na próxima rodada. As de teste e as de revisor cedem antes das
// outras, e são sempre apagadas: quem as abriu abre outra quando houver vaga.
func (s *Service) YieldReserves(ctx context.Context, ownerID string) error {
	limits, err := s.Limits(ctx)
	if err != nil || limits.RunningPerUser == 0 {
		return err
	}
	list, err := s.store.ListSandboxes(ctx, OwnedBy(ownerID))
	if err != nil {
		return err
	}
	return s.yieldOver(ctx, list, limits.RunningPerUser)
}

// yieldOver cede as reservas prontas de list até sobrarem limit ligadas.
func (s *Service) yieldOver(ctx context.Context, list []Sandbox, limit int) error {
	slices.SortStableFunc(list, func(a, b Sandbox) int {
		if a.Locked() == b.Locked() {
			return 0
		} else if a.Locked() {
			return -1
		}
		return 1
	})
	over := -limit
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
		var err error
		connected := false
		if !sb.Locked() {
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

// yieldReserves abre espaço, na pessoa e no time, para a que ela acabou de ligar.
func (s *Service) yieldReserves(ctx context.Context, sb Sandbox) {
	if sb.Pool != "" {
		return
	}
	if err := s.YieldReserves(ctx, sb.OwnerID); err != nil {
		s.log.WarnContext(ctx, "as reservas não cederam a vaga", "dono", sb.OwnerID, "erro", err)
	}
	if err := s.YieldTeamReserves(ctx, sb.TeamID); err != nil {
		s.log.WarnContext(ctx, "as reservas do time não cederam a vaga", "time", sb.TeamID, "erro", err)
	}
}
