package memstore

import (
	"context"
	"slices"

	cp "remote-agents/internal/controlplane"
)

// AgentSettings devolve nil quando o administrador não mudou nada.
func (s *Store) AgentSettings(context.Context) (*cp.AgentSettings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.agents == nil {
		return nil, nil
	}
	a := *s.agents
	a.Enabled = slices.Clone(a.Enabled)
	return &a, nil
}

// SetAgentSettings guarda os agentes homologados; nil volta aos da instalação.
func (s *Store) SetAgentSettings(_ context.Context, a *cp.AgentSettings) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if a == nil {
		s.agents = nil
		return nil
	}
	saved := *a
	saved.Enabled = slices.Clone(a.Enabled)
	s.agents = &saved
	return nil
}
