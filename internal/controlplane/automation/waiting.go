package automation

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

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
	if err := a.store.WaitTask(ctx, task.ID, cp.Wait{Pending: prompt, Detail: detail, Reason: reason, GoesOn: task.How == cp.AskedToGoOn}); err != nil {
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
	a.tellIssue(ctx, task, func(cp.Trigger) string {
		return "Esta tarefa está na fila e começa sozinha. O motivo da espera está no Remote Agents, em Configurações > Automação."
	})
}

// tellIssue publica na issue da tarefa, se ela tem uma, um aviso da plataforma.
func (a *Service) tellIssue(ctx context.Context, task cp.Task, text func(t cp.Trigger) string) {
	if task.IssueIID == 0 {
		return
	}
	t, err := a.store.GetTrigger(ctx, task.TriggerID)
	if err != nil || a.client(t) == nil {
		return
	}
	account, err := a.accounts.TriggerAccount(ctx, t)
	if err != nil {
		a.log.Warn("sem conta para contar na issue da tarefa", "gatilho", t.ID, "erro", err)
		return
	}
	full := a.signed(ctx, t, account, a.noticeMark(ctx, t, task), text(t), "")
	a.commentFailed(ctx, t, account, a.client(t).CommentIssue(ctx, account.BaseURL, account.Token, task.Project, task.IssueIID, full))
}

// StartWaiting começa as tarefas cuja vez chegou, na ordem de cp.FairOrder: uma por pessoa
// a cada rodada, e só as que ainda cabem no time. Quem está sem vaga não atrasa as outras
// pessoas, e um time sem lugar não atrasa as tarefas da pessoa nos outros. As que passaram
// do prazo saem da fila.
func (a *Service) StartWaiting(ctx context.Context) error {
	tasks, err := a.store.WaitingTasks(ctx)
	if err != nil {
		return err
	}
	a.forgetWaits(tasks)
	if len(tasks) == 0 {
		return nil
	}
	triggers, err := a.queueTriggers(ctx, cp.Everything)
	if err != nil {
		return err
	}
	var errs []error
	// Só entra na ordem quem pode ser tentada agora: a que não pode gastaria a vez do gatilho.
	now, known := time.Now(), rooms{}
	ready, places := []cp.Task{}, map[string]place{}
	for _, task := range tasks {
		t := triggers[task.TriggerID]
		_, trying := a.trying.Load(task.ID)
		if !trying && deadline(task, t).Before(now) {
			a.inBackground(func(ctx context.Context) { a.expire(ctx, t, task) })
			continue
		}
		if task.Restored || !trying && a.checkedSoon(task.ID, now) {
			continue
		}
		place, err := a.place(ctx, task, t.TeamID)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", task.ID, err))
			continue
		}
		if !place.on && !trying {
			held, err := a.held(ctx, task, place.team, known)
			if err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", task.ID, err))
				continue
			}
			if held != nil {
				errs = append(errs, a.keepWaiting(ctx, task, held))
				continue
			}
		}
		ready, places[task.ID] = append(ready, task), place
	}
	seen, slots := map[string]bool{}, teamSlots{}
	for _, task := range cp.FairOrder(ready, func(id string) *time.Time { return triggers[id].TurnAt }) {
		if seen[task.OwnerID] {
			continue
		}
		if place := places[task.ID]; !place.on {
			if ok, err := slots.take(ctx, a.svc, place.team); err != nil || !ok {
				errs = append(errs, err)
				continue
			}
		}
		seen[task.OwnerID] = true
		if _, trying := a.trying.LoadOrStore(task.ID, true); trying { // a rodada anterior ainda a confere, e o lugar é dela
			continue
		}
		a.inBackground(func(ctx context.Context) {
			defer a.trying.Delete(task.ID)
			a.startWaiting(ctx, task)
		})
	}
	return errors.Join(errs...)
}

// forgetWaits esquece o que se guardou de quem não espera mais.
func (a *Service) forgetWaits(tasks []cp.Task) {
	a.queueTold.Range(func(key, _ any) bool {
		if !slices.ContainsFunc(tasks, func(t cp.Task) bool { return t.OwnerID == key.(queueNotice).owner }) {
			a.queueTold.Delete(key)
		}
		return true
	})
	a.checks.Range(func(key, _ any) bool {
		if !slices.ContainsFunc(tasks, func(t cp.Task) bool { return t.ID == key.(string) }) {
			a.checks.Delete(key)
		}
		return true
	})
}

// queueTriggers são os gatilhos e agendamentos do alcance, pelo id.
func (a *Service) queueTriggers(ctx context.Context, reach cp.Reach) (map[string]cp.Trigger, error) {
	list, err := a.store.ListTriggers(ctx, reach)
	out := make(map[string]cp.Trigger, len(list))
	for _, t := range list {
		out[t.ID] = t
	}
	return out, err
}

// deadline é até quando a tarefa espera na fila.
func deadline(task cp.Task, t cp.Trigger) time.Time {
	return task.Since.AddDate(0, 0, cp.WaitDaysOr(t.WaitDays))
}

// teamSlots são as vagas que restam em cada time durante uma rodada: sem descontar as que
// ela já deu, várias tarefas sairiam da fila para disputar a mesma.
type teamSlots map[string]*int

// take ocupa uma vaga do time. Sem quota, sempre há.
func (s teamSlots) take(ctx context.Context, svc *cp.Service, teamID string) (bool, error) {
	if teamID == "" {
		return true, nil
	}
	free, ok := s[teamID]
	if !ok {
		n, limited, err := svc.TeamSlots(ctx, teamID)
		if err != nil {
			return false, err
		}
		if limited {
			free = &n
		}
		s[teamID] = free
	}
	if free == nil {
		return true, nil
	}
	*free--
	return *free >= 0, nil
}

// rooms guarda a resposta de Room numa rodada, também quando ela falha: somar o gasto do
// time para cada tarefa da fila custaria caro.
type rooms map[roomKey]error

type roomKey struct {
	owner, team string
	sure        bool
}

// place é onde a tarefa vai trabalhar: a sandbox dela já ligada, porque alguém a retomou,
// ou uma que ainda precisa de lugar no time.
type place struct {
	on   bool
	team string
}

func (a *Service) place(ctx context.Context, task cp.Task, triggerTeam string) (place, error) {
	if task.SandboxID == "" {
		return place{team: triggerTeam}, nil
	}
	sb, err := a.store.GetSandbox(ctx, task.SandboxID)
	switch {
	case err == nil && sb.State.On():
		return place{on: true}, nil
	case err == nil && sb.State != cp.StateDeleting:
		return place{team: sb.TeamID}, nil
	case err != nil && !errors.Is(err, cp.ErrNotFound):
		return place{}, err
	}
	return place{team: triggerTeam}, nil // vai nascer outra
}

// held diz por que não há lugar para a tarefa no time; nil, há.
func (a *Service) held(ctx context.Context, task cp.Task, teamID string, known rooms) (held, err error) {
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
	reason, _ := cp.WaitReason(held)
	changed := detail != task.Detail
	if changed {
		won, err := a.store.SetWaitingDetail(ctx, task.ID, task.Detail, cp.Wait{Detail: detail, Reason: reason})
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

// startWaiting confere a tarefa e a começa. Ela só sai da fila depois da conferência: um
// reinício ou uma falha no meio dela não muda nada.
func (a *Service) startWaiting(ctx context.Context, waiting cp.Task) {
	defer a.lockTask(waiting.ID)()
	waiting, err := a.store.GetTask(ctx, waiting.ID)
	if err != nil || waiting.State != cp.TaskWaiting {
		return // cancelada, apagada com o gatilho, ou a próxima rodada lê de novo
	}
	c, checkErr := a.checkWaiting(ctx, waiting)
	var out *leaving
	switch {
	case errors.As(checkErr, &out):
		a.leave(ctx, cp.Platform, waiting, *out)
		return
	case checkErr != nil && !stops(checkErr):
		a.checkLater(ctx, waiting, checkErr)
		return
	}
	a.checks.Delete(waiting.ID)
	task, err := a.store.StartWaiting(ctx, waiting.ID)
	if err != nil {
		if !errors.Is(err, cp.ErrNotFound) { // cancelada neste instante, ou outra rodada a levou
			a.log.Error("não foi possível tirar a tarefa da espera", "tarefa", waiting.ID, "erro", err)
		}
		return
	}
	if checkErr != nil {
		_ = a.fail(ctx, task, "", checkErr)
		return
	}
	t, owner := c.trigger, c.owner
	gone, err := a.sandboxGone(ctx, task)
	switch {
	case err != nil:
		_ = a.fail(ctx, task, "", err)
	case !gone:
		if err := a.reopen(ctx, owner, t, task, sessionName(task), task.Pending+c.news); err != nil && !a.waits(ctx, task, "", err) {
			_ = a.fail(ctx, task, "", err)
		}
	default:
		prompt := task.Pending + c.news
		if task.SandboxID != "" { // apagada com a conversa enquanto a tarefa esperava
			issue := IssueInput{Project: task.Project, IID: task.IssueIID, Title: task.Title, URL: task.IssueURL, Outsider: true, Partial: true}
			prompt = RestartPrompt(t, task, issue, prompt)
		}
		_ = a.run(ctx, owner, t, task, sessionName(task), prompt) // a falha já está na tarefa
	}
}
