package memstore

import (
	"context"

	cp "remote-agents/internal/controlplane"
)

// AgentCredential devolve a credencial da sandbox.
func (s *Store) AgentCredential(_ context.Context, sandboxID string) (cp.AgentCredential, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.agentAccess[sandboxID], nil
}

// UpdateAgentCredential troca a credencial da sandbox.
func (s *Store) UpdateAgentCredential(_ context.Context, sandboxID string, change func(cp.AgentCredential) cp.AgentCredential) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.sandboxes[sandboxID]; !ok {
		return cp.ErrNotFound
	}
	s.agentAccess[sandboxID] = change(s.agentAccess[sandboxID])
	return nil
}

// AdoptBootTokens preenche a chave de quem ainda não a tem.
func (s *Store) AdoptBootTokens(_ context.Context, keyID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, c := range s.agentAccess {
		if c.BootKey == "" {
			c.BootKey = keyID
			s.agentAccess[id] = c
		}
	}
	return nil
}

// KeyFingerprint devolve a impressão da chave da última partida.
func (s *Store) KeyFingerprint(context.Context) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.keyFingerprint, nil
}

// SetKeyFingerprint guarda a impressão da chave de agora.
func (s *Store) SetKeyFingerprint(_ context.Context, fingerprint string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.keyFingerprint = fingerprint
	return nil
}
