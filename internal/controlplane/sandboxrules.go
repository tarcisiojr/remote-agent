package controlplane

import (
	"context"
	"fmt"
)

// SandboxRules é o que a organização ou o time escolhe sobre as sandboxes. Campo
// ausente herda: no time, da organização; na organização, o padrão, que permite.
// O time só desliga.
type SandboxRules struct {
	// Docker deixa criar sandboxes de blueprints com Docker. As que já existem
	// ficam como estão.
	Docker *bool `json:"docker,omitempty"`
	// Preview deixa a pessoa abrir no navegador as portas da sandbox dela.
	Preview *bool `json:"preview,omitempty"`
}

// SandboxPolicy é o que as sandboxes podem ter, com a origem de cada valor.
type SandboxPolicy struct {
	Docker  Toggle `json:"docker"`
	Preview Toggle `json:"preview"`
}

// EffectiveSandbox junta a organização e o time. team nil é um recurso pessoal.
func EffectiveSandbox(org SandboxRules, team *SandboxRules) SandboxPolicy {
	if team == nil {
		team = &SandboxRules{}
	}
	rule := func(org, team *bool) Toggle {
		value, origin := effective(true, org, nil)
		return onlyOff(Toggle{value, origin}, team)
	}
	return SandboxPolicy{Docker: rule(org.Docker, team.Docker), Preview: rule(org.Preview, team.Preview)}
}

// CheckBlueprint recusa uma sandbox nova de um blueprint com o que as regras não
// deixam.
func (p SandboxPolicy) CheckBlueprint(bp Blueprint) error {
	if bp.Docker && !p.Docker.Value {
		return fmt.Errorf("%w: %s não deixa criar sandboxes com Docker; escolha um blueprint sem ele", ErrInvalidInput, p.Docker.Origin.who())
	}
	return nil
}

// CheckTeamBlueprint diz se uma sandbox nova do time pode usar o blueprint.
func (s *Service) CheckTeamBlueprint(ctx context.Context, teamID, blueprintID string) error {
	bp, err := s.blueprints.ByID(ctx, blueprintID)
	if err != nil {
		return err
	}
	return s.checkBlueprint(ctx, teamID, bp)
}

func (s *Service) checkBlueprint(ctx context.Context, teamID string, bp Blueprint) error {
	p, err := s.PolicyFor(ctx, teamID)
	if err != nil {
		return err
	}
	return p.Sandbox.CheckBlueprint(bp)
}

// PreviewOffError recusa o preview onde as regras o desligam.
type PreviewOffError struct{ Origin PolicyOrigin }

func (e *PreviewOffError) Error() string {
	return e.Origin.who() + " não deixa abrir no navegador as portas das sandboxes"
}

// AllowPreview diz se as regras deixam abrir as portas da sandbox.
func (s *Service) AllowPreview(ctx context.Context, sb Sandbox) error {
	p, err := s.PolicyFor(ctx, sb.TeamID)
	if err != nil {
		return err
	}
	if preview := p.Sandbox.Preview; !preview.Value {
		return &PreviewOffError{preview.Origin}
	}
	return nil
}

// CheckPreview confere, a cada pedido de preview, que a sandbox ainda é da pessoa,
// está ligada e pode ser aberta.
func (s *Service) CheckPreview(ctx context.Context, userID, sandboxID string) error {
	sb, err := s.GetAs(ctx, userID, PreviewSandbox, sandboxID)
	if err != nil {
		return err
	}
	if sb.State != StateRunning {
		return fmt.Errorf("%w: a sandbox está %s", ErrConflict, sb.State)
	}
	return s.AllowPreview(ctx, sb)
}
