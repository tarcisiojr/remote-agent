package memstore

import (
	"context"
	"slices"

	cp "remote-agents/internal/controlplane"
)

func matchShare(f cp.ShareFilter) func(cp.SessionShare) bool {
	is := func(want, got string) bool { return want == "" || want == got }
	return func(o cp.SessionShare) bool {
		return is(f.ID, o.ID) && is(f.SandboxID, o.SandboxID) && is(f.Session, o.Session) && is(f.UserID, o.UserID)
	}
}

// dropShares apaga e devolve os convites escolhidos.
func (s *Store) dropShares(match func(cp.SessionShare) bool) []cp.SessionShare {
	dropped := []cp.SessionShare{}
	s.shares = slices.DeleteFunc(s.shares, func(o cp.SessionShare) bool {
		if !match(o) {
			return false
		}
		dropped = append(dropped, o)
		return true
	})
	s.suggestions = slices.DeleteFunc(s.suggestions, func(o cp.Suggestion) bool {
		return slices.ContainsFunc(dropped, matchShare(cp.ShareFilter{ID: o.ShareID}))
	})
	return dropped
}

// PutSessionShares grava os convites de uma sessão.
func (s *Store) PutSessionShares(_ context.Context, shares []cp.SessionShare, limit int) ([]cp.SessionShare, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	next, out := slices.Clone(s.shares), slices.Clone(shares)
	for i, n := range out {
		if _, ok := s.sandboxes[n.SandboxID]; !ok {
			return nil, cp.ErrNotFound
		}
		for _, person := range []string{n.OwnerID, n.UserID} {
			if err := s.checkTeam(n.TeamID, person); err != nil {
				return nil, err
			}
		}
		same := slices.IndexFunc(next, matchShare(cp.ShareFilter{SandboxID: n.SandboxID, Session: n.Session, UserID: n.UserID}))
		if same < 0 {
			next = append(next, n)
			continue
		}
		old := next[same]
		if old.SessionCreatedAt.Equal(n.SessionCreatedAt) && old.ExpiresAt.After(n.CreatedAt) {
			n.ChangesTeam, n.AttachmentsTeam = old.ChangesTeam, old.AttachmentsTeam
		}
		n.ID, n.ByName = old.ID, n.ByName || old.ByName && old.SessionCreatedAt.Equal(n.SessionCreatedAt)
		next[same], out[i] = n, n
	}
	for _, n := range out {
		of := matchShare(cp.ShareFilter{SandboxID: n.SandboxID, Session: n.Session})
		if len(slices.DeleteFunc(slices.Clone(next), func(o cp.SessionShare) bool { return !of(o) })) > limit {
			return nil, cp.ErrConflict
		}
	}
	s.shares = next
	return out, nil
}

// SetSharePart abre ou fecha uma parte do convite.
func (s *Store) SetSharePart(_ context.Context, id string, p cp.SharePart, team *string) (changed bool, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.IndexFunc(s.shares, func(o cp.SessionShare) bool { return o.ID == id })
	if i < 0 {
		return false, cp.ErrNotFound
	}
	was := s.shares[i].Gives(p)
	if p == cp.ShareChanges {
		s.shares[i].ChangesTeam = team
	} else {
		s.shares[i].AttachmentsTeam = team
	}
	return was != (team != nil), nil
}

// SessionShares traz os convites.
func (s *Store) SessionShares(_ context.Context, f cp.ShareFilter) ([]cp.SessionShare, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	match, out := matchShare(f), []cp.SessionShare{}
	for _, o := range s.shares {
		if match(o) {
			out = append(out, o)
		}
	}
	slices.SortStableFunc(out, func(a, b cp.SessionShare) int { return a.CreatedAt.Compare(b.CreatedAt) })
	return out, nil
}

// DeleteSessionShares apaga e devolve os convites.
func (s *Store) DeleteSessionShares(_ context.Context, f cp.ShareFilter) ([]cp.SessionShare, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if f == (cp.ShareFilter{}) {
		return []cp.SessionShare{}, nil
	}
	return s.dropShares(matchShare(f)), nil
}
