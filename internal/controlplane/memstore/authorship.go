package memstore

import (
	"context"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/authorship"
)

// PutSessionMark grava a autoria de uma sessão que abriu.
func (s *Store) PutSessionMark(_ context.Context, m cp.SessionMark) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	sb, ok := s.sandboxes[m.SandboxID]
	if !ok {
		return cp.ErrNotFound
	}
	if s.marks[m.SandboxID] == nil {
		s.marks[m.SandboxID] = map[string]authorship.Mark{}
	}
	s.marks[m.SandboxID][m.Session] = m.Mark
	s.countSession(sb, m.Mark)
	return nil
}

// SessionMarks traz a autoria das sessões destas sandboxes.
func (s *Store) SessionMarks(_ context.Context, sandboxIDs []string) ([]cp.SessionMark, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []cp.SessionMark
	for _, id := range sandboxIDs {
		for session, m := range s.marks[id] {
			out = append(out, cp.SessionMark{SandboxID: id, Session: session, Mark: m})
		}
	}
	return out, nil
}
