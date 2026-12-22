package memstore

import (
	"context"

	cp "remote-agents/internal/controlplane"
)

// OrganizationRepos devolve os repositórios que a organização libera.
func (s *Store) OrganizationRepos(context.Context) (cp.RepoRule, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.orgRepos, nil
}

// SetOrganizationRepos troca os repositórios que a organização libera.
func (s *Store) SetOrganizationRepos(_ context.Context, old, r cp.RepoRule) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.orgRepos.Equal(old) {
		return cp.ErrRepoRuleChanged
	}
	s.orgRepos = r
	return nil
}

// TeamRepos devolve os repositórios que o time libera.
func (s *Store) TeamRepos(_ context.Context, teamID string) (cp.RepoRule, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.teamRepos[teamID]
	if !ok {
		return cp.RepoRule{}, cp.ErrNotFound
	}
	return r, nil
}

// SetTeamRepos troca os repositórios que o time libera.
func (s *Store) SetTeamRepos(_ context.Context, teamID string, old, r cp.RepoRule) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	now, ok := s.teamRepos[teamID]
	if !ok {
		return cp.ErrNotFound
	}
	if !now.Equal(old) {
		return cp.ErrRepoRuleChanged
	}
	s.teamRepos[teamID] = r
	return nil
}
