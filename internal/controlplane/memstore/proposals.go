package memstore

import (
	"context"
	"sort"
	"time"

	cp "remote-agents/internal/controlplane"
)

func (s *Store) PutProposal(_ context.Context, p cp.BlueprintProposal) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.sandboxes[p.SandboxID]; !ok {
		return cp.ErrNotFound
	}
	p.CreatedAt = time.Now().UTC()
	s.proposals[p.SandboxID] = p
	return nil
}

func (s *Store) ListProposals(_ context.Context, ownerID string) ([]cp.BlueprintProposal, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []cp.BlueprintProposal{}
	for id, p := range s.proposals {
		if s.sandboxes[id].OwnerID == ownerID {
			out = append(out, p)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
	return out, nil
}

func (s *Store) DeleteProposal(_ context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for sandbox, p := range s.proposals {
		if p.ID == id {
			delete(s.proposals, sandbox)
			return nil
		}
	}
	return cp.ErrNotFound
}
