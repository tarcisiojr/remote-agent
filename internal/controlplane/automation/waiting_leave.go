package automation

import (
	"context"
	"errors"
	"fmt"

	cp "remote-agents/internal/controlplane"
)

// Este arquivo tira tarefas da fila sem começá-las: a pedido de uma pessoa, porque o prazo
// venceu ou porque o pedido deixou de valer. Quem tira e quem começa disputam a mesma troca
// de estado no banco, e só um ganha: a tarefa começa inteira ou não começa.

// ErrNotWaiting indica uma tarefa que já saiu da fila.
var ErrNotWaiting = fmt.Errorf("%w: a tarefa já começou ou já saiu da fila", cp.ErrConflict)

// waitingTask devolve a tarefa e o gatilho dela, se a pessoa puder fazer a ação nele: é o
// gatilho que diz de que time ela é.
func (a *Service) waitingTask(ctx context.Context, user cp.User, action cp.Action, id string) (cp.Task, cp.Trigger, error) {
	task, err := a.store.GetTask(ctx, id)
	if err != nil {
		return cp.Task{}, cp.Trigger{}, err
	}
	t, err := a.trigger(ctx, user, action, task.TriggerID)
	if err != nil {
		return cp.Task{}, cp.Trigger{}, err
	}
	if task.State != cp.TaskWaiting {
		return cp.Task{}, cp.Trigger{}, ErrNotWaiting
	}
	return task, t, nil
}

// triggerQueue são as tarefas do gatilho que esperam, se a pessoa puder fazer a ação nele.
func (a *Service) triggerQueue(ctx context.Context, user cp.User, action cp.Action, id string) (cp.Trigger, []cp.Task, error) {
	t, err := a.trigger(ctx, user, action, id)
	if err != nil {
		return cp.Trigger{}, nil, err
	}
	all, err := a.store.WaitingTasks(ctx)
	out := []cp.Task{}
	for _, task := range all {
		if task.TriggerID == id {
			out = append(out, task)
		}
	}
	return t, out, err
}

func canceledBy(user cp.User) leaving {
	return leaving{detail: "cancelada por " + user.Name, public: "alguém da equipe a cancelou"}
}

// CancelTask tira da fila, a pedido da pessoa, uma tarefa que espera.
func (a *Service) CancelTask(ctx context.Context, user cp.User, id string) error {
	task, t, err := a.waitingTask(ctx, user, cp.CancelTask, id)
	if err != nil {
		return err
	}
	out, err := a.take(ctx, user, task, canceledBy(user))
	if errors.Is(err, cp.ErrNotFound) {
		return ErrNotWaiting
	}
	if err != nil {
		return err
	}
	a.inBackground(func(ctx context.Context) { a.tellLeft(ctx, t, out, canceledBy(user)) })
	return nil
}

// CancelQueue tira da fila todas as tarefas de um gatilho e diz quantas saíram. A que
// começou neste instante continua.
func (a *Service) CancelQueue(ctx context.Context, user cp.User, triggerID string) (int, error) {
	t, tasks, err := a.triggerQueue(ctx, user, cp.CancelTask, triggerID)
	if err != nil {
		return 0, err
	}
	var gone []cp.Task
	defer func() {
		if len(gone) > 0 { // uma de cada vez: são muitas chamadas ao servidor de código
			a.inBackground(func(ctx context.Context) {
				for _, task := range gone {
					a.tellLeft(ctx, t, task, canceledBy(user))
				}
			})
		}
	}()
	for _, task := range tasks {
		out, err := a.take(ctx, user, task, canceledBy(user))
		if errors.Is(err, cp.ErrNotFound) {
			continue
		}
		if err != nil {
			return len(gone), err
		}
		gone = append(gone, out)
	}
	return len(gone), nil
}

// ConfirmTask deixa começar uma tarefa que voltou de um backup. Ela age com a conta do dono:
// só quem pode executar o gatilho confirma.
func (a *Service) ConfirmTask(ctx context.Context, user cp.User, id string) error {
	task, _, err := a.waitingTask(ctx, user, cp.RunTrigger, id)
	if err != nil {
		return err
	}
	_, err = a.confirm(ctx, user, task)
	return err
}

// ConfirmQueue é ConfirmTask para todas as de um gatilho, e diz quantas esperavam por isso.
func (a *Service) ConfirmQueue(ctx context.Context, user cp.User, triggerID string) (int, error) {
	_, tasks, err := a.triggerQueue(ctx, user, cp.RunTrigger, triggerID)
	n := 0
	for _, task := range tasks {
		ok, err := a.confirm(ctx, user, task)
		if err != nil {
			return n, err
		}
		if ok {
			n++
		}
	}
	return n, err
}

func (a *Service) confirm(ctx context.Context, user cp.User, task cp.Task) (bool, error) {
	ok, err := a.store.ConfirmWaiting(ctx, task.ID)
	if ok {
		a.svc.Audit(ctx, user, "task.confirm", task.ID, taskName(task))
	}
	return ok, err
}

// taskName identifica a tarefa na auditoria, sem o título, que é de quem escreveu a issue.
func taskName(task cp.Task) string {
	if task.IssueIID > 0 {
		return fmt.Sprintf("%s#%d", task.Project, task.IssueIID)
	}
	return task.Project
}

// expire tira da fila a tarefa que esperou demais.
func (a *Service) expire(ctx context.Context, t cp.Trigger, task cp.Task) {
	days := cp.WaitDaysOr(t.WaitDays)
	what := fmt.Sprintf("o prazo de espera, de %d dias, venceu", days)
	if days == 1 {
		what = "o prazo de espera, de 1 dia, venceu"
	}
	a.leave(ctx, cp.Platform, t, task, leaving{detail: what, public: what})
}

// leave tira a tarefa da fila e conta a quem interessa.
func (a *Service) leave(ctx context.Context, by cp.User, t cp.Trigger, task cp.Task, l leaving) {
	out, err := a.take(ctx, by, task, l)
	if err != nil {
		if !errors.Is(err, cp.ErrNotFound) {
			a.log.ErrorContext(ctx, "não foi possível tirar a tarefa da fila", "tarefa", task.ID, "erro", err)
		}
		return
	}
	a.tellLeft(ctx, t, out, l)
}

// take tira a tarefa da fila. Só quem recebe a tarefa conta o que houve: ErrNotFound, outro
// chegou antes.
func (a *Service) take(ctx context.Context, by cp.User, task cp.Task, l leaving) (cp.Task, error) {
	out, err := a.store.CancelWaiting(ctx, task.ID, l.detail)
	if err != nil {
		return cp.Task{}, err
	}
	out.Restored = task.Restored
	a.svc.Audit(ctx, by, "task.cancel", out.ID, taskName(out)+": "+l.detail)
	if by.ID != out.OwnerID {
		a.svc.NotifyTaskCanceled(out.OwnerID, out.Title, l.detail, out.IssueURL)
	}
	return out, nil
}

// tellLeft move o cartão e responde na issue. A resposta vem depois de a tarefa sair da
// fila: um reinício no meio pode calá-la, mas nunca repeti-la. A que voltou de um backup sai
// em silêncio: ela pode ter sido feita, e contada, depois da cópia.
func (a *Service) tellLeft(ctx context.Context, t cp.Trigger, task cp.Task, l leaving) {
	l.stays = l.stays || task.Restored
	a.changeCard(ctx, task, func(card *cp.FlowCard) string {
		switch {
		case l.stays:
			card.Stage = cp.StageFailed
			return ""
		case l.stage != "":
			return l.stage
		case card.Change: // o MR dela continua aberto
			return cp.StageReview
		}
		return cp.StageFailed
	})
	if task.Restored {
		return
	}
	a.tellIssue(ctx, task, func(t cp.Trigger) string {
		return "Esta tarefa saiu da fila sem começar: " + l.public + ". " + askAgain(t)
	})
}

// askAgain diz a quem lê a issue como pedir o trabalho outra vez.
func askAgain(t cp.Trigger) string {
	text := "Para pedir de novo, comente aqui"
	if t.Listen == cp.ListenMention {
		text += " começando com " + t.Mention
	}
	if t.Flow != nil {
		text += fmt.Sprintf(" ou leve o cartão de novo para “%s”", t.Flow.Stages[cp.StageQueue].Name)
	}
	return text + "."
}
