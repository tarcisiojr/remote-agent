package memstore

import (
	"context"
	"slices"
	"time"

	cp "remote-agents/internal/controlplane"
)

type savedPrint struct {
	cp.Print
	image, thumb []byte
}

// AddPrint guarda o print e apaga os mais antigos da sandbox, além de keep.
func (s *Store) AddPrint(_ context.Context, p cp.Print, image, thumb []byte, keep int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.sandboxes[p.SandboxID]; !ok {
		return cp.ErrNotFound
	}
	list := append(s.prints[p.SandboxID], savedPrint{p, slices.Clone(image), slices.Clone(thumb)})
	slices.SortStableFunc(list, func(a, b savedPrint) int { return a.CreatedAt.Compare(b.CreatedAt) })
	s.prints[p.SandboxID] = list[max(0, len(list)-keep):]
	return nil
}

// Prints traz os prints da sandbox desde since, do mais novo para o mais antigo.
func (s *Store) Prints(_ context.Context, sandboxID string, since time.Time) ([]cp.Print, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []cp.Print{}
	for _, p := range slices.Backward(s.prints[sandboxID]) {
		if p.CreatedAt.After(since) {
			out = append(out, p.Print)
		}
	}
	return out, nil
}

// PrintImage traz um print da sandbox desde since, com a imagem.
func (s *Store) PrintImage(_ context.Context, sandboxID, id string, since time.Time) (cp.Print, []byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, p := range s.prints[sandboxID] {
		if p.ID == id && p.CreatedAt.After(since) {
			return p.Print, slices.Clone(p.image), nil
		}
	}
	return cp.Print{}, nil, cp.ErrNotFound
}

// PrintThumb traz a miniatura de um print da sandbox desde since.
func (s *Store) PrintThumb(_ context.Context, sandboxID, id string, since time.Time) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, p := range s.prints[sandboxID] {
		if p.ID == id && p.CreatedAt.After(since) {
			return slices.Clone(p.thumb), nil
		}
	}
	return nil, cp.ErrNotFound
}

// DeletePrint apaga um print da sandbox.
func (s *Store) DeletePrint(_ context.Context, sandboxID, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	before := len(s.prints[sandboxID])
	s.prints[sandboxID] = slices.DeleteFunc(s.prints[sandboxID], func(p savedPrint) bool { return p.ID == id })
	if len(s.prints[sandboxID]) == before {
		return cp.ErrNotFound
	}
	return nil
}

// MoveWork passa os prints de uma sandbox, o que foi publicado deles e os vínculos para a que a
// substitui.
func (s *Store) MoveWork(_ context.Context, from, to string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.sandboxes[to]; !ok {
		return cp.ErrNotFound
	}
	for _, p := range s.prints[from] {
		p.SandboxID = to
		s.prints[to] = append(s.prints[to], p)
	}
	slices.SortStableFunc(s.prints[to], func(a, b savedPrint) int { return a.CreatedAt.Compare(b.CreatedAt) })
	delete(s.prints, from)
	for i := range s.printPosts {
		if s.printPosts[i].SandboxID == from {
			s.printPosts[i].SandboxID = to
		}
	}
	for _, l := range s.links[from] {
		if !slices.ContainsFunc(s.links[to], func(o cp.Link) bool { return o.URL == l.URL }) {
			s.links[to] = append(s.links[to], l)
		}
	}
	delete(s.links, from)
	return nil
}

// PrunePrints apaga os prints até before das sandboxes do time; vazio, das pessoais.
func (s *Store) PrunePrints(_ context.Context, teamID string, before time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, list := range s.prints {
		if s.sandboxes[id].TeamID == teamID {
			s.prints[id] = slices.DeleteFunc(list, func(p savedPrint) bool { return !p.CreatedAt.After(before) })
		}
	}
	return nil
}
