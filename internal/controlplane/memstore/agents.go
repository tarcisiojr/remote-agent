package memstore

import (
	"context"
	"slices"
	"strings"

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

// CustomAgents devolve cópias dos agentes cadastrados, em ordem de id.
func (s *Store) CustomAgents(context.Context) ([]cp.Agent, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]cp.Agent, 0, len(s.customAgents))
	for _, a := range s.customAgents {
		out = append(out, cloneAgent(a))
	}
	slices.SortFunc(out, func(a, b cp.Agent) int { return strings.Compare(a.ID, b.ID) })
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

// SetAgentProof troca a prova da imagem do agente, se ela ainda é a mesma.
func (s *Store) SetAgentProof(_ context.Context, id, image string, p cp.ImageProof) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, ok := s.customAgents[id]
	if !ok || a.Image != image {
		return cp.ErrNotFound
	}
	a.Proof = p
	s.customAgents[id] = a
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

// AgentLeftovers devolve as imagens de agentes à espera de remoção, em ordem.
func (s *Store) AgentLeftovers(context.Context) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]string, 0, len(s.agentLeftovers))
	for image := range s.agentLeftovers {
		out = append(out, image)
	}
	slices.Sort(out)
	return out, nil
}

// AddAgentLeftover guarda a imagem para remover depois.
func (s *Store) AddAgentLeftover(_ context.Context, image string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.agentLeftovers == nil {
		s.agentLeftovers = map[string]bool{}
	}
	s.agentLeftovers[image] = true
	return nil
}

// DeleteAgentLeftover tira a imagem da lista.
func (s *Store) DeleteAgentLeftover(_ context.Context, image string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.agentLeftovers, image)
	return nil
}
