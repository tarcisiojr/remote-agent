package cptest

import (
	"context"
	"errors"

	cp "remote-agents/internal/controlplane"
)

// SetOrganizationRepos troca a lista da organização, seja qual for a atual.
func SetOrganizationRepos(ctx context.Context, db cp.RepoRuleStore, r cp.RepoRule) error {
	old, err := db.OrganizationRepos(ctx)
	return errors.Join(err, db.SetOrganizationRepos(ctx, old, r))
}

// SetTeamRepos troca a lista de um time, seja qual for a atual.
func SetTeamRepos(ctx context.Context, db cp.RepoRuleStore, teamID string, r cp.RepoRule) error {
	old, err := db.TeamRepos(ctx, teamID)
	return errors.Join(err, db.SetTeamRepos(ctx, teamID, old, r))
}
