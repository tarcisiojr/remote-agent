package controlplane

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// CloseInput é um MR fechado, com ou sem merge.
type CloseInput struct {
	Project string
	MRIID   int
	Branch  string
	Merged  bool
	Author  string // quem fechou
}

// HandleClose encerra a tarefa cujo MR foi aceito. Se ele foi recusado, avisa o
// agente. Devolve ErrNotFound quando o MR não é de uma tarefa do gatilho.
func (a *Automation) HandleClose(ctx context.Context, t Trigger, in CloseInput) error {
	if in.Branch == "" {
		return ErrNotFound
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
		if err := a.store.UpdateTask(ctx, task.ID, "", "", TaskDone, ""); err != nil {
			return err
		}
		a.svc.Audit(ctx, owner, "task.done", task.ID, fmt.Sprintf("%s, MR %d aceito por %s", in.Project, in.MRIID, in.Author))
		return nil
	}
	if _, err := a.authorize(ctx, t, in.Author); err != nil {
		return err
	}
	if !a.countNote(task.ID) {
		return fmt.Errorf("%w: limite de %d avisos por hora nesta tarefa", ErrNoteIgnored, maxNotesPerHour)
	}
	a.svc.Audit(ctx, owner, "task.rejected", task.ID, fmt.Sprintf("%s, MR %d fechado sem merge por %s", in.Project, in.MRIID, in.Author))
	a.wg.Add(1)
	go func() {
		defer a.wg.Done()
		ctx, cancel := context.WithTimeout(context.Background(), a.ReadyTimeout+time.Minute)
		defer cancel()
		note := NoteInput{Project: in.Project, MRIID: in.MRIID, IssueIID: task.IssueIID, Author: in.Author, Outsider: true}
		if err := a.deliver(ctx, owner, t, task, note, rejectedPrompt(in, task)); err != nil {
			a.log.Error("não foi possível avisar o agente do MR recusado", "tarefa", task.ID, "erro", err)
		}
	}()
	return nil
}

func rejectedPrompt(in CloseInput, task Task) string {
	end := "Termine com um resumo."
	if task.IssueIID > 0 {
		end = fmt.Sprintf("Responda na issue #%d com a ferramenta comment_issue, em poucas linhas, e termine.", task.IssueIID)
	}
	return fmt.Sprintf("O MR/PR %d, do branch %s, foi fechado sem merge por %s. Reveja os comentários que você recebeu sobre ele. "+
		"Se explicarem o motivo, diga o que mudaria; se não, pergunte o que faltou. "+
		"Não abra outro MR nem envie código antes de receber uma instrução nova. %s", in.MRIID, in.Branch, in.Author, end)
}

// SweepDone suspende as sandboxes das tarefas concluídas e apaga as que ninguém
// retomou em DoneKeep. Comentar na issue retoma a tarefa, e ela deixa de ser
// concluída.
func (a *Automation) SweepDone(ctx context.Context) error {
	tasks, err := a.store.DoneTasks(ctx)
	if err != nil {
		return err
	}
	var errs []error
	for _, task := range tasks {
		sb, err := a.store.GetSandbox(ctx, task.SandboxID)
		if err == nil {
			err = a.svc.retire(ctx, sb, a.DoneIdle, a.DoneKeep)
		}
		if err != nil && !errors.Is(err, ErrNotFound) {
			errs = append(errs, fmt.Errorf("%s: %w", task.SandboxID, err))
		}
	}
	return errors.Join(errs...)
}

// retire dá o próximo passo para liberar uma sandbox que já cumpriu o papel.
func (s *Service) retire(ctx context.Context, sb Sandbox, idle, keep time.Duration) error {
	if sb.State == StateSuspended && s.now().Sub(sb.UpdatedAt) > keep {
		return s.Delete(ctx, platformUser, sb.ID)
	}
	if sb.State != StateRunning || s.live == nil {
		return nil
	}
	live, err := s.live.List(ctx)
	if err != nil {
		return err
	}
	for _, l := range live {
		if l.ID == sb.ID && idleSince(sb, l, s.now().Add(-idle)) {
			_, err := s.suspend(ctx, platformUser, sb.ID, "sandbox.suspend_done")
			return err
		}
	}
	return nil
}

// Watch cuida das tarefas a cada interval até ctx terminar.
func (a *Automation) Watch(ctx context.Context, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := a.SweepDone(ctx); err != nil && ctx.Err() == nil {
				a.log.Warn("limpeza das tarefas concluídas falhou", "erro", err)
			}
		}
	}
}
