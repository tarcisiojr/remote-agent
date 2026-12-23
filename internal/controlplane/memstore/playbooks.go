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

func (s *Store) FirstPrompt(_ context.Context, sandboxID string) (cp.FirstPrompt, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if p, ok := s.prompts[sandboxID]; ok {
		return p, nil
	}
	return cp.FirstPrompt{}, cp.ErrNotFound
}

func (s *Store) SetFirstPrompt(_ context.Context, sandboxID string, p cp.FirstPrompt) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.sandboxes[sandboxID]; !ok {
		return cp.ErrNotFound
	}
	s.prompts[sandboxID] = p
	return nil
}

func (s *Store) TakeFirstPrompt(_ context.Context, sandboxID string) (cp.FirstPrompt, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.prompts[sandboxID]
	if !ok {
		return p, cp.ErrNotFound
	}
	delete(s.prompts, sandboxID)
	return p, nil
}
