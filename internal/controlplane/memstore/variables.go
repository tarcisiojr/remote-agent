package memstore

import (
	"cmp"
	"context"
	"slices"
	"time"

	cp "remote-agents/internal/controlplane"
)

// variablesOf são as do titular, por nome e repositório.
func (s *Store) variablesOf(match func(cp.Variable) bool) []cp.Variable {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []cp.Variable{}
	for _, v := range s.variables {
		if match(v) {
			out = append(out, v)
		}
	}
	slices.SortFunc(out, func(a, b cp.Variable) int { return cmp.Or(cmp.Compare(a.Name, b.Name), cmp.Compare(a.Repo, b.Repo)) })
	return out
}

// OwnVariables são as da pessoa, cada uma num repositório.
func (s *Store) OwnVariables(_ context.Context, ownerID string) ([]cp.Variable, error) {
	return s.variablesOf(func(v cp.Variable) bool { return ownerID != "" && v.OwnerID == ownerID }), nil
}

// TeamVariables são as do time.
func (s *Store) TeamVariables(_ context.Context, teamID string) ([]cp.Variable, error) {
	return s.variablesOf(func(v cp.Variable) bool { return teamID != "" && v.TeamID == teamID }), nil
}

// GetVariable devolve uma variável.
func (s *Store) GetVariable(_ context.Context, id string) (cp.Variable, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.variables[id]
	if !ok {
		return cp.Variable{}, cp.ErrNotFound
	}
	return v, nil
}

// PutVariable cria a variável, ou fica com a que o titular já tem com o nome.
func (s *Store) PutVariable(_ context.Context, v cp.Variable, limit int) (cp.Variable, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.teams[v.TeamID]; v.TeamID != "" && !ok {
		return cp.Variable{}, false, cp.ErrNotFound
	}
	now, total := time.Now().UTC(), 0
	for id, old := range s.variables {
		if old.Holder() != v.Holder() {
			continue
		}
		if old.Repo == v.Repo && old.Name == v.Name {
			old.SavedBy, old.UpdatedAt = v.SavedBy, now
			s.variables[id] = old
			return old, false, nil
		}
		total++
	}
	if total >= limit {
		return cp.Variable{}, false, cp.ErrVariableLimit
	}
	v.CreatedAt, v.UpdatedAt = now, now
	s.variables[v.ID] = v
	return v, true, nil
}

// DeleteVariable apaga o registro; o valor é do cofre.
func (s *Store) DeleteVariable(_ context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.variables[id]; !ok {
		return cp.ErrNotFound
	}
	delete(s.variables, id)
	return nil
}
