package pgstore

import (
	"context"
	"errors"

	cp "remote-agents/internal/controlplane"
)

// OrganizationRepos devolve os repositórios que a organização libera.
func (s *Store) OrganizationRepos(ctx context.Context) (cp.RepoRule, error) {
	return s.repoRule(ctx, "SELECT repositories FROM organization")
}

// SetOrganizationRepos troca os repositórios que a organização libera.
func (s *Store) SetOrganizationRepos(ctx context.Context, old, r cp.RepoRule) error {
	return s.changeRule(ctx, "UPDATE organization SET repositories = $1 WHERE repositories = $2", r, old)
}

// TeamRepos devolve os repositórios que o time libera.
func (s *Store) TeamRepos(ctx context.Context, teamID string) (cp.RepoRule, error) {
	return s.repoRule(ctx, "SELECT repositories FROM teams WHERE id = $1", teamID)
}

// SetTeamRepos troca os repositórios que o time libera.
func (s *Store) SetTeamRepos(ctx context.Context, teamID string, old, r cp.RepoRule) error {
	err := s.changeRule(ctx, "UPDATE teams SET repositories = $1 WHERE repositories = $2 AND id = $3", r, old, teamID)
	if errors.Is(err, cp.ErrRepoRuleChanged) {
		if _, missing := s.TeamRepos(ctx, teamID); missing != nil {
			return missing
		}
	}
	return err
}

// changeRule troca a lista se ela ainda é a que se leu.
func (s *Store) changeRule(ctx context.Context, sql string, args ...any) error {
	err := s.changeOne(ctx, sql, args...)
	if errors.Is(err, cp.ErrNotFound) {
		return cp.ErrRepoRuleChanged
	}
	return err
}

func (s *Store) repoRule(ctx context.Context, query string, args ...any) (cp.RepoRule, error) {
	var r cp.RepoRule
	err := s.pool.QueryRow(ctx, query, args...).Scan(&r)
	return r, mapErr(err)
}
