package memstore

import (
	"cmp"
	"context"
	"slices"
	"time"

	cp "remote-agents/internal/controlplane"
)

// checkQuota confere se cabe mais uma sandbox da pessoa.
func (s *Store) checkQuota(ownerID string, quota cp.Quota) error {
	owned, on, warm := 0, 0, 0
	for _, sb := range s.sandboxes {
		if sb.OwnerID != ownerID {
			continue
		}
		owned++
		switch {
		case !sb.State.On():
		case sb.Pool != "":
			warm++
		default:
			on++
		}
	}
	return quota.Check(owned, on, warm)
}

// checkTeamQuota confere se cabe mais uma sandbox no time.
func (s *Store) checkTeamQuota(teamID string, quota cp.Quota) error {
	limit := s.budgets[teamID].running
	if limit == 0 {
		return nil
	}
	on, warm := 0, 0
	for _, sb := range s.sandboxes {
		switch {
		case sb.TeamID != teamID || !sb.State.On():
		case sb.Pool != "":
			warm++
		default:
			on++
		}
	}
	return quota.CheckTeam(s.teams[teamID].Name, limit, on, warm)
}

// ResumeSandbox confere as ligadas e retoma.
func (s *Store) ResumeSandbox(_ context.Context, id string, from cp.SandboxState, running int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if sb, ok := s.sandboxes[id]; ok {
		if err := s.checkQuota(sb.OwnerID, cp.Quota{Running: running}); err != nil {
			return err
		}
		if err := s.checkTeamQuota(sb.TeamID, cp.Quota{}); err != nil {
			return err
		}
	}
	return s.changeState(id, from, cp.StateResuming, "", s.sandboxes[id].LastError)
}

func (s *Store) changeState(id string, from, to cp.SandboxState, providerRef, lastError string) error {
	sb, ok := s.sandboxes[id]
	if !ok {
		return cp.ErrNotFound
	}
	if sb.State != from {
		return cp.StaleStateError(from)
	}
	before, now := sb, time.Now().UTC()
	sb.State, sb.LastError, sb.UpdatedAt = to, lastError, now
	sb.ProviderRef = cmp.Or(providerRef, sb.ProviderRef)
	switch to {
	case cp.StateSuspending:
		sb.KeepOnUntil, sb.KeepOnSince, sb.Work, sb.AgreedKeep = nil, nil, cp.WorkUnknown, 0
	case cp.StateSuspended:
		sb.SuspendedAt = &now
	case cp.StateResuming:
		sb.SuspendedAt, sb.Work, sb.AgreedKeep, sb.Retention = nil, "", 0, cp.Retention{}
	}
	s.setSandbox(sb)
	s.emit(cp.SandboxFacts(&before, &sb))
	return nil
}

// editSandbox muda uma sandbox que existe.
func (s *Store) editSandbox(id string, edit func(sb *cp.Sandbox) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	sb, ok := s.sandboxes[id]
	if !ok {
		return cp.ErrNotFound
	}
	if err := edit(&sb); err != nil {
		return err
	}
	s.setSandbox(sb)
	return nil
}

// PinSandbox fixa ou solta a sandbox.
func (s *Store) PinSandbox(_ context.Context, id string, pinned bool, limit int) error {
	return s.editSandbox(id, func(sb *cp.Sandbox) error {
		if !pinned {
			sb.Pinned, sb.AgreedKeep = false, 0
			return nil
		}
		others := 0
		for _, o := range s.sandboxes {
			if o.OwnerID == sb.OwnerID && o.Pinned && o.ID != id {
				others++
			}
		}
		if others >= limit {
			return cp.PinLimitError(limit)
		}
		if sb.State == cp.StateDeleting {
			return cp.ErrConflict
		}
		sb.Pinned, sb.AgreedKeep, sb.Retention = true, 0, cp.Retention{}
		return nil
	})
}

// SetSandboxKeepOn adia a suspensão por falta de uso.
func (s *Store) SetSandboxKeepOn(_ context.Context, id string, since time.Time, until *time.Time) error {
	return s.editSandbox(id, func(sb *cp.Sandbox) error {
		sb.KeepOnSince, sb.KeepOnUntil = &since, until
		return nil
	})
}

// SetSandboxSize troca o tamanho.
func (s *Store) SetSandboxSize(_ context.Context, id, size string) error {
	return s.editSandbox(id, func(sb *cp.Sandbox) error { sb.Size = size; return nil })
}

// SetSandboxDocker guarda se o ambiente dela tem Docker.
func (s *Store) SetSandboxDocker(_ context.Context, id string, docker bool) error {
	return s.editSandbox(id, func(sb *cp.Sandbox) error { sb.Docker = &docker; return nil })
}

// SetSandboxBrowser guarda se o ambiente dela tem o navegador.
func (s *Store) SetSandboxBrowser(_ context.Context, id string, browser bool) error {
	return s.editSandbox(id, func(sb *cp.Sandbox) error { sb.Browser = browser; return nil })
}

// SetSandboxWork guarda o que se sabe do trabalho não enviado.
func (s *Store) SetSandboxWork(_ context.Context, id string, work cp.WorkState) error {
	return s.editSandbox(id, func(sb *cp.Sandbox) error { sb.Work = work; return nil })
}

// SetSandboxAgreedKeep guarda o prazo que dispensa o aviso.
func (s *Store) SetSandboxAgreedKeep(_ context.Context, id string, from, to int64) error {
	return s.editSandbox(id, func(sb *cp.Sandbox) error {
		if sb.AgreedKeep == from && !sb.Pinned {
			sb.AgreedKeep = to
		}
		return nil
	})
}

// SetSandboxRetention marca a exclusão.
func (s *Store) SetSandboxRetention(_ context.Context, id string, r cp.Retention) error {
	return s.editSandbox(id, func(sb *cp.Sandbox) error {
		if sb.State != cp.StateSuspended {
			return cp.ErrConflict
		}
		before := sb.Retention
		sb.Retention = r
		s.emit(cp.ExpiringFacts(before, *sb))
		return nil
	})
}

// ExpireSandbox começa a exclusão da que ainda está como foi lida.
func (s *Store) ExpireSandbox(_ context.Context, id string, seen cp.Expiry) error {
	same := func(a, b *time.Time) bool { return a == nil && b == nil || a != nil && b != nil && a.Equal(*b) }
	return s.editSandbox(id, func(sb *cp.Sandbox) error {
		if sb.State != cp.StateSuspended || !same(sb.SuspendedAt, seen.SuspendedAt) || !same(sb.DeleteAt, seen.DeleteAt) || sb.Pinned && !seen.PinnedToo {
			return cp.ErrConflict
		}
		sb.State, sb.LastError, sb.UpdatedAt = cp.StateDeleting, "", time.Now().UTC()
		return nil
	})
}

// YieldReserve muda o estado da que ainda é reserva.
func (s *Store) YieldReserve(_ context.Context, id, pool string, from, to cp.SandboxState) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if sb, ok := s.sandboxes[id]; ok && (sb.Pool == "" || sb.Pool != pool) {
		return cp.ErrConflict
	}
	return s.changeState(id, from, to, "", "")
}

// WaitTask põe a tarefa à espera de uma vaga.
func (s *Store) WaitTask(_ context.Context, id string, w cp.Wait) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.tasks[id]
	if !ok {
		return cp.ErrNotFound
	}
	pending := w.Pending
	if t.Pending != "" && pending != "" {
		pending = "\n\n" + pending
	}
	now := time.Now().UTC()
	t.State, t.Detail, t.UpdatedAt = cp.TaskWaiting, w.Detail, now
	t.Pending += pending
	s.tasks[id] = t
	s.setTaskUsage(id, t.State)
	if _, ok := s.waiting[id]; !ok {
		s.waiting[id] = now
		s.emit(cp.SlotFacts(t, w.Reason))
	}
	return nil
}

// MarkBudgetTold registra o mês contado, se ele ainda não foi.
func (s *Store) MarkBudgetTold(_ context.Context, id string, month time.Time) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.tasks[id]
	if !ok || t.State != cp.TaskWaiting || t.BudgetTold != nil && !t.BudgetTold.Before(month) {
		return false, nil
	}
	t.BudgetTold = &month
	s.tasks[id] = t
	return true, nil
}

// SetWaitingDetail troca o que a tarefa espera.
func (s *Store) SetWaitingDetail(_ context.Context, id, from, to string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.tasks[id]
	if !ok || t.State != cp.TaskWaiting || t.Detail != from {
		return false, nil
	}
	t.Detail, t.UpdatedAt = to, time.Now().UTC()
	s.tasks[id] = t
	return true, nil
}

// WaitingTasks traz as tarefas que esperam, na ordem da fila.
func (s *Store) WaitingTasks(context.Context) ([]cp.Task, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []cp.Task{}
	for _, t := range s.tasks {
		if t.State == cp.TaskWaiting {
			out = append(out, t)
		}
	}
	slices.SortFunc(out, func(a, b cp.Task) int {
		return cmp.Or(s.waiting[a.ID].Compare(s.waiting[b.ID]), cmp.Compare(a.ID, b.ID))
	})
	return out, nil
}

// StartWaiting tira a tarefa da espera.
func (s *Store) StartWaiting(_ context.Context, id string) (cp.Task, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.tasks[id]
	if !ok || t.State != cp.TaskWaiting {
		return cp.Task{}, cp.ErrNotFound
	}
	t.State, t.Detail, t.UpdatedAt = cp.TaskStarting, "", time.Now().UTC()
	s.tasks[id] = t
	s.setTaskUsage(id, t.State)
	return t, nil
}
