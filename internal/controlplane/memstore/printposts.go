package memstore

import (
	"context"
	"slices"
	"time"

	cp "remote-agents/internal/controlplane"
)

// SetTriggerPrints liga, muda ou desliga a publicação de prints pelo agente.
func (s *Store) SetTriggerPrints(_ context.Context, id string, p *cp.TriggerPrints) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.triggers[id]
	if !ok {
		return cp.ErrNotFound
	}
	t.Prints = p
	s.triggers[id] = t
	return nil
}

// AddPrintPost reserva a publicação de um print num MR.
func (s *Store) AddPrintPost(_ context.Context, p cp.PrintPost, limit int, stale time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.sandboxes[p.SandboxID]; !ok {
		return cp.ErrNotFound
	}
	byAgent := 0
	for _, o := range s.printPosts {
		if o.SandboxID != p.SandboxID || o.URL != p.URL {
			continue
		}
		if o.PrintID == p.PrintID && (o.PublishedAt != nil || o.CreatedAt.After(stale)) {
			return cp.ErrPrintPosted
		}
		if o.ByAgent {
			byAgent++
		}
	}
	if p.ByAgent && byAgent >= limit {
		return cp.ErrPrintPostLimit
	}
	s.printPosts = append(s.printPosts, p)
	return nil
}

// FinishPrintPost registra que o print saiu.
func (s *Store) FinishPrintPost(_ context.Context, id string, at time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.IndexFunc(s.printPosts, func(p cp.PrintPost) bool { return p.ID == id })
	if i < 0 {
		return cp.ErrNotFound
	}
	s.printPosts[i].PublishedAt = &at
	return nil
}

// DropPrintPost desfaz a reserva do que não saiu.
func (s *Store) DropPrintPost(_ context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.printPosts = slices.DeleteFunc(s.printPosts, func(p cp.PrintPost) bool { return p.ID == id && p.PublishedAt == nil })
	return nil
}

// PrintPosts traz o que saiu da sandbox, do mais novo para o mais antigo.
func (s *Store) PrintPosts(_ context.Context, sandboxID string) ([]cp.PrintPost, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []cp.PrintPost{}
	for _, p := range s.printPosts {
		if p.SandboxID == sandboxID && p.PublishedAt != nil {
			out = append(out, p)
		}
	}
	slices.SortStableFunc(out, func(a, b cp.PrintPost) int { return b.PublishedAt.Compare(*a.PublishedAt) })
	return out, nil
}
