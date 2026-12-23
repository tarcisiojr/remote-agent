package automation

import (
	"context"
	"errors"
	"fmt"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/scm"
)

// errPrintsOff é o gatilho que não deixa o agente publicar prints.
var errPrintsOff = &cp.BrowserError{Message: "o gatilho desta tarefa não deixa publicar prints; a pessoa pode publicá-los pela sessão"}

// errPrintsRepo é o gatilho sem um MR em que publicar.
var errPrintsRepo = fmt.Errorf("%w: só um gatilho de repositório publica prints", cp.ErrInvalidInput)

// checkPrints confere se o gatilho pode deixar o agente publicar prints, com a conta dele, e se
// a pessoa leu quem verá as imagens hoje.
func (a *Service) checkPrints(ctx context.Context, t cp.Trigger, p *cp.TriggerPrints) error {
	if t.IsTool() || t.IsSchedule() || t.RepoURL == "" {
		return errPrintsRepo
	}
	if p.Max == 0 {
		p.Max = cp.DefaultPrintPosts
	}
	if p.Max < 1 || p.Max > cp.MaxPrintPosts {
		return fmt.Errorf("%w: os prints por MR vão de 1 a %d", cp.ErrInvalidInput, cp.MaxPrintPosts)
	}
	policy, err := a.svc.PolicyFor(ctx, t.TeamID)
	if err != nil {
		return err
	}
	if !policy.Sandbox.PublishPrints.Value {
		return fmt.Errorf("%w: as regras da organização ou do time não deixam o agente publicar prints", cp.ErrForbidden)
	}
	now, err := a.printAudience(ctx, t)
	if err != nil {
		return err
	}
	if p.Audience == "" {
		return fmt.Errorf("%w: as imagens serão vistas por %s; para confirmar, envie prints.audience como %q", cp.ErrInvalidInput, now.Audience.Who(), now.Audience)
	}
	if p.Audience != now.Audience {
		return fmt.Errorf("%w: as imagens seriam vistas por %s, e não foi isso que você leu; confira de novo", cp.ErrConflict, now.Audience.Who())
	}
	return nil
}

// PrintAudience é quem veria os prints que o agente publicasse no repositório do gatilho.
type PrintAudience struct {
	Audience scm.Audience `json:"audience"`
}

func (a *Service) printAudience(ctx context.Context, t cp.Trigger) (PrintAudience, error) {
	server, ok := a.scm.ByID(t.Provider)
	if !ok || server.Images == nil {
		return PrintAudience{}, fmt.Errorf("%w: %s", cp.ErrInvalidInput, server.NoImages)
	}
	account, err := a.accounts.TriggerAccount(ctx, t)
	if err != nil {
		return PrintAudience{}, err
	}
	project, err := scm.ProjectPath(t.RepoURL, account.BaseURL)
	if err != nil {
		return PrintAudience{}, fmt.Errorf("%w: %w", cp.ErrInvalidInput, err)
	}
	audience, err := server.Images.ImageAudience(ctx, account.BaseURL, account.Token, project)
	if err != nil {
		return PrintAudience{}, &cp.SCMError{Provider: server.ID, Err: err}
	}
	return PrintAudience{audience}, nil
}

// TriggerPrintAudience diz a quem pode mudar o gatilho quem veria os prints dele.
func (a *Service) TriggerPrintAudience(ctx context.Context, user cp.User, id string) (PrintAudience, error) {
	t, err := a.trigger(ctx, user, cp.EditTrigger, id)
	if err != nil {
		return PrintAudience{}, err
	}
	if err := a.checkToken(ctx, user, t); err != nil {
		return PrintAudience{}, err
	}
	if t.IsTool() || t.IsSchedule() {
		return PrintAudience{}, errPrintsRepo
	}
	return a.printAudience(ctx, t)
}

// NewPrintAudience diz o mesmo antes de o gatilho existir, com a conta que ele usaria.
func (a *Service) NewPrintAudience(ctx context.Context, user cp.User, repoURL, teamID, connectionID string) (PrintAudience, error) {
	if err := cp.CheckUse(user, teamID); err != nil {
		return PrintAudience{}, err
	}
	if repoURL == "" {
		return PrintAudience{}, errPrintsRepo
	}
	conn, err := cp.BindConnection(ctx, a.accounts, cp.RepoUse{OwnerID: user.ID, TeamID: teamID, ConnectionID: connectionID, RepoURL: repoURL, New: true, Unattended: true})
	if err != nil {
		return PrintAudience{}, err
	}
	provider, err := a.providerOf(conn, repoURL)
	if err != nil {
		return PrintAudience{}, err
	}
	return a.printAudience(ctx, cp.Trigger{Provider: provider, OwnerID: user.ID, TeamID: teamID, RepoURL: repoURL, ConnectionID: conn.ID})
}

// printTask é a tarefa da sandbox e o gatilho dela, que precisa deixar publicar.
func (a *Service) printTask(ctx context.Context, sandboxID string) (cp.Task, cp.Trigger, error) {
	task, err := a.IssueTask(ctx, sandboxID)
	if err != nil {
		return task, cp.Trigger{}, err
	}
	t, err := a.store.GetTrigger(ctx, task.TriggerID)
	if err == nil && t.Prints == nil {
		err = errPrintsOff
	}
	return task, t, err
}

// PublishesPrints diz se o agente da sandbox recebe a ferramenta de publicar prints.
func (a *Service) PublishesPrints(ctx context.Context, sandboxID string) bool {
	if _, _, err := a.printTask(ctx, sandboxID); err != nil {
		return false
	}
	sb, err := a.store.GetSandbox(ctx, sandboxID)
	if err != nil {
		return false
	}
	allowed, err := a.svc.PublishesPrints(ctx, sb)
	return err == nil && allowed.Value
}

// PublishPrint põe no MR da tarefa um print da sessão que pede. O gatilho é conferido a cada
// passo: desligá-lo vale também para as tarefas em curso, e no meio de um envio.
func (a *Service) PublishPrint(ctx context.Context, sandboxID, session, printID, alt string) (cp.PrintPost, error) {
	task, t, err := a.printTask(ctx, sandboxID)
	if errors.Is(err, cp.ErrNotFound) {
		return cp.PrintPost{}, errPrintsOff
	}
	if err != nil {
		return cp.PrintPost{}, err
	}
	allows := func(ctx context.Context) (cp.TriggerPrints, error) {
		if t, err = a.store.GetTrigger(ctx, task.TriggerID); err != nil {
			return cp.TriggerPrints{}, err
		}
		if t.Prints == nil {
			return cp.TriggerPrints{}, errPrintsOff
		}
		return *t.Prints, nil
	}
	post, err := a.svc.PublishAgentPrint(ctx, sandboxID, cp.AgentPrint{PrintID: printID, Alt: alt, Session: session, Branch: task.Branch, Allows: allows})
	if errors.Is(err, cp.ErrPrintAudience) {
		return post, a.stopPrints(context.WithoutCancel(ctx), t)
	}
	return post, err
}

// stopPrints desliga a opção do gatilho cujo projeto ficou mais aberto do que a pessoa leu ao
// ligá-la. Para religar, ela lê quem vê as imagens agora.
func (a *Service) stopPrints(ctx context.Context, t cp.Trigger) error {
	const why = "o repositório ficou mais aberto do que quando isto foi ligado"
	if err := a.store.SetTriggerPrints(ctx, t.ID, nil); err != nil {
		return err
	}
	a.svc.Audit(ctx, cp.User{ID: "platform", Name: "Plataforma"}, "trigger.prints", t.ID, "a plataforma desligou a publicação de prints: "+why)
	a.svc.NotifyPrintsStopped(t, why)
	return &cp.BrowserError{Message: why + ". A plataforma desligou a publicação de prints e avisou a pessoa; não publique a imagem por outro caminho"}
}
