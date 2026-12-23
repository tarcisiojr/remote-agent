package memstore

import (
	"context"

	cp "remote-agents/internal/controlplane"
)

func (s *Store) CountPlaybookUse(_ context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	versions := s.profiles.items[id]
	if len(versions) == 0 || versions[0].Kind != cp.ProfilePlaybook {
		return cp.ErrNotFound
	}
	versions[len(versions)-1].Uses++
	return nil
}

func (s *Store) PlaybookTriggers(_ context.Context, id string) ([]cp.Trigger, error) {
	return s.listTriggers(func(t cp.Trigger) bool { return t.Playbook != nil && t.Playbook.ID == id })
}

func (s *Store) FirstPrompt(_ context.Context, sandboxID string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if text, ok := s.prompts[sandboxID]; ok {
		return text, nil
	}
	return "", cp.ErrNotFound
}

func (s *Store) SetFirstPrompt(_ context.Context, sandboxID, text string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, had := s.prompts[sandboxID]
	if _, ok := s.sandboxes[sandboxID]; !ok || text == "" && !had {
		return cp.ErrNotFound
	}
	if text == "" {
		delete(s.prompts, sandboxID)
		return nil
	}
	s.prompts[sandboxID] = text
	return nil
}
