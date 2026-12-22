package profiles

import (
	"context"
	"fmt"

	cp "remote-agents/internal/controlplane"
)

// policyLimits são os limites que a organização pode escolher.
var policyLimits = []struct {
	name     string
	value    func(cp.ProfilePolicy) int
	min, max int
}{
	{"o tamanho de cada arquivo, em KB,", func(p cp.ProfilePolicy) int { return p.MaxFileKB }, 16, 1024},
	{"o número de arquivos por skill", func(p cp.ProfilePolicy) int { return p.MaxFiles }, 1, 200},
	{"o número de skills por perfil", func(p cp.ProfilePolicy) int { return p.MaxSkills }, 1, 100},
	// Três perfis neste teto cabem em protocol.MaxProfileSize: é o limite do pacote.
	{"o tamanho de cada perfil, em KB,", func(p cp.ProfilePolicy) int { return p.MaxLevelKB }, 64, 4096},
}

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
	for _, l := range policyLimits {
		if v := l.value(p); v < l.min || v > l.max {
			return invalid("%s vai de %d a %d", l.name, l.min, l.max)
		}
	}
	if err := s.store.SetProfilePolicy(ctx, p); err != nil {
		return err
	}
	s.sandboxes.Audit(ctx, user, "profile.policy", "", fmt.Sprintf("organização, personalSkills=%t, commands=%t, maxFileKb=%d, maxFiles=%d, maxSkills=%d, maxLevelKb=%d",
		p.PersonalSkills, p.Commands, p.MaxFileKB, p.MaxFiles, p.MaxSkills, p.MaxLevelKB))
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
	s.sandboxes.Audit(ctx, user, "profile.policy", teamID, fmt.Sprintf("time, personalSkills=%t, commands=%t", p.PersonalSkills, p.Commands))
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
