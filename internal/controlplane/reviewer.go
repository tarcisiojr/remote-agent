package controlplane

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"unicode"

	"remote-agents/internal/controlplane/provider"
)

// Este arquivo cuida da sandbox do revisor de código. Ela lê texto de terceiros, que pode
// trazer instruções para o agente. Por isso não publica nada, só alcança os destinos do
// agente e não recebe nada da pessoa além do login dele. Ver ADR 0035.

// reviewPool começa o Pool da sandbox de uma revisão, seguido do id dela. forkPool é a de
// um MR que vem de outro repositório. Como as de teste, ela conta à parte nos limites,
// cede a vaga à pessoa e ninguém entra nela.
const (
	reviewPool = "review:"
	forkPool   = reviewPool + "fork:"
)

// Reviewer diz se é a sandbox de um revisor.
func (sb Sandbox) Reviewer() bool { return strings.HasPrefix(sb.Pool, reviewPool) }

// ReviewID é a revisão que a sandbox faz.
func (sb Sandbox) ReviewID() string {
	return strings.TrimPrefix(strings.TrimPrefix(sb.Pool, forkPool), reviewPool)
}

func (sb Sandbox) reviewsFork() bool { return strings.HasPrefix(sb.Pool, forkPool) }

// Locked diz se a sandbox é só da plataforma, de teste ou de um revisor: ninguém entra
// nela, ela não publica código e não recebe as variáveis da pessoa.
func (sb Sandbox) Locked() bool { return sb.Trial() || sb.Reviewer() }

// ErrForkLogin recusa a revisão de um fork por um agente que precisa de login ou chave.
var ErrForkLogin = errors.New("o agente precisa de login ou de chave, e a organização não os leva à revisão de um fork")

// errReviewer recusa ao revisor o que os outros agentes alcançam na plataforma.
var errReviewer = fmt.Errorf("%w: esta sandbox só revisa código; use read_change e submit_review", ErrForbidden)

// ReviewerRequest é o pedido da sandbox de um revisor.
type ReviewerRequest struct {
	ReviewID string
	Title    string
	// Blueprint e Agent são os do gatilho.
	Blueprint, Agent      string
	RepoURL, ConnectionID string
	TeamID                string
	// Branch é o de destino: as instruções do repositório vêm do código já aceito.
	Branch string
	Fork   bool
}

// StartReviewer abre a sandbox do revisor, que só cabe se sobrar uma vaga além dela.
func (s *Service) StartReviewer(ctx context.Context, owner User, req ReviewerRequest) (Sandbox, error) {
	bp, err := s.blueprints.Choose(ctx, owner, req.Blueprint, req.RepoURL)
	if err != nil {
		return Sandbox{}, err
	}
	pool := reviewPool
	if req.Fork {
		pool = forkPool
		launch, err := s.sessionAgentCommand(ctx, bp, req.Agent)
		if err != nil {
			return Sandbox{}, err
		}
		policy, err := s.PolicyFor(ctx, req.TeamID)
		if err != nil {
			return Sandbox{}, err
		}
		if launch.agent.needsLogin() && !policy.Review.ForkLogin.Value {
			return Sandbox{}, ErrForkLogin
		}
	}
	return s.CreateSandbox(ctx, owner, CreateSandboxRequest{
		Title: req.Title, Auto: true, Agent: req.Agent, Blueprint: bp.ID, RepoURL: req.RepoURL, Branch: req.Branch,
		ConnectionID: req.ConnectionID, TeamID: req.TeamID, Pool: pool + req.ReviewID,
	})
}

// needsLogin diz se o agente só trabalha com um login ou uma chave da pessoa.
func (a Agent) needsLogin() bool {
	return len(a.Env) > 0 || len(a.Login) > 0 || a.StateEnv != "" || len(adapterOf(a).Env("", "")) > 0
}

// ReviewCommand monta o comando do revisor e entrega à sandbox as chaves que o cadastro
// do agente declara, e nenhuma outra variável da pessoa.
func (s *Service) ReviewCommand(ctx context.Context, owner User, sb Sandbox, req TaskCommandRequest) (AgentLaunch, error) {
	launch, err := s.TaskCommand(ctx, sb, req)
	if err != nil {
		return AgentLaunch{}, err
	}
	names, err := s.reviewKeys(ctx, sb, launch.agent)
	if err != nil {
		return AgentLaunch{}, err
	}
	for _, name := range names {
		if _, err := s.deliverSaved(ctx, owner, sb.ID, name); err != nil {
			return AgentLaunch{}, err
		}
	}
	return launch, nil
}

// reviewKeys são as variáveis da pessoa que a sandbox do revisor recebe.
func (s *Service) reviewKeys(ctx context.Context, sb Sandbox, agent Agent) ([]string, error) {
	policy, err := s.PolicyFor(ctx, sb.TeamID)
	if err != nil || sb.reviewsFork() && !policy.Review.ForkLogin.Value {
		return nil, err
	}
	return agent.Env, nil
}

// CheckReviewText recusa o texto do revisor que traz uma das chaves que a sandbox dele
// recebeu, como é ou em base64. É uma mitigação: outra codificação passa, e o login que o
// agente guarda em arquivo a plataforma não conhece.
func (s *Service) CheckReviewText(ctx context.Context, owner User, sandboxID, agent, text string) error {
	if s.secrets == nil {
		return nil
	}
	sb, err := s.store.GetSandbox(ctx, sandboxID)
	if err != nil {
		return err
	}
	launch, err := s.agentCommand(ctx, sb, agent)
	if err != nil {
		return err
	}
	names, err := s.reviewKeys(ctx, sb, launch.agent)
	if err != nil || len(names) == 0 {
		return err
	}
	saved, err := s.secrets.Env(ctx, owner.ID)
	if err != nil {
		return fmt.Errorf("lendo as variáveis da pessoa: %w", err)
	}
	for _, name := range names {
		if carriesSecret(text, saved[name]) {
			return fmt.Errorf("%w: o texto traz o valor de %s; tire-o e envie de novo", ErrInvalidInput, name)
		}
	}
	return nil
}

// minSecret é o menor valor que se procura: um curto apareceria num texto qualquer.
const minSecret = 8

// carriesSecret diz se o texto traz o segredo, como é ou em base64, também partido em
// linhas ou no meio de um texto maior.
func carriesSecret(text, secret string) bool {
	joined := func(s string) string {
		return strings.Join(strings.FieldsFunc(s, func(r rune) bool { return unicode.IsSpace(r) || r == '`' }), "")
	}
	text, raw := joined(text), joined(secret)
	if len(raw) < minSecret {
		return false
	}
	if strings.Contains(text, raw) {
		return true
	}
	text = strings.NewReplacer("-", "+", "_", "/").Replace(text)
	for before := range 3 { // o que vem antes do segredo muda o alinhamento
		code := base64.RawStdEncoding.EncodeToString(append(make([]byte, before), secret...))
		if strings.Contains(text, code[(before*8+5)/6:(before+len(secret))*8/6]) {
			return true
		}
	}
	return false
}

// ReviewerRoom diz se cabe a sandbox de um revisor, com a mesma conta de quando ela é
// criada: o time, que pode ser vazio, precisa ter verba, e precisa sobrar uma vaga além
// dela, da pessoa e do time. Sem lugar, NoRoom reconhece o erro. sure é como em Room.
func (s *Service) ReviewerRoom(ctx context.Context, ownerID, teamID string, sure bool) error {
	if err := s.checkTeamBudget(ctx, teamID, sure); err != nil {
		return err
	}
	limits, err := s.Limits(ctx)
	if err != nil {
		return err
	}
	quota := limits.quota(0)
	quota.Reserve = true
	list, err := s.store.ListSandboxes(ctx, OwnedBy(ownerID))
	if err != nil {
		return err
	}
	if err := quota.Check(len(list), countOn(list), countReserves(list)); err != nil {
		return err
	}
	b, err := s.teamBudget(ctx, teamID)
	if err != nil || b.Running == 0 {
		return err
	}
	if list, err = s.store.ListSandboxes(ctx, sharedWith(teamID)); err != nil {
		return err
	}
	team, err := s.store.GetTeam(ctx, teamID)
	if err != nil {
		return err
	}
	return quota.CheckTeam(team.Name, b.Running, countOn(list), countReserves(list))
}

// countReserves conta as ligadas que cedem a vaga.
func countReserves(list []Sandbox) int {
	n := 0
	for _, sb := range list {
		if sb.State.On() && sb.Pool != "" {
			n++
		}
	}
	return n
}

// Reviewers são as sandboxes de revisores que existem agora.
func (s *Service) Reviewers(ctx context.Context) ([]Sandbox, error) {
	return s.poolSandboxes(ctx, Sandbox.Reviewer)
}

// ReviewingSandbox devolve a sandbox de um revisor. O id vem do token conferido pelo
// Relay. ErrNotFound se ela não é de um.
func (s *Service) ReviewingSandbox(ctx context.Context, id string) (Sandbox, error) {
	sb, err := s.store.GetSandbox(ctx, id)
	if err != nil {
		return Sandbox{}, err
	}
	if !sb.Reviewer() {
		return Sandbox{}, ErrNotFound
	}
	owner, err := s.store.GetUser(ctx, sb.OwnerID)
	if err == nil {
		err = CheckOperator(owner)
	}
	return sb, err
}

// reviewerBlueprint é o blueprint sem o que um revisor não usa: a preparação, que baixaria
// dependências, o Docker, o navegador e a cópia do workspace, que pode ter o que não está
// no git.
func reviewerBlueprint(bp Blueprint) Blueprint {
	bp.Setup, bp.Docker, bp.Browser, bp.TemplateVolume = "", false, false, ""
	return bp
}

// reviewerSpec tira da sandbox do revisor o que é da pessoa.
func (s *Service) reviewerSpec(spec *provider.Spec, sb Sandbox, bp Blueprint, policy ReviewPolicy) {
	for _, name := range personalEnv {
		delete(spec.Env, name)
	}
	if text := JoinContext(s.cfg.OrgContext, bp.Context); text != "" {
		spec.Env["AGENTD_CONTEXT"] = text
	}
	if sb.reviewsFork() && !policy.ForkLogin.Value {
		spec.LoginVolume = ""
	}
}
