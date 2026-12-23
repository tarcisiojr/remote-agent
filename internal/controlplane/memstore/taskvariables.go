package memstore

import (
	"context"

	cp "remote-agents/internal/controlplane"
)

// SetTriggerVariables troca a escolha do gatilho e a leva às sandboxes dele.
func (s *Store) SetTriggerVariables(_ context.Context, id string, c cp.VariableChoice) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.triggers[id]
	if !ok {
		return cp.ErrNotFound
	}
	from := t.OwnVariables
	t.OwnVariables = c
	s.triggers[id] = t
	s.followVariables(t, from)
	return nil
}

// followVariables leva a escolha do gatilho t, que era from, às sandboxes das tarefas dele.
func (s *Store) followVariables(t cp.Trigger, from cp.VariableChoice) {
	for id, sb := range s.sandboxes {
		mine, current := false, false
		for _, k := range s.tasks {
			mine = mine || k.TriggerID == t.ID && (k.ID == sb.OriginTask || k.SandboxID == id)
			current = current || k.SandboxID == id && t.RunsIn(k)
		}
		if mine && sb.FollowVariables(from, t.OwnVariables, current) {
			s.sandboxes[id] = sb
		}
	}
}

// ReleaseVariable libera uma variável da pessoa para a sandbox, ou desfaz.
func (s *Store) ReleaseVariable(_ context.Context, sandboxID, name string, on bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	sb, ok := s.sandboxes[sandboxID]
	if !ok {
		return cp.ErrNotFound
	}
	if err := sb.Free(name, on); err != nil {
		return err
	}
	s.sandboxes[sandboxID] = sb
	return nil
}
