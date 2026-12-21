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

// CustomAgents devolve cópias dos agentes cadastrados.
func (s *Store) CustomAgents(context.Context) ([]cp.Agent, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]cp.Agent, 0, len(s.customAgents))
	for _, a := range s.customAgents {
		out = append(out, cloneAgent(a))
	}
	return out, nil
}

// SaveCustomAgent cria ou substitui o agente com o mesmo id.
func (s *Store) SaveCustomAgent(_ context.Context, a cp.Agent) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.customAgents == nil {
		s.customAgents = map[string]cp.Agent{}
	}
	s.customAgents[a.ID] = cloneAgent(a)
	return nil
}

// DeleteCustomAgent apaga o agente cadastrado.
func (s *Store) DeleteCustomAgent(_ context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.customAgents[id]; !ok {
		return cp.ErrNotFound
	}
	delete(s.customAgents, id)
	return nil
}

func cloneAgent(a cp.Agent) cp.Agent {
	a.Args, a.Hosts, a.Env = slices.Clone(a.Args), slices.Clone(a.Hosts), slices.Clone(a.Env)
	a.Enabled, a.Default = false, false
	return a
}
