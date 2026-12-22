package automation

import (
	"context"
	"errors"
	"fmt"
	"slices"

	cp "remote-agents/internal/controlplane"
)

// Com o limite de sandboxes ligadas da pessoa cheio, a tarefa espera a vez em
// vez de falhar. O que falta dizer ao agente fica no banco: um reinício não
// perde a tarefa, nem o que chegou enquanto ela esperava.

// waits põe a tarefa na fila se foi o limite de ligadas que a impediu.
func (a *Service) waits(ctx context.Context, task cp.Task, prompt string, err error) bool {
	var full *cp.RunningLimitError
	var total *cp.SandboxLimitError
	detail := ""
	switch {
	case errors.As(err, &full):
		detail = fmt.Sprintf("esperando uma vaga: o limite é de %d sandboxes ligadas ao mesmo tempo", full.Limit)
	case errors.As(err, &total):
		// Fora do quadro, quem acionou está ali para remover uma e tentar de novo.
		if _, ok := a.flowOf(ctx, task); !ok {
			return false
		}
		detail = fmt.Sprintf("esperando uma vaga: o limite é de %d sandboxes por pessoa, e é preciso remover uma", total.Limit)
	default:
		return false
	}
	again := task.Pending != ""
	if again {
		prompt = "" // já está guardado
	}
	if err := a.store.WaitTask(ctx, task.ID, prompt, detail); err != nil {
		a.log.Error("não foi possível pôr a tarefa em espera", "tarefa", task.ID, "erro", err)
		return false
	}
	if !again {
		a.svc.Decided(ctx, cp.DecisionWait, "task.wait", task.ID, detail)
	}
	if !again && full != nil {
		a.svc.NotifyTaskWaiting(task.OwnerID, task.Title, full.Limit)
	} else if total != nil {
		a.tellQueue(task, detail)
	}
	a.changeCard(ctx, task, func(card *cp.FlowCard) string {
		card.Stage = cp.StageQueue // o cartão só anda quando ela começar
		return ""
	})
	return true
}

// StartWaiting começa as tarefas cuja vez chegou: uma por pessoa a cada rodada,
// na ordem da fila dela. Quem está sem vaga não atrasa as outras pessoas.
func (a *Service) StartWaiting(ctx context.Context) error {
	tasks, err := a.store.WaitingTasks(ctx)
	if err != nil {
		return err
	}
	var errs []error
	seen := map[string]bool{}
	a.queueTold.Range(func(owner, _ any) bool {
		if !slices.ContainsFunc(tasks, func(t cp.Task) bool { return t.OwnerID == owner }) {
			a.queueTold.Delete(owner)
		}
		return true
	})
	for _, task := range tasks {
		if seen[task.OwnerID] {
			continue
		}
		ready, err := a.hasRoom(ctx, task)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", task.ID, err))
			continue
		}
		if ready {
			seen[task.OwnerID] = true
			a.inBackground(func(ctx context.Context) { a.startWaiting(ctx, task) })
		} else if task.Detail == queueDetail {
			a.tellQueue(task, "você já está no limite de sandboxes ligadas")
		}
	}
	return errors.Join(errs...)
}

// hasRoom diz se a tarefa pode começar: há vaga, ou a sandbox dela já está
// ligada porque alguém a retomou.
func (a *Service) hasRoom(ctx context.Context, task cp.Task) (bool, error) {
	if task.SandboxID != "" {
		if sb, err := a.store.GetSandbox(ctx, task.SandboxID); err == nil && sb.State.On() {
			return true, nil
		}
	}
	return a.svc.HasSlot(ctx, task.OwnerID)
}

func (a *Service) startWaiting(ctx context.Context, waiting cp.Task) {
	defer a.lockTask(waiting.ID)()
	task, err := a.store.StartWaiting(ctx, waiting.ID)
	if err != nil {
		if !errors.Is(err, cp.ErrNotFound) { // outra rodada a levou
			a.log.Error("não foi possível tirar a tarefa da espera", "tarefa", waiting.ID, "erro", err)
		}
		return
	}
	t, err := a.store.GetTrigger(ctx, task.TriggerID)
	if err != nil {
		_ = a.fail(ctx, task, "", err)
		return
	}
	// Pode ter saído das listas, ou perdido a conta, na espera.
	if err := a.accounts.CheckTrigger(ctx, t); cp.AccountLost(err) {
		_ = a.fail(ctx, task, "", err)
		return
	} else if err != nil { // não deu para saber: tenta de novo na próxima rodada
		a.log.Warn("não foi possível conferir o repositório da tarefa em espera", "tarefa", task.ID, "erro", err)
		if err := a.store.WaitTask(ctx, task.ID, "", "esperando para conferir se o repositório está liberado"); err != nil {
			a.log.Error("não foi possível devolver a tarefa à espera", "tarefa", task.ID, "erro", err)
		}
		return
	}
	owner, err := a.owner(ctx, t)
	if err != nil {
		_ = a.fail(ctx, task, "", err)
		return
	}
	gone, err := a.sandboxGone(ctx, task)
	switch {
	case err != nil:
		_ = a.fail(ctx, task, "", err)
	case !gone:
		if err := a.reopen(ctx, owner, t, task, sessionName(task), task.Pending); err != nil && !a.waits(ctx, task, "", err) {
			_ = a.fail(ctx, task, "", err)
		}
	default:
		prompt := task.Pending
		if task.SandboxID != "" { // apagada com a conversa enquanto a tarefa esperava
			issue := IssueInput{Project: task.Project, IID: task.IssueIID, Title: task.Title, URL: task.IssueURL, Outsider: true}
			prompt = RestartPrompt(t, task, issue, prompt)
		}
		_ = a.run(ctx, owner, t, task, sessionName(task), prompt) // a falha já está na tarefa
	}
}
