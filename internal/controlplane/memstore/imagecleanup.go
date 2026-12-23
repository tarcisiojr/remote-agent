package memstore

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"time"

	cp "remote-agents/internal/controlplane"
)

func (s *Store) ImageCleanup(context.Context) (cp.ImageCleanup, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cleanup, nil
}

func (s *Store) UpdateImageCleanup(_ context.Context, change func(*cp.ImageCleanup) error) (cp.ImageCleanup, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.cleanup
	if err := change(&c); err != nil {
		return cp.ImageCleanup{}, err
	}
	s.cleanup = c
	return c, nil
}

func (s *Store) ImageLeftovers(context.Context) ([]cp.ImageLeftover, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.SortedFunc(maps.Values(s.leftovers), func(a, b cp.ImageLeftover) int { return cmp.Compare(a.Ref, b.Ref) }), nil
}

func (s *Store) SyncImageLeftovers(_ context.Context, found []cp.ImageLeftover, at time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := map[string]cp.ImageLeftover{}
	for _, l := range found {
		l.FirstSeen, l.LastSeen = at, at
		if old, ok := s.leftovers[l.Ref]; ok && old.Digest == l.Digest {
			l.FirstSeen = old.FirstSeen
		}
		next[l.Ref] = l
	}
	s.leftovers = next
	return nil
}

func (s *Store) DeleteImageLeftover(_ context.Context, ref string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.leftovers, ref)
	return nil
}
