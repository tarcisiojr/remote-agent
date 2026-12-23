package memstore

import (
	"cmp"
	"context"
	"slices"
	"time"

	cp "remote-agents/internal/controlplane"
)

type grantKey struct {
	of   cp.NetworkTarget
	host string
}

type sandboxHost struct{ sandbox, host string }

func (s *Store) CreateNetworkRequest(_ context.Context, r cp.NetworkRequest, maxPending int) (cp.NetworkRequest, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	u, ok := s.users[r.RequestedBy]
	if !ok {
		return cp.NetworkRequest{}, cp.ErrNotFound
	}
	if err := s.checkTeam(r.TeamID, r.RequestedBy); err != nil {
		return cp.NetworkRequest{}, err
	}
	waiting := 0
	for id, old := range s.network.requests {
		if old.Status != cp.RequestPending {
			continue
		}
		if old.Target() == r.Target() && old.Host == r.Host {
			old.Internal = old.Internal || r.Internal
			s.network.requests[id] = old
			return old, nil
		}
		if old.RequestedBy == r.RequestedBy {
			waiting++
		}
	}
	if waiting >= maxPending {
		return cp.NetworkRequest{}, cp.ErrTooManyRequests
	}
	if s.network.requests == nil {
		s.network.requests = map[string]cp.NetworkRequest{}
	}
	r.Status, r.RequestedByName = cp.RequestPending, u.Name
	s.network.requests[r.ID] = r
	return r, nil
}

func (s *Store) NetworkRequests(_ context.Context, f cp.NetworkRequestFilter) ([]cp.NetworkRequest, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []cp.NetworkRequest{}
	for _, r := range s.network.requests {
		if (f.ID == "" || r.ID == f.ID) && (f.RequestedBy == "" || r.RequestedBy == f.RequestedBy) &&
			(f.BlueprintID == "" || r.BlueprintID == f.BlueprintID) && (f.TeamID == "" || r.TeamID == f.TeamID) && (f.Status == "" || r.Status == f.Status) &&
			(f.Since.IsZero() || r.Status == cp.RequestPending || !r.DecidedAt.Before(f.Since)) {
			out = append(out, r)
		}
	}
	slices.SortFunc(out, func(a, b cp.NetworkRequest) int {
		return cmp.Or(b.CreatedAt.Compare(a.CreatedAt), cmp.Compare(a.ID, b.ID))
	})
	return out, nil
}

func (s *Store) DecideNetworkRequest(_ context.Context, id string, d cp.NetworkDecision) (cp.NetworkRequest, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.network.requests[id]
	if !ok {
		return cp.NetworkRequest{}, cp.ErrNotFound
	}
	if r.Status != cp.RequestPending {
		return r, cp.ErrConflict
	}
	r.Status, r.DecidedBy, r.DecidedAt, r.Note = d.Status, d.By, d.At, d.Note
	s.network.requests[id] = r
	if d.Grant != nil {
		if s.network.grants == nil {
			s.network.grants = map[grantKey]cp.NetworkGrant{}
		}
		s.network.grants[grantKey{d.Grant.Target(), d.Grant.Host}] = *d.Grant
	}
	return r, nil
}

func (s *Store) DeleteNetworkRequest(_ context.Context, id, requestedBy string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r, ok := s.network.requests[id]; !ok || r.RequestedBy != requestedBy || r.Status != cp.RequestPending {
		return cp.ErrNotFound
	}
	delete(s.network.requests, id)
	return nil
}

func (s *Store) SweepNetworkRequests(_ context.Context, now time.Time) ([]cp.NetworkRequest, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var expired []cp.NetworkRequest
	for id, r := range s.network.requests {
		pending := r.Status == cp.RequestPending
		switch {
		case pending && s.users[r.RequestedBy].Disabled:
			delete(s.network.requests, id)
		case pending && !r.ExpiresAt.After(now):
			r.Status, r.DecidedAt = cp.RequestExpired, now
			s.network.requests[id] = r
			expired = append(expired, r)
		}
	}
	return expired, nil
}

func (s *Store) CloseNetworkHost(_ context.Context, host string, rule *cp.NetworkRule) ([]cp.NetworkGrant, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if rule != nil {
		s.putNetworkRule(*rule)
	} else if _, ok := s.networkRules[host]; !ok {
		return nil, cp.ErrNotFound
	} else {
		delete(s.networkRules, host)
	}
	var ended []cp.NetworkGrant
	for key, g := range s.network.grants {
		if len(cp.IntersectHosts([]string{host}, []string{g.Host})) > 0 {
			ended = append(ended, g)
			delete(s.network.grants, key)
		}
	}
	return ended, nil
}

func (s *Store) NetworkGrants(_ context.Context, of cp.NetworkTarget) ([]cp.NetworkGrant, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []cp.NetworkGrant{}
	for _, g := range s.network.grants {
		if of == (cp.NetworkTarget{}) || of.BlueprintID != "" && g.BlueprintID == of.BlueprintID || of.TeamID != "" && g.TeamID == of.TeamID {
			out = append(out, g)
		}
	}
	slices.SortFunc(out, func(a, b cp.NetworkGrant) int {
		return cmp.Or(cmp.Compare(a.BlueprintID, b.BlueprintID), cmp.Compare(a.TeamID, b.TeamID), cmp.Compare(a.Host, b.Host))
	})
	return out, nil
}

func (s *Store) DeleteNetworkGrant(_ context.Context, of cp.NetworkTarget, host string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := grantKey{of, host}
	if _, ok := s.network.grants[key]; !ok {
		return cp.ErrNotFound
	}
	delete(s.network.grants, key)
	return nil
}

func (s *Store) NoticeNetworkGrant(_ context.Context, of cp.NetworkTarget, host string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := grantKey{of, host}
	g, ok := s.network.grants[key]
	if !ok || g.Noticed {
		return false, nil
	}
	g.Noticed = true
	s.network.grants[key] = g
	return true, nil
}

func (s *Store) SweepNetworkGrants(_ context.Context, now time.Time) ([]cp.NetworkGrant, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var over []cp.NetworkGrant
	for key, g := range s.network.grants {
		if !g.Active(now) {
			over = append(over, g)
			delete(s.network.grants, key)
		}
	}
	return over, nil
}

func (s *Store) RecordSandboxBlocks(_ context.Context, blocks []cp.SandboxBlock, since time.Time, max int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.network.blocks == nil {
		s.network.blocks = map[sandboxHost]cp.SandboxBlock{}
	}
	for _, b := range blocks {
		if _, ok := s.sandboxes[b.SandboxID]; !ok {
			continue
		}
		key := sandboxHost{b.SandboxID, b.Host}
		if old, ok := s.network.blocks[key]; ok {
			b.Count += old.Count
			if old.LastAt.After(b.LastAt) {
				b.LastAt, b.Cause = old.LastAt, old.Cause
			}
		}
		s.network.blocks[key] = b
	}
	kept := map[string]int{}
	for _, b := range s.recentBlocks() {
		if kept[b.SandboxID]++; kept[b.SandboxID] > max || b.LastAt.Before(since) {
			delete(s.network.blocks, sandboxHost{b.SandboxID, b.Host})
		}
	}
	return nil
}

// recentBlocks traz as recusas das sandboxes que existem, com a trava de quem chama.
func (s *Store) recentBlocks() []cp.SandboxBlock {
	out := []cp.SandboxBlock{}
	for _, b := range s.network.blocks {
		if _, ok := s.sandboxes[b.SandboxID]; ok {
			out = append(out, b)
		}
	}
	slices.SortFunc(out, func(a, b cp.SandboxBlock) int {
		return cmp.Or(b.LastAt.Compare(a.LastAt), cmp.Compare(a.Host, b.Host))
	})
	return out
}

func (s *Store) SandboxBlocks(_ context.Context, sandboxID string) ([]cp.SandboxBlock, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.DeleteFunc(s.recentBlocks(), func(b cp.SandboxBlock) bool { return b.SandboxID != sandboxID }), nil
}

func (s *Store) BlockedBlueprints(context.Context) (map[string][]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string][]string{}
	for _, b := range s.recentBlocks() {
		blueprint := s.sandboxes[b.SandboxID].Blueprint
		if b.Cause == "organization" && !slices.Contains(out[b.Host], blueprint) {
			out[b.Host] = append(out[b.Host], blueprint)
			slices.Sort(out[b.Host])
		}
	}
	return out, nil
}

// leaveTeamNetwork apaga os pedidos de quem saiu do time; userID vazio é o fim dele, que leva
// também as liberações.
func (s *Store) leaveTeamNetwork(teamID, userID string) {
	for id, r := range s.network.requests {
		if r.TeamID == teamID && (userID == "" || r.RequestedBy == userID) {
			delete(s.network.requests, id)
		}
	}
	for key := range s.network.grants {
		if key.of.TeamID == teamID && userID == "" {
			delete(s.network.grants, key)
		}
	}
}
