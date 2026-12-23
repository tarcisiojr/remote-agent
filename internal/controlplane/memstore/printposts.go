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

// AddPrintPost reserva a publicação de um print num MR, ou retoma a que ficou sem confirmação.
func (s *Store) AddPrintPost(_ context.Context, p cp.PrintPost, limit int, since, stale time.Time) (cp.PrintPost, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !slices.ContainsFunc(s.prints[p.SandboxID], func(o savedPrint) bool { return o.ID == p.PrintID && o.CreatedAt.After(since) }) {
		return cp.PrintPost{}, cp.ErrNotFound
	}
	s.printPosts = slices.DeleteFunc(s.printPosts, func(o cp.PrintPost) bool {
		return o.SandboxID == p.SandboxID && o.SentAt == nil && !o.CreatedAt.After(stale)
	})
	list := []cp.PrintPost{}
	for _, o := range s.printPosts {
		if o.SandboxID == p.SandboxID && o.URL == p.URL {
			list = append(list, o)
		}
	}
	p, resumed, err := cp.ReservePrintPost(list, p, limit, stale)
	if err != nil {
		return p, err
	}
	if resumed {
		s.printPosts[s.printPost(p.ID)] = p
	} else {
		s.printPosts = append(s.printPosts, p)
	}
	return p, nil
}

func (s *Store) printPost(id string) int {
	return slices.IndexFunc(s.printPosts, func(p cp.PrintPost) bool { return p.ID == id })
}

// SendPrintPost registra que o comentário pode sair a partir de agora.
func (s *Store) SendPrintPost(_ context.Context, id, upload string, at time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.printPost(id)
	if i < 0 {
		return cp.ErrNotFound
	}
	s.printPosts[i].SentAt, s.printPosts[i].Upload = &at, upload
	return nil
}

// FinishPrintPost registra que o print saiu.
func (s *Store) FinishPrintPost(_ context.Context, id string, at time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.printPost(id)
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
