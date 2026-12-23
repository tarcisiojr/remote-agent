package api

import (
	"context"
	"net/http"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/automation"
)

func (a *AutomationRoutes) queueRoutes(mux *http.ServeMux, s *Server) {
	write := []cp.Scope{cp.TriggersWrite}
	s.routes(mux,
		route{
			pattern: "GET /api/v1/queue", summary: "Lista o que espera para começar",
			note:    "Tarefas, revisões de código e correções do CI dos gatilhos da pessoa e dos times que ela mantém. Só as tarefas podem ser canceladas.",
			handler: a.listQueue, scopes: write, list: &queueList, out: queueView{},
		},
		route{pattern: "POST /api/v1/tasks/{id}/cancel", summary: "Cancela uma tarefa que espera na fila", handler: a.cancelTask, scopes: write},
		route{pattern: "POST /api/v1/tasks/{id}/confirm", summary: "Deixa começar uma tarefa que voltou de um backup", handler: a.confirmTask, scopes: write},
		route{pattern: "POST /api/v1/triggers/{id}/queue/cancel", summary: "Cancela todas as tarefas de um gatilho que esperam na fila", handler: a.cancelQueue, scopes: write, out: queueChange{}},
		route{pattern: "POST /api/v1/triggers/{id}/queue/confirm", summary: "Deixa começar as tarefas de um gatilho que voltaram de um backup", handler: a.confirmQueue, scopes: write, out: queueChange{}},
	)
}

type queueView struct {
	automation.QueueItem
	OwnerName string `json:"ownerName"`
}

// queueChange diz quantas tarefas mudaram.
type queueChange struct {
	Count int `json:"count"`
}

func (a *AutomationRoutes) listQueue(w http.ResponseWriter, r *http.Request) {
	items, err := a.Automation.Queue(r.Context(), UserFrom(r))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	names, views := a.server.svc.OwnerNames(r.Context()), make([]queueView, 0, len(items))
	for _, item := range items {
		views = append(views, queueView{item, names(item.OwnerID)})
	}
	writeList(w, r, queueList, views)
}

func (a *AutomationRoutes) cancelTask(w http.ResponseWriter, r *http.Request) {
	changeTask(w, r, a.Automation.CancelTask)
}

func (a *AutomationRoutes) confirmTask(w http.ResponseWriter, r *http.Request) {
	changeTask(w, r, a.Automation.ConfirmTask)
}

func changeTask(w http.ResponseWriter, r *http.Request, change func(ctx context.Context, user cp.User, id string) error) {
	if err := change(r.Context(), UserFrom(r), r.PathValue("id")); err != nil {
		writeDomainError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *AutomationRoutes) cancelQueue(w http.ResponseWriter, r *http.Request) {
	changeQueue(w, r, a.Automation.CancelQueue)
}

func (a *AutomationRoutes) confirmQueue(w http.ResponseWriter, r *http.Request) {
	changeQueue(w, r, a.Automation.ConfirmQueue)
}

func changeQueue(w http.ResponseWriter, r *http.Request, change func(ctx context.Context, user cp.User, triggerID string) (int, error)) {
	n, err := change(r.Context(), UserFrom(r), r.PathValue("id"))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, queueChange{n})
}
