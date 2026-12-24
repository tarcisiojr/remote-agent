package memstore

import (
	"cmp"
	"context"
	"slices"

	cp "remote-agents/internal/controlplane"
)

// copyAgentLogin não deixa quem leu mudar o que está guardado, como num banco.
func copyAgentLogin(l cp.AgentLogin) cp.AgentLogin {
	l.Accounts = slices.Clone(l.Accounts)
	if l.Asked != nil {
		asked := *l.Asked
		l.Asked = &asked
	}
	return l
}

// AgentLogins são os de uma pessoa, por agente.
func (s *Store) AgentLogins(_ context.Context, userID string) ([]cp.AgentLogin, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []cp.AgentLogin{}
	for _, l := range s.agentLogins[userID] {
		out = append(out, copyAgentLogin(l))
	}
	return out, nil
}

// PutAgentLogin grava se ninguém mudou desde que foi lido.
func (s *Store) PutAgentLogin(_ context.Context, userID string, l cp.AgentLogin) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.users[userID]; !ok {
		return cp.ErrNotFound
	}
	list := s.agentLogins[userID]
	i := slices.IndexFunc(list, func(old cp.AgentLogin) bool { return old.Agent == l.Agent })
	if i < 0 && l.Version != 0 || i >= 0 && list[i].Version != l.Version {
		return cp.ErrConflict
	}
	l = copyAgentLogin(l)
	l.Version++
	if i >= 0 {
		list[i] = l
		return nil
	}
	list = append(list, l)
	slices.SortFunc(list, func(a, b cp.AgentLogin) int { return cmp.Compare(a.Agent, b.Agent) })
	s.agentLogins[userID] = list
	return nil
}
