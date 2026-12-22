package teams

import (
	"context"
	"fmt"
	"strings"

	cp "remote-agents/internal/controlplane"
)

// RepoImpact é quanto trabalho perderia o repositório com uma lista nova. São só
// quantidades: os recursos pessoais não são de quem administra.
type RepoImpact struct {
	Sandboxes int `json:"sandboxes"`
	Triggers  int `json:"triggers"`
	Schedules int `json:"schedules"`
}

// OrganizationRepos devolve os repositórios que a organização libera, a quem a
// administra: a lista pode ter nomes que nem todos deveriam conhecer.
func (s *Service) OrganizationRepos(ctx context.Context, user cp.User) (cp.RepoRule, error) {
	if err := cp.Authorize(user, cp.ManageOrganization, cp.OrgWide); err != nil {
		return cp.RepoRule{}, err
	}
	return s.store.OrganizationRepos(ctx)
}

// SetOrganizationRepos troca os repositórios que a organização libera, se eles
// ainda são os que a pessoa viu.
func (s *Service) SetOrganizationRepos(ctx context.Context, user cp.User, change cp.RepoRuleChange) (cp.RepoRule, error) {
	if err := cp.Authorize(user, cp.ManageOrganization, cp.OrgWide); err != nil {
		return cp.RepoRule{}, err
	}
	rule, err := change.Rule().Clean("")
	if err == nil {
		err = s.store.SetOrganizationRepos(ctx, change.Previous, rule)
	}
	if err != nil {
		return cp.RepoRule{}, err
	}
	s.audit.Audit(ctx, user, "organization.repositories", "", describeRepos(rule))
	return rule, nil
}

// OrganizationImpact mede o que rule tiraria se passasse a valer.
func (s *Service) OrganizationImpact(ctx context.Context, user cp.User, rule cp.RepoRule) (RepoImpact, error) {
	if err := cp.Authorize(user, cp.ManageOrganization, cp.OrgWide); err != nil {
		return RepoImpact{}, err
	}
	now, err := s.store.OrganizationRepos(ctx)
	if err != nil {
		return RepoImpact{}, err
	}
	return s.impact(ctx, now, rule, func(string) bool { return true })
}

// TeamRepos devolve os repositórios que o time libera.
func (s *Service) TeamRepos(ctx context.Context, user cp.User, id string) (cp.RepoRule, error) {
	if _, err := s.Get(ctx, user, cp.ViewTeam, id); err != nil {
		return cp.RepoRule{}, err
	}
	return s.store.TeamRepos(ctx, id)
}

// SetTeamRepos troca os repositórios que o time libera.
func (s *Service) SetTeamRepos(ctx context.Context, user cp.User, id string, change cp.RepoRuleChange) (cp.RepoRule, error) {
	if _, err := s.Get(ctx, user, cp.EditTeam, id); err != nil {
		return cp.RepoRule{}, err
	}
	rule, err := change.Rule().Clean("")
	if err == nil {
		err = s.store.SetTeamRepos(ctx, id, change.Previous, rule)
	}
	if err != nil {
		return cp.RepoRule{}, err
	}
	s.audit.Audit(ctx, user, "team.repositories", id, describeRepos(rule))
	return rule, nil
}

// TeamImpact mede o que rule tiraria do time se passasse a valer.
func (s *Service) TeamImpact(ctx context.Context, user cp.User, id string, rule cp.RepoRule) (RepoImpact, error) {
	if _, err := s.Get(ctx, user, cp.EditTeam, id); err != nil {
		return RepoImpact{}, err
	}
	now, err := s.store.TeamRepos(ctx, id)
	if err != nil {
		return RepoImpact{}, err
	}
	return s.impact(ctx, now, rule, func(teamID string) bool { return teamID == id })
}

func (s *Service) impact(ctx context.Context, now, next cp.RepoRule, in func(teamID string) bool) (RepoImpact, error) {
	next, err := next.Clean("")
	if err != nil {
		return RepoImpact{}, err
	}
	sandboxes, err := s.store.ListSandboxes(ctx, cp.Everything)
	if err != nil {
		return RepoImpact{}, err
	}
	triggers, err := s.store.ListTriggers(ctx, cp.Everything)
	if err != nil {
		return RepoImpact{}, err
	}
	loses := func(teamID, repoURL string) bool {
		return repoURL != "" && in(teamID) && now.Allows(repoURL) && !next.Allows(repoURL)
	}
	var out RepoImpact
	for _, sb := range sandboxes {
		// A reserva é do gatilho, que já conta.
		if sb.Pool == "" && sb.State != cp.StateDeleting && loses(sb.TeamID, sb.RepoURL) {
			out.Sandboxes++
		}
	}
	for _, t := range triggers {
		switch {
		case !loses(t.TeamID, t.RepoURL):
		case t.IsSchedule():
			out.Schedules++
		default:
			out.Triggers++
		}
	}
	return out, nil
}

// describeRepos diz a lista na auditoria.
func describeRepos(r cp.RepoRule) string {
	if r.All {
		return "todos"
	}
	return fmt.Sprintf("só %d: %s", len(r.Only), strings.Join(r.Only, " "))
}
