package memstore

import (
	"context"

	cp "remote-agents/internal/controlplane"
)

// Limits devolve nil quando o administrador não mudou nada.
func (s *Store) Limits(context.Context) (*cp.Limits, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.limits == nil {
		return nil, nil
	}
	l := *s.limits
	return &l, nil
}

// SetLimits guarda os valores; nil volta aos padrões.
func (s *Store) SetLimits(_ context.Context, l *cp.Limits) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if l == nil {
		s.limits = nil
		return nil
	}
	saved := *l
	s.limits = &saved
	return nil
}
