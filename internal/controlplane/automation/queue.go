package automation

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"time"

	cp "remote-agents/internal/controlplane"
)

// Este arquivo mostra tudo o que espera: tarefas, revisões e correções do CI. Cada motor
// continua com a fila dele; o que há em comum é o vocabulário, montado na leitura.

// O que espera.
const (
	QueueTask   = "task"
	QueueReview = "review"
	QueueFix    = "fix"
)

// QueueItem é um trabalho que espera para começar.
type QueueItem struct {
	// ID é o da tarefa, da revisão ou do acompanhamento do CI, conforme Kind.
	ID   string `json:"id"`
	Kind string `json:"kind"`
	// TriggerID é o gatilho ou agendamento, e TriggerName, o nome ou o repositório dele.
	TriggerID   string `json:"triggerId"`
	TriggerName string `json:"triggerName"`
	OwnerID     string `json:"ownerId"`
	TeamID      string `json:"teamId,omitempty"`
	Title       string `json:"title"`
	// Number é a issue da tarefa ou o MR do resto; ausente, não há.
	Number int    `json:"number,omitempty"`
	URL    string `json:"url,omitempty"`
	// Reason é o motivo: limit, team_limit, team_budget, check, restored ou other. Detail o
	// diz por extenso.
	Reason string    `json:"reason"`
	Detail string    `json:"detail"`
	Since  time.Time `json:"since"`
	// Deadline é quando a tarefa sai da fila sem começar.
	Deadline *time.Time `json:"deadline,omitempty"`
	// Position é o lugar entre as tarefas do mesmo gatilho; quando cada gatilho tem a vez
	// depende dos outros. Só as tarefas têm uma.
	Position int `json:"position,omitempty"`
	// Can são as ações da pessoa: task:cancel e, na que voltou de um backup, trigger:run.
	Can []cp.Action `json:"can"`
}

// Queue é o que espera nos gatilhos que a pessoa pode parar, do mais antigo ao mais novo.
func (a *Service) Queue(ctx context.Context, user cp.User) ([]QueueItem, error) {
	triggers, err := a.queueTriggers(ctx, cp.ReachOf(user, cp.CancelTask))
	if err != nil {
		return nil, err
	}
	out := []QueueItem{}
	if len(triggers) == 0 {
		return out, nil
	}
	for _, part := range []func(context.Context, cp.User, map[string]cp.Trigger) ([]QueueItem, error){a.queuedTasks, a.queuedReviews, a.queuedFixes} {
		items, err := part(ctx, user, triggers)
		if err != nil {
			return nil, err
		}
		out = append(out, items...)
	}
	slices.SortStableFunc(out, func(a, b QueueItem) int { return a.Since.Compare(b.Since) })
	return out, nil
}

func queueItem(t cp.Trigger, kind, id string) QueueItem {
	return QueueItem{ID: id, Kind: kind, TriggerID: t.ID, TriggerName: triggerName(t), OwnerID: t.OwnerID, TeamID: t.TeamID, Can: []cp.Action{}}
}

func (a *Service) queuedTasks(ctx context.Context, user cp.User, triggers map[string]cp.Trigger) ([]QueueItem, error) {
	tasks, err := a.store.WaitingTasks(ctx)
	if err != nil {
		return nil, err
	}
	out, places := []QueueItem{}, map[string]int{}
	for _, task := range tasks {
		t, ok := triggers[task.TriggerID]
		if !ok || !cp.Can(user, cp.CancelTask, t.Resource()) { // o token separa gatilhos de agendamentos
			continue
		}
		places[t.ID]++
		item := queueItem(t, QueueTask, task.ID)
		item.Title, item.Number, item.URL = task.Title, task.IssueIID, safeLink(t, task.IssueURL)
		item.Reason, item.Detail, item.Since, item.Position = cmp.Or(task.Reason, cp.ReasonLimit), task.Detail, *task.Since, places[t.ID]
		item.Deadline = new(deadline(task, t))
		item.Can = append(item.Can, cp.CancelTask)
		if task.Restored {
			item.Reason, item.Detail = cp.ReasonRestored, "voltou de um backup, e pode já ter sido feita: confira e confirme para ela começar"
			if cp.Can(user, cp.RunTrigger, t.Resource()) {
				item.Can = append(item.Can, cp.RunTrigger)
			}
		}
		out = append(out, item)
	}
	return out, nil
}

func (a *Service) queuedReviews(ctx context.Context, user cp.User, triggers map[string]cp.Trigger) ([]QueueItem, error) {
	open, err := a.store.OpenReviews(ctx)
	if err != nil {
		return nil, err
	}
	out := []QueueItem{}
	for _, r := range open {
		t, ok := triggers[r.TriggerID]
		if !ok || r.State != cp.ReviewWaiting || r.Waits == "" || !cp.Can(user, cp.CancelTask, t.Resource()) {
			continue
		}
		item := queueItem(t, QueueReview, r.ID)
		item.Title, item.Number, item.URL = r.Title, r.IID, safeLink(t, r.URL)
		item.Reason, item.Detail, item.Since = r.Waits, r.Detail, r.WaitSince
		out = append(out, item)
	}
	return out, nil
}

func (a *Service) queuedFixes(ctx context.Context, user cp.User, triggers map[string]cp.Trigger) ([]QueueItem, error) {
	held, err := a.store.HeldFixes(ctx)
	if err != nil {
		return nil, err
	}
	out := []QueueItem{}
	for _, f := range held {
		task, err := a.store.GetTask(ctx, f.TaskID)
		if errors.Is(err, cp.ErrNotFound) { // apagada durante a leitura
			continue
		}
		if err != nil {
			return nil, err
		}
		t, ok := triggers[task.TriggerID]
		if !ok || !cp.Can(user, cp.CancelTask, t.Resource()) {
			continue
		}
		item := queueItem(t, QueueFix, f.ID)
		item.Title, item.Number, item.URL = task.Title, f.IID, safeLink(t, f.URL)
		item.Reason, item.Detail, item.Since = f.Waits, f.Detail, f.WaitSince
		out = append(out, item)
	}
	return out, nil
}
