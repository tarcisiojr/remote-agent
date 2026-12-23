package controlplane

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"remote-agents/internal/controlplane/provider"
	"remote-agents/internal/ids"
	"remote-agents/internal/protocol"
)

// Este arquivo cuida das sandboxes de teste: a plataforma abre uma para conferir uma
// versão de blueprint antes de ela valer, lê o resultado e a apaga. Ninguém entra nela.
// Ver ADR 0030.

// trialPool começa o Pool de uma sandbox de teste, seguido do id da rodada. Como as
// reservas, ela conta à parte nos limites e no uso, e cede a vaga à pessoa.
const trialPool = "test:"

// Trial diz se é uma sandbox de teste.
func (sb Sandbox) Trial() bool { return strings.HasPrefix(sb.Pool, trialPool) }

// trialSaves termina o Pool da sandbox de teste cujo workspace será salvo no blueprint.
const trialSaves = "+workspace"

// TrialRun é a rodada que a sandbox de teste confere.
func (sb Sandbox) TrialRun() string {
	return strings.TrimSuffix(strings.TrimPrefix(sb.Pool, trialPool), trialSaves)
}

// TrialSaves diz se o workspace da sandbox de teste será salvo no blueprint: o agentd traz
// o código de agora sem descartar nada do que veio com ele.
func (sb Sandbox) TrialSaves() bool { return sb.Trial() && strings.HasSuffix(sb.Pool, trialSaves) }

// Trial é o pedido de uma sandbox de teste.
type Trial struct {
	RunID string
	// User empresta a vaga e a conta de código.
	User User
	// Blueprint já vem com a versão em teste: a em vigor é outra.
	Blueprint Blueprint
	// RepoURL é o que ela clona; vazio, o workspace começa vazio ou com a cópia salva.
	// ConnectionID vazio escolhe entre as contas da pessoa.
	RepoURL, Branch, ConnectionID string
	// Saves pede que o workspace salvo receba o código de agora, para ser salvo de novo.
	Saves bool
}

// ErrTrialUnsupported é a imagem da plataforma com um agentd que não conhece o teste.
var ErrTrialUnsupported = errors.New("a imagem da sandbox desta instalação é anterior a este recurso")

// StartTrial abre a sandbox de teste, que só cabe se sobrar uma vaga além dela, para a
// pessoa e no time.
func (s *Service) StartTrial(ctx context.Context, t Trial) (Sandbox, error) {
	bp := t.Blueprint
	if err := CheckOperator(t.User); err != nil {
		return Sandbox{}, err
	}
	if !bp.UsableBy(t.User) {
		return Sandbox{}, fmt.Errorf("%w: quem empresta a conta não alcança mais este blueprint", ErrForbidden)
	}
	teamID := trialTeam(t.User, bp)
	if err := s.checkBlueprint(ctx, bp.TeamID, bp, ""); err != nil {
		return Sandbox{}, err
	}
	conn, err := s.TrialConnection(ctx, t.User, bp.TeamID, t.RepoURL, t.Branch, t.ConnectionID)
	if err != nil {
		return Sandbox{}, err
	}
	if err := s.CheckTeamBudget(ctx, teamID); err != nil {
		return Sandbox{}, err
	}
	limits, err := s.Limits(ctx)
	if err != nil {
		return Sandbox{}, err
	}
	quota := limits.quota(0)
	quota.Reserve = true
	pool := trialPool + t.RunID
	if t.Saves {
		pool += trialSaves
	}
	sb := Sandbox{
		ID: ids.New("sbx-"), OwnerID: t.User.ID, TeamID: teamID, ConnectionID: conn.ID, OriginTeam: bp.Origin(), AccountTeam: bp.AccountTeam,
		Blueprint: bp.ID, RepoURL: t.RepoURL, Branch: t.Branch, Pool: pool, Docker: &bp.Docker, Browser: bp.Browser, ImageDigest: bp.Proof.Digest, State: StateProvisioning,
	}
	if err := s.store.CreateSandbox(ctx, sb, quota); err != nil {
		return Sandbox{}, err
	}
	s.Audit(ctx, platformUser, "sandbox.create", sb.ID, "teste do blueprint="+bp.ID+", com a conta de "+t.User.Name)
	s.async(ctx, func(ctx context.Context) { s.provision(ctx, t.User, sb, bp) })
	return sb, nil
}

// trialTeam é o time em que a sandbox de teste conta. Quem administra a organização edita
// blueprints de times de que não faz parte: a sandbox é só dela, e as regras do time
// valem do mesmo jeito.
func trialTeam(user User, bp Blueprint) string {
	if CheckShare(user, bp.TeamID) != nil {
		return ""
	}
	return bp.TeamID
}

// CheckTrialBudget devolve TeamBudgetError se o teste do blueprint, com a vaga de user,
// esperaria a verba do time.
func (s *Service) CheckTrialBudget(ctx context.Context, user User, bp Blueprint) error {
	return s.CheckTeamBudget(ctx, trialTeam(user, bp))
}

// De quem é o limite em que um teste nunca cabe.
const (
	TrialNoRoomPerson = "person"
	TrialNoRoomTeam   = "team"
)

// TrialNoRoom diz se o teste nunca abriria com a vaga de user, e por qual limite; vazio,
// ele cabe quando houver folga. O teste só usa a vaga que sobra além dele: com um limite
// de uma ligada, nenhuma sobra.
func (s *Service) TrialNoRoom(ctx context.Context, user User, bp Blueprint) (string, error) {
	limits, err := s.Limits(ctx)
	if err != nil {
		return "", err
	}
	if limits.RunningPerUser == 1 {
		return TrialNoRoomPerson, nil
	}
	b, err := s.teamBudget(ctx, trialTeam(user, bp))
	if err != nil || b.Running != 1 {
		return "", err
	}
	return TrialNoRoomTeam, nil
}

// TrialConnection é a conta com que o teste lê o repositório: só uma da própria pessoa,
// e só num repositório que a organização e o time do blueprint deixam. O valor zero é o
// de um repositório público, ou de nenhum.
func (s *Service) TrialConnection(ctx context.Context, user User, teamID, repoURL, branch, connectionID string) (Connection, error) {
	if err := ValidateRepoURL(repoURL); err != nil {
		return Connection{}, err
	}
	if err := validateBranch(branch); err != nil {
		return Connection{}, err
	}
	conn, err := BindConnection(ctx, s.accounts, RepoUse{OwnerID: user.ID, TeamID: teamID, ConnectionID: connectionID, RepoURL: repoURL, Unattended: true})
	if err == nil && conn.TeamID != "" {
		return Connection{}, fmt.Errorf("%w: o teste só usa uma conta de código da própria pessoa, e não a de um time", ErrInvalidInput)
	}
	return conn, err
}

// SuspendTrial desliga a sandbox de teste para o workspace dela ser copiado parado. A que
// está no meio de uma operação fica para a próxima passada de quem chama.
func (s *Service) SuspendTrial(ctx context.Context, sb Sandbox) error {
	err := s.SuspendReserve(ctx, platformUser, sb)
	if errors.Is(err, ErrNotFound) || errors.Is(err, ErrConflict) || errors.Is(err, ErrInvalidTransition) {
		return nil
	}
	return err
}

// Trials são as sandboxes de teste que existem agora.
func (s *Service) Trials(ctx context.Context) ([]Sandbox, error) {
	return s.poolSandboxes(ctx, Sandbox.Trial)
}

func (s *Service) poolSandboxes(ctx context.Context, match func(Sandbox) bool) ([]Sandbox, error) {
	list, err := s.store.ListSandboxes(ctx, Everything)
	if err != nil {
		return nil, err
	}
	out := []Sandbox{}
	for _, sb := range list {
		if match(sb) {
			out = append(out, sb)
		}
	}
	return out, nil
}

// DropLocked apaga uma sandbox de teste ou de revisor. A que está no meio de uma operação fica para a
// próxima passada de quem chama.
func (s *Service) DropLocked(ctx context.Context, sb Sandbox) error {
	if sb.State.Busy() {
		return nil
	}
	err := s.DeleteReserve(ctx, platformUser, sb)
	if errors.Is(err, ErrNotFound) || errors.Is(err, ErrConflict) || errors.Is(err, ErrInvalidTransition) {
		return nil // já saiu, ou outra operação chegou antes
	}
	return err
}

// TrialResult lê o resultado; false enquanto a sandbox ainda não conectou.
func (s *Service) TrialResult(ctx context.Context, sandboxID string) (protocol.Trial, bool, error) {
	_, connected, err := s.Live(ctx, sandboxID)
	if err != nil || !connected || s.workspace == nil {
		return protocol.Trial{}, false, err
	}
	var result protocol.Trial
	err = s.workspace.Workspace(ctx, sandboxID, protocol.TrialPath, &result)
	var refusal interface{ ErrorCode() string }
	if errors.As(err, &refusal) && refusal.ErrorCode() == protocol.ErrCodeSessionNotFound {
		return protocol.Trial{}, true, ErrTrialUnsupported // o agentd procurou um arquivo com esse nome
	}
	return result, err == nil, err
}

// personalEnv são as variáveis da plataforma que falam da pessoa.
var personalEnv = []string{"AGENTD_CONTEXT", "AGENTD_CONTEXT_ORG", "AGENTD_GIT_NAME", "AGENTD_GIT_EMAIL", "AGENTD_GIT_TRAILERS"}

// trialEnv tira da sandbox de teste o que é da pessoa e diz ao agentd o que conferir. Os
// comandos são de quem edita o blueprint, que pode ser outra pessoa.
func trialEnv(env map[string]string, sb Sandbox, bp Blueprint) {
	for _, name := range personalEnv {
		delete(env, name)
	}
	env["AGENTD_TRIAL"] = "true"
	if sb.TrialSaves() {
		env["AGENTD_TRIAL_SAVED"] = "true"
	}
	if len(bp.Checks) > 0 {
		data, _ := json.Marshal(bp.Checks) // só textos: não falha
		env["AGENTD_CHECKS"] = string(data)
	}
}

// trialSpec é trialEnv para o resto da descrição: o login dos agentes não é montado.
func trialSpec(spec *provider.Spec, sb Sandbox, bp Blueprint) {
	trialEnv(spec.Env, sb, bp)
	spec.LoginVolume = ""
	if sb.TrialSaves() {
		spec.TemplateRoom = 2 // a deste teste e a que vai para o blueprint
	}
}

// errTrial recusa ao agente de uma sandbox de teste o que ele alcança nas outras.
var errTrial = fmt.Errorf("%w: esta é uma sandbox de teste", ErrForbidden)
