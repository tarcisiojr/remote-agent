package controlplane

import (
	"context"
	"errors"
	"fmt"
	"strings"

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
	policy, err := s.PolicyFor(ctx, sb.TeamID)
	if err != nil {
		return AgentLaunch{}, err
	}
	if sb.reviewsFork() && !policy.Review.ForkLogin.Value {
		return launch, nil
	}
	for _, name := range launch.agent.Env {
		if _, err := s.deliverSaved(ctx, owner, sb.ID, name); err != nil {
			return AgentLaunch{}, err
		}
	}
	return launch, nil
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
// dependências, o Docker e a cópia do workspace, que pode ter o que não está no git.
func reviewerBlueprint(bp Blueprint) Blueprint {
	bp.Setup, bp.Docker, bp.TemplateVolume = "", false, ""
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
