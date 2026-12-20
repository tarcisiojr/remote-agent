package memstore

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	cp "remote-agents/internal/controlplane"
)

func (s *Store) MemoryEnabled(_ context.Context, userID string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.users[userID]; !ok {
		return false, cp.ErrNotFound
	}
	return s.memoryOn[userID], nil
}

func (s *Store) SetMemoryEnabled(_ context.Context, userID string, on bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.users[userID]; !ok {
		return cp.ErrNotFound
	}
	s.memoryOn[userID] = on
	return nil
}

func (s *Store) titleTaken(m cp.Memory) bool {
	for _, o := range s.memories {
		if o.ID != m.ID && o.OwnerID == m.OwnerID && o.Repo == m.Repo && strings.EqualFold(o.Title, m.Title) {
			return true
		}
	}
	return false
}

func (s *Store) CreateMemory(_ context.Context, m cp.Memory) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.titleTaken(m) {
		return cp.ErrConflict
	}
	m.CreatedAt = time.Now().UTC()
	m.UpdatedAt = m.CreatedAt
	s.memories[m.ID] = m
	return nil
}

func (s *Store) UpdateMemory(_ context.Context, m cp.Memory) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	old, ok := s.memories[m.ID]
	if !ok || old.OwnerID != m.OwnerID {
		return cp.ErrNotFound
	}
	m.Repo, m.CreatedAt, m.UpdatedAt = old.Repo, old.CreatedAt, time.Now().UTC()
	if s.titleTaken(m) {
		return cp.ErrConflict
	}
	s.memories[m.ID] = m
	return nil
}

func (s *Store) ListMemories(_ context.Context, ownerID string) ([]cp.Memory, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []cp.Memory{}
	for _, m := range s.memories {
		if m.OwnerID == ownerID {
			out = append(out, m)
		}
	}
	slices.SortFunc(out, func(a, b cp.Memory) int {
		return cmp.Or(cmp.Compare(a.Repo, b.Repo), b.UpdatedAt.Compare(a.UpdatedAt), cmp.Compare(a.ID, b.ID))
	})
	return out, nil
}

func (s *Store) DeleteMemory(_ context.Context, ownerID, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if m, ok := s.memories[id]; !ok || m.OwnerID != ownerID {
		return cp.ErrNotFound
	}
	delete(s.memories, id)
	return nil
}
