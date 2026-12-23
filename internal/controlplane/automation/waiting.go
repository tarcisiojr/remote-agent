package automation

import (
	"context"
	"errors"
	"fmt"
	"slices"

	cp "remote-agents/internal/controlplane"
)

// Sem lugar para mais uma sandbox (o limite da pessoa, a quota do time ou a verba dele),
// a tarefa espera a vez em vez de falhar. O que falta dizer ao agente fica no banco: um
// reinício não perde a tarefa, nem o que chegou enquanto ela esperava.

// waitDetail é o que a tarefa mostra enquanto espera pelo motivo err; vazio, ela não tem
// o que esperar.
func waitDetail(err error) string {
	var full *cp.RunningLimitError
	var total *cp.SandboxLimitError
	var team *cp.TeamRunningLimitError
	var budget *cp.TeamBudgetError
	switch {
	case errors.As(err, &full):
		return fmt.Sprintf("esperando uma vaga: o limite é de %s ao mesmo tempo", cp.OnCount(full.Limit))
	case errors.As(err, &total):
		return fmt.Sprintf("esperando uma vaga: o limite é de %d sandboxes por pessoa, e é preciso remover uma", total.Limit)
	case errors.As(err, &team):
		return fmt.Sprintf("esperando uma vaga no time: o limite dele é de %s ao mesmo tempo", cp.OnCount(team.Limit))
	case errors.As(err, &budget):
		return "esperando o orçamento do time: volta em " + budget.ReturnsText() + ", ou quando a administração aumentar"
	}
	return ""
}

// noRunningRoom diz se err é a falta de lugar para mais uma ligada. O limite de quantas a
// pessoa tem fica de fora: esperar não o resolve.
func noRunningRoom(err error) bool {
	var total *cp.SandboxLimitError
	return cp.NoRoom(err) && !errors.As(err, &total)
}

// waits põe a tarefa na fila se foi a falta de lugar que a impediu.
func (a *Service) waits(ctx context.Context, task cp.Task, prompt string, err error) bool {
	var full *cp.RunningLimitError
	var total *cp.SandboxLimitError
	var budget *cp.TeamBudgetError
	detail := waitDetail(err)
	if detail == "" {
		return false
	}
	if errors.As(err, &total) {
		// Fora do quadro, quem acionou está ali para remover uma e tentar de novo.
		if _, ok := a.flowOf(ctx, task); !ok {
			return false
		}
	}
	again := task.Pending != ""
	if again {
		prompt = "" // já está guardado
	}
	reason, _ := cp.WaitReason(err)
	if err := a.store.WaitTask(ctx, task.ID, cp.Wait{Pending: prompt, Detail: detail, Reason: reason}); err != nil {
		a.log.Error("não foi possível pôr a tarefa em espera", "tarefa", task.ID, "erro", err)
		return false
	}
	switch {
	case errors.As(err, &budget): // também na volta à fila: a verba acabou depois que ela saiu
		a.tellNoBudget(ctx, task, budget, detail)
	case !again:
		a.svc.Decided(ctx, cp.DecisionWait, "task.wait", task.ID, detail)
	}
	switch {
	case total != nil:
		a.tellQueue(task, err, detail)
	case again || budget != nil:
	case errors.As(err, &full):
		a.svc.NotifyTaskWaiting(task.OwnerID, task.Title, full.Limit)
	default:
		a.svc.NotifyTaskHeld(task.OwnerID, task.Title, detail)
	}
	a.changeCard(ctx, task, func(card *cp.FlowCard) string {
		card.Stage = cp.StageQueue // o cartão só anda quando ela começar
		return ""
	})
	return true
}

// tellNoBudget conta que a tarefa passou a esperar a verba do time, o que pode levar
// semanas: ao dono e, se ela veio de uma issue, nela. Uma vez por mês e por espera,
// mesmo que ela saia da fila e volte.
func (a *Service) tellNoBudget(ctx context.Context, task cp.Task, reached *cp.TeamBudgetError, detail string) {
	if task.BudgetTold != nil && !task.BudgetTold.Before(reached.Month) {
		return
	}
	first, err := a.store.MarkBudgetTold(ctx, task.ID, reached.Month)
	if err != nil {
		a.log.ErrorContext(ctx, "não foi possível registrar o aviso da espera pela verba", "tarefa", task.ID, "erro", err)
	}
	if !first { // na falha, a próxima rodada conta
		return
	}
	a.svc.Decided(ctx, cp.DecisionBudgetBlock, "task.wait", task.ID, detail)
	if _, ok := a.flowOf(ctx, task); ok {
		a.tellQueue(task, reached, detail)
	} else {
		a.svc.NotifyTaskHeld(task.OwnerID, task.Title, detail)
	}
	a.inBackground(func(ctx context.Context) { a.commentHeld(ctx, task) })
}

// commentHeld conta na issue que a tarefa está na fila. O motivo não vai: a issue pode
// ser pública.
func (a *Service) commentHeld(ctx context.Context, task cp.Task) {
	if task.IssueIID == 0 {
		return
	}
	t, err := a.store.GetTrigger(ctx, task.TriggerID)
	if err != nil || a.client(t) == nil {
		return
	}
	account, err := a.accounts.TriggerAccount(ctx, t)
	if err != nil {
		a.log.Warn("sem conta para contar na issue que a tarefa espera", "gatilho", t.ID, "erro", err)
		return
	}
	text := a.signed(ctx, t, account, a.noticeMark(ctx, t, task), "Esta tarefa está na fila e começa sozinha. O motivo da espera está no Remote Agents, em Configurações > Automação.", "")
	a.commentFailed(ctx, t, account, a.client(t).CommentIssue(ctx, account.BaseURL, account.Token, task.Project, task.IssueIID, text))
}

// StartWaiting começa as tarefas cuja vez chegou: uma por pessoa a cada rodada,
// na ordem da fila dela. Quem está sem vaga não atrasa as outras pessoas, e um time sem
// lugar não atrasa as tarefas da pessoa nos outros.
func (a *Service) StartWaiting(ctx context.Context) error {
	tasks, err := a.store.WaitingTasks(ctx)
	if err != nil {
		return err
	}
	var errs []error
	seen, rooms := map[string]bool{}, rooms{}
	a.queueTold.Range(func(key, _ any) bool {
		if !slices.ContainsFunc(tasks, func(t cp.Task) bool { return t.OwnerID == key.(queueNotice).owner }) {
			a.queueTold.Delete(key)
		}
		return true
	})
	for _, task := range tasks {
		if seen[task.OwnerID] {
			continue
		}
		held, err := a.held(ctx, task, rooms)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", task.ID, err))
			continue
		}
		if held != nil {
			errs = append(errs, a.keepWaiting(ctx, task, held))
			continue
		}
		seen[task.OwnerID] = true
		a.inBackground(func(ctx context.Context) { a.startWaiting(ctx, task) })
	}
	return errors.Join(errs...)
}

// rooms guarda a resposta de Room numa rodada, também quando ela falha: somar o gasto do
// time para cada tarefa da fila custaria caro.
type rooms map[roomKey]error

type roomKey struct {
	owner, team string
	sure        bool
}

// held diz o que ainda impede a tarefa de começar; nil, nada: há lugar, ou a sandbox dela
// já está ligada porque alguém a retomou.
func (a *Service) held(ctx context.Context, task cp.Task, known rooms) (held, err error) {
	teamID := ""
	sb, err := a.store.GetSandbox(ctx, task.SandboxID)
	switch {
	case err == nil && sb.State.On():
		return nil, nil
	case err == nil && sb.State != cp.StateDeleting:
		teamID = sb.TeamID
	case err != nil && !errors.Is(err, cp.ErrNotFound):
		return nil, err
	default: // vai nascer outra, no time do gatilho
		t, err := a.store.GetTrigger(ctx, task.TriggerID)
		if err != nil && !errors.Is(err, cp.ErrNotFound) { // apagado: começar diz o que houve
			return nil, err
		}
		teamID = t.TeamID
	}
	// A que esperava a verba continua na fila se não dá para saber quanto foi gasto.
	key := roomKey{task.OwnerID, teamID, task.BudgetTold != nil}
	room, ok := known[key]
	if !ok {
		room = a.svc.Room(ctx, key.owner, key.team, key.sure)
		known[key] = room
	}
	if room != nil && !cp.NoRoom(room) {
		return nil, room
	}
	return room, nil
}

// keepWaiting deixa a tarefa na fila e troca o motivo que ela mostra, se ele mudou.
func (a *Service) keepWaiting(ctx context.Context, task cp.Task, held error) error {
	var full *cp.RunningLimitError
	board := task.Detail == queueDetail
	if board && errors.As(held, &full) {
		a.tellQueue(task, held, "você já está no limite de sandboxes ligadas")
		return nil
	}
	detail := waitDetail(held)
	changed := detail != task.Detail
	if changed {
		won, err := a.store.SetWaitingDetail(ctx, task.ID, task.Detail, detail)
		if err != nil || !won {
			return err
		}
	}
	var budget *cp.TeamBudgetError
	if errors.As(held, &budget) {
		a.tellNoBudget(ctx, task, budget, detail)
	} else if board && changed {
		a.tellQueue(task, held, detail)
	}
	return nil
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
		if err := a.store.WaitTask(ctx, task.ID, cp.Wait{Detail: "esperando para conferir se o repositório está liberado"}); err != nil {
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
