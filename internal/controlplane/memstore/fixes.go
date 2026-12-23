package memstore

import (
	"cmp"
	"context"
	"encoding/json"
	"slices"
	"time"

	cp "remote-agents/internal/controlplane"
)

// SetTriggerFix liga, muda ou desliga a correção do CI do gatilho.
func (s *Store) SetTriggerFix(_ context.Context, id string, f *cp.TriggerFix) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.triggers[id]
	if !ok {
		return cp.ErrNotFound
	}
	t.Fix = f
	s.triggers[id] = t
	return nil
}

// PutFix grava o acompanhamento se ninguém o mudou desde que foi lido.
func (s *Store) PutFix(_ context.Context, f cp.ChangeFix) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	old, ok := s.fixes[f.ID]
	now := time.Now().UTC()
	switch {
	case f.Version == 0:
		if _, ok := s.tasks[f.TaskID]; !ok {
			return 0, cp.ErrNotFound
		}
		for _, other := range s.fixes {
			if other.ID == f.ID || other.TaskID == f.TaskID && other.IID == f.IID {
				return 0, cp.ErrConflict
			}
		}
		f.CreatedAt = now
	case !ok:
		return 0, cp.ErrNotFound
	case old.Version != f.Version:
		return 0, cp.ErrConflict
	default:
		f.CreatedAt, f.TaskID, f.IID, f.Branch = old.CreatedAt, old.TaskID, old.IID, old.Branch
	}
	f.Version, f.UpdatedAt = f.Version+1, now
	s.fixes[f.ID] = copyFix(f)
	return f.Version, nil
}

// copyFix não deixa quem leu mudar o que está guardado, como num banco.
func copyFix(f cp.ChangeFix) cp.ChangeFix {
	data, _ := json.Marshal(f.FixData) // só textos, números e datas: não falha
	f.FixData = cp.FixData{}
	_ = json.Unmarshal(data, &f.FixData)
	return f
}

func (s *Store) listFixes(match func(cp.ChangeFix) bool, order func(a, b cp.ChangeFix) int) []cp.ChangeFix {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []cp.ChangeFix{}
	for _, f := range s.fixes {
		if match(f) {
			out = append(out, copyFix(f))
		}
	}
	slices.SortFunc(out, order)
	return out
}

func olderFix(a, b cp.ChangeFix) int {
	return cmp.Or(a.CreatedAt.Compare(b.CreatedAt), cmp.Compare(a.ID, b.ID))
}

// GetFix devolve um acompanhamento.
func (s *Store) GetFix(_ context.Context, id string) (cp.ChangeFix, error) {
	list := s.listFixes(func(f cp.ChangeFix) bool { return f.ID == id }, olderFix)
	if len(list) == 0 {
		return cp.ChangeFix{}, cp.ErrNotFound
	}
	return list[0], nil
}

// DueFixes traz os que passaram da hora de olhar.
func (s *Store) DueFixes(_ context.Context, now time.Time, limit int) ([]cp.ChangeFix, error) {
	list := s.listFixes(func(f cp.ChangeFix) bool { return f.CheckAt != nil && !f.CheckAt.After(now) }, func(a, b cp.ChangeFix) int {
		return cmp.Or(a.CheckAt.Compare(*b.CheckAt), cmp.Compare(a.ID, b.ID))
	})
	return list[:min(len(list), limit)], nil
}

// WakeFixes adianta a hora dos abertos no branch.
func (s *Store) WakeFixes(_ context.Context, triggerID, branch string, at time.Time) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	woken := 0
	for id, f := range s.fixes {
		if s.tasks[f.TaskID].TriggerID != triggerID || f.Branch != branch || f.State != cp.FixWatching && f.State != cp.FixWorking {
			continue
		}
		if f.CheckAt == nil || at.Before(*f.CheckAt) {
			f.CheckAt = &at
			s.fixes[id] = f
		}
		woken++
	}
	return woken, nil
}

// HeldFixes traz os que esperam lugar.
func (s *Store) HeldFixes(context.Context) ([]cp.HeldFix, error) {
	list := s.listFixes(func(f cp.ChangeFix) bool { return f.State == cp.FixWatching && f.Waits != "" }, olderFix)
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]cp.HeldFix, 0, len(list))
	for _, f := range list {
		out = append(out, cp.HeldFix{ChangeFix: f, TriggerID: s.tasks[f.TaskID].TriggerID, Title: s.tasks[f.TaskID].Title})
	}
	return out, nil
}

// SendingFixes traz os que ficaram com o aviso a caminho.
func (s *Store) SendingFixes(context.Context) ([]cp.ChangeFix, error) {
	return s.listFixes(func(f cp.ChangeFix) bool { return f.State == cp.FixSending }, olderFix), nil
}

// TaskFixes traz os das tarefas.
func (s *Store) TaskFixes(_ context.Context, taskIDs []string) ([]cp.ChangeFix, error) {
	return s.listFixes(func(f cp.ChangeFix) bool { return slices.Contains(taskIDs, f.TaskID) }, func(a, b cp.ChangeFix) int {
		return cmp.Or(b.CreatedAt.Compare(a.CreatedAt), cmp.Compare(a.ID, b.ID))
	}), nil
}
