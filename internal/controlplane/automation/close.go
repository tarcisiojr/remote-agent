package automation

import (
	"context"
	"errors"
	"fmt"
	"time"

	cp "remote-agents/internal/controlplane"
)

// CloseInput é um MR fechado, com ou sem merge.
type CloseInput struct {
	Project string
	MRIID   int
	URL     string
	Branch  string
	Merged  bool
	Author  string // quem fechou
}

// HandleClose encerra a tarefa cujo MR foi aceito. Se ele foi recusado, avisa o
// agente. Devolve ErrNotFound quando o MR não é de uma tarefa do gatilho.
func (a *Service) HandleClose(ctx context.Context, t cp.Trigger, in CloseInput) error {
	// Vale para qualquer sandbox da pessoa, mesmo sem tarefa deste gatilho.
	state := cp.LinkClosed
	if in.Merged {
		state = cp.LinkMerged
	}
	if err := a.store.SetLinkState(ctx, t.OwnerID, in.URL, state); err != nil {
		return err
	}
	if in.Branch == "" {
		return cp.ErrNotFound
	}
	task, err := a.store.FindTaskByBranch(ctx, t.ID, in.Branch)
	if err != nil {
		return err
	}
	owner, err := a.owner(ctx, t)
	if err != nil {
		return err
	}
	if in.Merged {
		// Quem fez o merge já tem permissão de escrita no repositório, e concluir
		// não dá ordem nenhuma ao agente.
		if err := a.store.UpdateTask(ctx, task.ID, "", "", cp.TaskDone, ""); err != nil {
			return err
		}
		a.closeChange(ctx, task, true)
		a.svc.Audit(ctx, owner, "task.done", task.ID, fmt.Sprintf("%s, MR %d aceito por %s", in.Project, in.MRIID, in.Author))
		return nil
	}
	if _, err := a.authorize(ctx, t, in.Author); err != nil {
		return err
	}
	if err := a.countNote(ctx, task.ID); err != nil {
		return err
	}
	if err := a.store.SetTaskAsk(ctx, task.ID, cp.TaskAsk{By: in.Author, How: cp.AskedByComment}); err != nil {
		return err
	}
	a.closeChange(ctx, task, false)
	a.svc.Audit(ctx, owner, "task.rejected", task.ID, fmt.Sprintf("%s, MR %d fechado sem merge por %s", in.Project, in.MRIID, in.Author))
	a.inBackground(func(ctx context.Context) {
		note := NoteInput{Project: in.Project, MRIID: in.MRIID, IssueIID: task.IssueIID, Author: in.Author, Outsider: true}
		if err := a.deliver(ctx, owner, t, task, note, rejectedPrompt(in, task)); err != nil {
			a.log.Error("não foi possível avisar o agente do MR recusado", "tarefa", task.ID, "erro", err)
		}
	})
	return nil
}

// Reconcile encerra as tarefas que um reinício pegou ainda abrindo: quem as
// abria não existe mais, e elas ficariam em andamento para sempre. A sandbox em
// que o agente não chegou a começar é apagada, para a tarefa poder recomeçar.
func (a *Service) Reconcile(ctx context.Context) error {
	tasks, err := a.store.StartingTasks(ctx)
	if err != nil {
		return err
	}
	var errs []error
	for _, task := range tasks {
		if task.Session == "" && task.SandboxID != "" {
			if owner, err := a.store.GetUser(ctx, task.OwnerID); err == nil {
				a.discard(ctx, owner, task.SandboxID)
			}
		}
		if a.endAsked(ctx, task) {
			continue
		}
		if task.Pending != "" { // esperava uma vaga: volta para a fila, no mesmo lugar
			errs = append(errs, a.store.WaitTask(ctx, task.ID, cp.Wait{Detail: "esperando uma vaga"}))
			continue
		}
		errs = append(errs, a.store.UpdateTask(ctx, task.ID, "", "", cp.TaskFailed, "a plataforma reiniciou antes de o agente começar; acione de novo"))
		a.inBackground(func(ctx context.Context) { a.stageFailed(ctx, task) })
	}
	return errors.Join(append(errs, a.endLeft(ctx), a.recoverReviews(ctx), a.recoverFixes(ctx))...)
}

// SweepDone suspende as sandboxes das tarefas concluídas e apaga as que ninguém
// retomou a tempo. Comentar na issue retoma a tarefa, e ela deixa de ser
// concluída.
func (a *Service) SweepDone(ctx context.Context) error {
	policies, err := a.svc.Policies(ctx)
	if err != nil {
		return err
	}
	tasks, err := a.store.DoneTasks(ctx)
	if err != nil {
		return err
	}
	var errs []error
	for _, task := range tasks {
		sb, err := a.store.GetSandbox(ctx, task.SandboxID)
		if err == nil {
			err = a.svc.Retire(ctx, sb, policies(sb.TeamID))
		}
		if err != nil && !errors.Is(err, cp.ErrNotFound) {
			errs = append(errs, fmt.Errorf("%s: %w", task.SandboxID, err))
		}
	}
	return errors.Join(errs...)
}

// Watch executa as tarefas agendadas, acompanha os quadros, as revisões e o CI, começa as que esperavam
// uma vaga e limpa as concluídas a cada interval até ctx terminar.
func (a *Service) Watch(ctx context.Context, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := a.RunDue(ctx, time.Now()); err != nil && ctx.Err() == nil {
				a.log.Warn("execução das tarefas agendadas falhou", "erro", err)
			}
			if err := a.PollBoards(ctx, time.Now()); err != nil && ctx.Err() == nil {
				a.log.Warn("os quadros não foram consultados", "erro", err)
			}
			if err := a.PlaceDue(ctx); err != nil && ctx.Err() == nil {
				a.log.Warn("os cartões atrasados não foram movidos", "erro", err)
			}
			if err := a.StartWaiting(ctx); err != nil && ctx.Err() == nil {
				a.log.Warn("as tarefas em espera não começaram", "erro", err)
			}
			if err := a.Reviews(ctx); err != nil && ctx.Err() == nil {
				a.log.Warn("as revisões não foram acompanhadas", "erro", err)
			}
			if err := a.Fixes(ctx); err != nil && ctx.Err() == nil {
				a.log.Warn("o CI das tarefas não foi conferido", "erro", err)
			}
			if err := a.SweepDone(ctx); err != nil && ctx.Err() == nil {
				a.log.Warn("limpeza das tarefas concluídas falhou", "erro", err)
			}
			if err := a.KeepWarm(ctx); err != nil && ctx.Err() == nil {
				a.log.Warn("as reservas dos gatilhos não foram repostas", "erro", err)
			}
		}
	}
}
