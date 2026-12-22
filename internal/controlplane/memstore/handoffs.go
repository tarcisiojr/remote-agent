package memstore

import (
	"context"
	"slices"
	"time"

	cp "remote-agents/internal/controlplane"
)

func matchHandoff(f cp.HandoffFilter) func(cp.Handoff) bool {
	is := func(want, got string) bool { return want == "" || want == got }
	return func(h cp.Handoff) bool {
		return is(f.ID, h.ID) && is(f.SandboxID, h.SandboxID) && is(f.UserID, h.UserID)
	}
}

// dropHandoffs apaga e devolve as ofertas escolhidas.
func (s *Store) dropHandoffs(match func(cp.Handoff) bool) []cp.Handoff {
	dropped := []cp.Handoff{}
	s.handoffs = slices.DeleteFunc(s.handoffs, func(h cp.Handoff) bool {
		if !match(h) {
			return false
		}
		dropped = append(dropped, h)
		return true
	})
	return dropped
}

// PutHandoff grava uma oferta.
func (s *Store) PutHandoff(_ context.Context, h cp.Handoff) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.sandboxes[h.SandboxID]; !ok {
		return cp.ErrNotFound
	}
	if slices.ContainsFunc(s.handoffs, matchHandoff(cp.HandoffFilter{SandboxID: h.SandboxID})) {
		return cp.ErrConflict
	}
	for _, person := range []string{h.OwnerID, h.UserID} {
		if err := s.checkTeam(h.TeamID, person); err != nil {
			return err
		}
	}
	s.handoffs = append(s.handoffs, h)
	return nil
}

// Handoffs traz as ofertas.
func (s *Store) Handoffs(_ context.Context, f cp.HandoffFilter) ([]cp.Handoff, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	match := matchHandoff(f)
	out := slices.DeleteFunc(slices.Clone(s.handoffs), func(h cp.Handoff) bool { return !match(h) })
	slices.SortStableFunc(out, func(a, b cp.Handoff) int { return a.CreatedAt.Compare(b.CreatedAt) })
	return out, nil
}

// DeleteHandoffs apaga e devolve as ofertas.
func (s *Store) DeleteHandoffs(_ context.Context, f cp.HandoffFilter) ([]cp.Handoff, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if f == (cp.HandoffFilter{}) {
		return []cp.Handoff{}, nil
	}
	return s.dropHandoffs(matchHandoff(f)), nil
}

// AcceptHandoff troca a oferta pela sandbox.
func (s *Store) AcceptHandoff(_ context.Context, id string, now time.Time, sb cp.Sandbox, brief cp.SandboxBrief, quota cp.Quota) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	mine := func(h cp.Handoff) bool { return h.ID == id && h.UserID == sb.OwnerID && h.ExpiresAt.After(now) }
	if !slices.ContainsFunc(s.handoffs, mine) {
		return cp.ErrHandoffGone
	}
	if err := s.createSandbox(sb, quota); err != nil {
		return err
	}
	s.dropHandoffs(mine)
	s.briefs[sb.ID] = brief
	return nil
}

// SandboxBrief é o resumo com que a sandbox nasceu.
func (s *Store) SandboxBrief(_ context.Context, sandboxID string) (cp.SandboxBrief, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, ok := s.briefs[sandboxID]
	if !ok {
		return cp.SandboxBrief{}, cp.ErrNotFound
	}
	return b, nil
}
