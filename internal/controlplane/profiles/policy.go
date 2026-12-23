package profiles

import (
	"context"
	"fmt"

	cp "remote-agents/internal/controlplane"
)

// Policy devolve as regras da organização, que todos leem.
func (s *Service) Policy(ctx context.Context) (cp.ProfilePolicy, error) {
	return s.store.ProfilePolicy(ctx)
}

// SetPolicy troca as regras da organização. O que já existe e não cabe nelas
// fica guardado, mas uma skill com comandos deixa de ser entregue.
func (s *Service) SetPolicy(ctx context.Context, user cp.User, p cp.ProfilePolicy) error {
	if err := cp.Authorize(user, cp.ManageOrganization, cp.OrgWide); err != nil {
		return err
	}
	if err := p.Check(); err != nil {
		return err
	}
	if err := s.store.SetProfilePolicy(ctx, p); err != nil {
		return err
	}
	s.sandboxes.Audit(ctx, user, "profile.policy", "", fmt.Sprintf("organização, personalSkills=%t, commands=%t, maxFileKb=%d, maxFiles=%d, maxSkills=%d, maxLevelKb=%d, personalPlaybooks=%t, maxPlaybooks=%d",
		p.PersonalSkills, p.Commands, p.MaxFileKB, p.MaxFiles, p.MaxSkills, p.MaxLevelKB, p.PersonalPlaybooks, p.MaxPlaybooks))
	return nil
}

// TeamPolicy devolve a escolha do time.
func (s *Service) TeamPolicy(ctx context.Context, user cp.User, teamID string) (cp.TeamProfilePolicy, error) {
	if err := cp.Authorize(user, cp.ViewTeam, cp.Resource{TeamID: teamID}); err != nil {
		return cp.TeamProfilePolicy{}, err
	}
	return s.store.TeamProfilePolicy(ctx, teamID)
}

// SetTeamPolicy troca a escolha do time, que só restringe a da organização.
func (s *Service) SetTeamPolicy(ctx context.Context, user cp.User, teamID string, p cp.TeamProfilePolicy) error {
	if err := cp.Authorize(user, cp.EditTeam, cp.Resource{TeamID: teamID}); err != nil {
		return err
	}
	if err := s.store.SetTeamProfilePolicy(ctx, teamID, p); err != nil {
		return err
	}
	s.sandboxes.Audit(ctx, user, "profile.policy", teamID, fmt.Sprintf("time, personalSkills=%t, commands=%t, personalPlaybooks=%t", p.PersonalSkills, p.Commands, p.PersonalPlaybooks))
	return nil
}

// effectivePolicy são as regras da organização com a escolha do time, se houver.
func (s *Service) effectivePolicy(ctx context.Context, teamID string) (cp.ProfilePolicy, error) {
	policy, err := s.store.ProfilePolicy(ctx)
	if err != nil || teamID == "" {
		return policy, err
	}
	team, err := s.store.TeamProfilePolicy(ctx, teamID)
	return policy.Restrict(team), err
}
