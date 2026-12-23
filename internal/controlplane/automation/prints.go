package automation

import (
	"context"
	"errors"
	"fmt"

	cp "remote-agents/internal/controlplane"
)

// errPrintsOff é o gatilho que não deixa o agente publicar prints.
var errPrintsOff = &cp.BrowserError{Message: "o gatilho desta tarefa não deixa publicar prints; a pessoa pode publicá-los pela sessão"}

// checkPrints confere se o gatilho pode deixar o agente publicar prints.
func (a *Service) checkPrints(ctx context.Context, t cp.Trigger, p *cp.TriggerPrints) error {
	if t.IsTool() || t.IsSchedule() || t.RepoURL == "" {
		return fmt.Errorf("%w: só um gatilho de repositório publica prints", cp.ErrInvalidInput)
	}
	if server, ok := a.scm.ByID(t.Provider); !ok || server.Images == nil {
		return fmt.Errorf("%w: %s", cp.ErrInvalidInput, server.NoImages)
	}
	if p.Max == 0 {
		p.Max = cp.DefaultPrintPosts
	}
	if p.Max < 1 || p.Max > cp.MaxPrintPosts {
		return fmt.Errorf("%w: os prints por MR vão de 1 a %d", cp.ErrInvalidInput, cp.MaxPrintPosts)
	}
	policy, err := a.svc.PolicyFor(ctx, t.TeamID)
	if err == nil && !policy.Sandbox.PublishPrints.Value {
		err = fmt.Errorf("%w: as regras da organização ou do time não deixam o agente publicar prints", cp.ErrForbidden)
	}
	return err
}

// printTask é a tarefa da sandbox e o que o gatilho dela deixa publicar.
func (a *Service) printTask(ctx context.Context, sandboxID string) (cp.Task, cp.TriggerPrints, error) {
	task, err := a.IssueTask(ctx, sandboxID)
	if err != nil {
		return task, cp.TriggerPrints{}, err
	}
	t, err := a.store.GetTrigger(ctx, task.TriggerID)
	if err != nil {
		return task, cp.TriggerPrints{}, err
	}
	if t.Prints == nil {
		return task, cp.TriggerPrints{}, errPrintsOff
	}
	return task, *t.Prints, nil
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
// vez: desligá-lo vale também para as tarefas em curso.
func (a *Service) PublishPrint(ctx context.Context, sandboxID, session, printID, alt string) (cp.PrintPost, error) {
	task, allowed, err := a.printTask(ctx, sandboxID)
	if errors.Is(err, cp.ErrNotFound) {
		return cp.PrintPost{}, errPrintsOff
	}
	if err != nil {
		return cp.PrintPost{}, err
	}
	return a.svc.PublishAgentPrint(ctx, sandboxID, cp.AgentPrint{PrintID: printID, Alt: alt, Session: session, Branch: task.Branch, Max: allowed.Max})
}
