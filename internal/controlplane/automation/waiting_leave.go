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

// waitingTask devolve a tarefa, se a pessoa puder fazer a ação no gatilho dela: é ele que diz
// de que time ela é.
func (a *Service) waitingTask(ctx context.Context, user cp.User, action cp.Action, id string) (cp.Task, error) {
	task, err := a.store.GetTask(ctx, id)
	if err != nil {
		return cp.Task{}, err
	}
	if _, err := a.trigger(ctx, user, action, task.TriggerID); err != nil {
		return cp.Task{}, err
	}
	if task.State != cp.TaskWaiting {
		return cp.Task{}, ErrNotWaiting
	}
	return task, nil
}

// triggerQueue são as tarefas do gatilho que esperam, se a pessoa puder fazer a ação nele.
func (a *Service) triggerQueue(ctx context.Context, user cp.User, action cp.Action, id string) ([]cp.Task, error) {
	if _, err := a.trigger(ctx, user, action, id); err != nil {
		return nil, err
	}
	all, err := a.store.WaitingTasks(ctx)
	out := []cp.Task{}
	for _, task := range all {
		if task.TriggerID == id {
			out = append(out, task)
		}
	}
	return out, err
}

func canceledBy(user cp.User) leaving {
	return leaving{detail: "cancelada por " + user.Name, public: "alguém da equipe a cancelou"}
}

// CancelTask tira da fila, a pedido da pessoa, uma tarefa que espera.
func (a *Service) CancelTask(ctx context.Context, user cp.User, id string) error {
	task, err := a.waitingTask(ctx, user, cp.CancelTask, id)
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
	a.tellCanceled(user, []cp.Task{out})
	return nil
}

// CancelQueue tira da fila todas as tarefas de um gatilho e diz quantas saíram. A que
// começou neste instante continua.
func (a *Service) CancelQueue(ctx context.Context, user cp.User, triggerID string) (int, error) {
	tasks, err := a.triggerQueue(ctx, user, cp.CancelTask, triggerID)
	if err != nil {
		return 0, err
	}
	var gone []cp.Task
	defer func() {
		if len(gone) > 0 {
			a.tellCanceled(user, gone)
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

// tellCanceled conta em segundo plano as que a pessoa tirou da fila. A etapa de todas é
// gravada antes de a primeira chamar o servidor de código, e os comentários saem um de cada
// vez.
func (a *Service) tellCanceled(user cp.User, tasks []cp.Task) {
	l := canceledBy(user)
	a.inBackground(func(ctx context.Context) {
		for _, task := range tasks {
			a.settleCard(ctx, task, l)
		}
		for _, task := range tasks {
			unlock := a.lockTask(task.ID)
			a.commentLeft(ctx, task, l)
			unlock()
		}
	})
}

// ConfirmTask deixa começar uma tarefa que voltou de um backup. Ela age com a conta do dono:
// só quem pode executar o gatilho confirma.
func (a *Service) ConfirmTask(ctx context.Context, user cp.User, id string) error {
	task, err := a.waitingTask(ctx, user, cp.RunTrigger, id)
	if err != nil {
		return err
	}
	_, err = a.confirm(ctx, user, task)
	return err
}

// ConfirmQueue é ConfirmTask para todas as de um gatilho, e diz quantas esperavam por isso.
func (a *Service) ConfirmQueue(ctx context.Context, user cp.User, triggerID string) (int, error) {
	tasks, err := a.triggerQueue(ctx, user, cp.RunTrigger, triggerID)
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
	defer a.lockTask(task.ID)()
	a.leave(ctx, cp.Platform, task, leaving{detail: what, public: what})
}

// leave tira a tarefa da fila e conta a quem interessa. Quem chama tem a trava dela.
func (a *Service) leave(ctx context.Context, by cp.User, task cp.Task, l leaving) {
	out, err := a.take(ctx, by, task, l)
	if err != nil {
		if !errors.Is(err, cp.ErrNotFound) {
			a.log.ErrorContext(ctx, "não foi possível tirar a tarefa da fila", "tarefa", task.ID, "erro", err)
		}
		return
	}
	a.settleCard(ctx, out, l)
	a.commentLeft(ctx, out, l)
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

// stillLeft diz se a saída que task registra ainda é a última coisa que houve com ela: a
// pessoa pode ter pedido o trabalho de novo antes de a saída ser contada.
func (a *Service) stillLeft(ctx context.Context, task cp.Task) bool {
	now, err := a.store.GetTask(ctx, task.ID)
	if err != nil {
		if !errors.Is(err, cp.ErrNotFound) {
			a.log.ErrorContext(ctx, "não foi possível reler a tarefa que saiu da fila", "tarefa", task.ID, "erro", err)
		}
		return false
	}
	return now.State == cp.TaskCanceled && now.UpdatedAt.Equal(task.UpdatedAt) && lastAsk(now).Equal(lastAsk(task)) && now.RequestedBy == task.RequestedBy
}

// settleCard tira da fila o cartão da tarefa que saiu dela. A etapa é gravada antes de o
// cartão ser movido: um reinício não a perde. A tarefa é relida com o cartão preso, e quem a
// pede de novo muda a tarefa antes dele: um aviso atrasado não desfaz o pedido novo.
func (a *Service) settleCard(ctx context.Context, task cp.Task, l leaving) {
	a.changeCard(ctx, task, func(card *cp.FlowCard) string {
		switch {
		case !a.stillLeft(ctx, task):
			return ""
		case l.stays || task.Restored:
			card.Stage = cp.StageFailed
			return ""
		case l.stage != "":
			return l.stage
		case card.Change: // o MR dela continua aberto
			return cp.StageReview
		}
		return cp.StageFailed
	})
}

// commentLeft responde na issue. A resposta vem depois de a tarefa sair da fila: um reinício
// no meio pode calá-la, mas nunca repeti-la. A que voltou de um backup sai em silêncio: ela
// pode ter sido feita, e contada, depois da cópia. Quem chama tem a trava da tarefa.
func (a *Service) commentLeft(ctx context.Context, task cp.Task, l leaving) {
	if task.Restored || !a.stillLeft(ctx, task) {
		return
	}
	what := "sem começar"
	if task.How == cp.AskedToGoOn {
		what = "antes de o agente continuar"
	}
	a.tellIssue(ctx, task, func(t cp.Trigger) string {
		return "Esta tarefa saiu da fila " + what + ": " + l.public + ". " + askAgain(t)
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
