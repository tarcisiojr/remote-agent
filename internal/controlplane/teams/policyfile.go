package teams

import (
	"context"
	"fmt"
	"reflect"
	"strings"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/policyfile"
)

// PolicySource é de onde vêm as regras a comparar ou aplicar: um perfil pronto ou o
// conteúdo de um arquivo, nunca os dois.
type PolicySource struct {
	// Profile é "standard" ou "restricted".
	Profile string `json:"profile,omitempty"`
	// File é o texto do arquivo, como foi lido do disco.
	File string `json:"file,omitempty"`
}

// read lê a origem; what a descreve para a auditoria.
func (s PolicySource) read() (f policyfile.File, what string, err error) {
	switch {
	case (s.Profile == "") == (s.File == ""):
		return f, "", fmt.Errorf("%w: envie um perfil ou um arquivo", cp.ErrInvalidInput)
	case s.File != "":
		f, err = policyfile.Parse([]byte(s.File))
		return f, "arquivo", err
	}
	f, ok := policyfile.Profiles()[s.Profile]
	if !ok {
		return f, "", fmt.Errorf("%w: o perfil é standard ou restricted", cp.ErrInvalidInput)
	}
	return f, "perfil " + s.Profile, nil
}

// ExportPolicy escreve num arquivo as regras de segurança da organização ou, com
// profile, as de um perfil pronto.
func (s *Service) ExportPolicy(ctx context.Context, user cp.User, profile string) (policyfile.Document, error) {
	if err := cp.Authorize(user, cp.ManageOrganization, cp.OrgWide); err != nil {
		return policyfile.Document{}, err
	}
	if profile != "" {
		f, _, err := PolicySource{Profile: profile}.read()
		return f.Document(), err
	}
	rules, err := s.store.SecurityRules(ctx)
	if err != nil {
		return policyfile.Document{}, err
	}
	return policyfile.Export(rules), nil
}

// ComparePolicy diz o que mudaria nas regras da organização, sem mudar nada.
func (s *Service) ComparePolicy(ctx context.Context, user cp.User, from PolicySource) (policyfile.Comparison, error) {
	now, next, out, _, err := s.comparePolicy(ctx, user, from)
	out.NeedsOwnFactor = cp.CheckSecondFactorRule(user, now.Login, next.Login) != nil
	if err != nil || s.WouldBlock == nil || reflect.DeepEqual(next.Blueprints, now.Blueprints) {
		return out, err
	}
	out.BlockedBlueprints, err = s.WouldBlock(ctx, next.TeamPolicy)
	return out, err
}

func (s *Service) comparePolicy(ctx context.Context, user cp.User, from PolicySource) (now, next cp.SecurityRules, out policyfile.Comparison, what string, err error) {
	if err = cp.Authorize(user, cp.ManageOrganization, cp.OrgWide); err != nil {
		return now, next, out, "", err
	}
	f, what, err := from.read()
	if err != nil {
		return now, next, out, "", err
	}
	now, err = s.store.SecurityRules(ctx)
	if err != nil {
		return now, next, out, "", err
	}
	next, out, err = policyfile.Compare(now, f)
	return now, next, out, what, err
}

// ApplyPolicy troca as regras da organização pelas da origem, todas ou nenhuma, e diz
// o que mudou. revision é a da comparação que a pessoa viu, que resume as regras de antes
// e a origem. É obrigatória: sem ela, aplicaria o que ninguém conferiu.
func (s *Service) ApplyPolicy(ctx context.Context, user cp.User, from PolicySource, revision string) (policyfile.Comparison, error) {
	now, next, out, what, err := s.comparePolicy(ctx, user, from)
	switch {
	case err != nil:
		return policyfile.Comparison{}, err
	case revision == "":
		return policyfile.Comparison{}, fmt.Errorf("%w: compare antes de aplicar, e envie a revision da comparação", cp.ErrInvalidInput)
	case revision != out.Revision:
		return policyfile.Comparison{}, cp.ErrPolicyChanged
	case len(out.Changes) == 0:
		return out, nil
	}
	if err := cp.CheckSecondFactorRule(user, now.Login, next.Login); err != nil {
		return policyfile.Comparison{}, err
	}
	parts := make([]string, 0, len(out.Changes))
	for _, change := range out.Audit() {
		parts = append(parts, change.String())
	}
	entry := cp.NewAudit(user, "organization.policy_apply", "", what+": "+strings.Join(parts, "; "))
	variables := s.followVariables(ctx, "", now.TeamPolicy, next.TeamPolicy)
	if err := s.store.SetSecurityRules(ctx, next, now.Revision(), entry); err != nil {
		return policyfile.Comparison{}, err
	}
	variables()
	s.accessChanged(ctx)
	return out, nil
}
