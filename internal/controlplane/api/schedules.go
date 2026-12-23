package api

import (
	"net/http"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/automation"
)

// scheduleRoutes expõe as tarefas agendadas.
func (a *AutomationRoutes) scheduleRoutes(mux *http.ServeMux, s *Server) {
	read, write := []cp.Scope{cp.SchedulesRead}, []cp.Scope{cp.SchedulesWrite}
	needs := []string{"name", "blueprint", "instructions", "cron", "timeZone"}
	s.routes(mux,
		route{pattern: "GET /api/v1/schedules", summary: "Lista as tarefas agendadas", handler: a.listSchedules, scopes: read, list: &scheduleList, out: scheduleView{}},
		route{
			pattern: "POST /api/v1/schedules", summary: "Cria uma tarefa agendada", handler: a.createSchedule, scopes: write,
			body: automation.ScheduleRequest{}, needs: needs, status: http.StatusCreated, out: scheduleView{},
		},
		route{pattern: "PUT /api/v1/schedules/{id}", summary: "Altera, pausa ou retoma", note: "Trocar a conta de código (`connectionId`) e as variáveis do dono (`variables`) é só pelo navegador; sem elas, seguem as atuais. Se o agendamento age com a conta do time, um token de API só o pausa, com os outros campos como estão (403 no resto).", handler: a.updateSchedule, scopes: write, body: automation.ScheduleRequest{}, needs: needs, out: scheduleView{}},
		route{pattern: "POST /api/v1/schedules/{id}/run", summary: "Executa agora", handler: a.runSchedule, scopes: write, status: http.StatusAccepted},
		route{pattern: "DELETE /api/v1/schedules/{id}", summary: "Apaga uma tarefa agendada", handler: a.deleteTrigger, scopes: write},
	)
}

type scheduleView struct {
	ID string `json:"id"`
	automation.ScheduleRequest
	OwnerID   string      `json:"ownerId"`
	OwnerName string      `json:"ownerName"`
	Can       []cp.Action `json:"can"`
	// Content é o playbook na versão que o agendamento usa.
	Content *cp.Playbook `json:"playbookContent,omitempty"`
	// VariablesMode é quais variáveis do dono as execuções recebem; os nomes, em
	// variables, são só para ele.
	VariablesMode cp.VariableMode `json:"variablesMode"`
	// NextRunAt é nulo quando a tarefa está pausada.
	NextRunAt   *time.Time `json:"nextRunAt"`
	LastEvent   string     `json:"lastEvent"`
	LastEventAt *time.Time `json:"lastEventAt"`
	// Blocked diz por que ele está parado, como nos gatilhos; vazio, trabalha.
	Blocked string `json:"blocked"`
	// TeamAccount é o usuário da conta do time com que ele age; vazio, é uma do dono.
	TeamAccount string `json:"teamAccount,omitempty"`
}

func viewSchedule(r *http.Request, t cp.Trigger, owner string, state cp.TriggerState) scheduleView {
	state = forToken(r, state)
	view := scheduleView{
		Blocked: state.Blocked, TeamAccount: state.TeamAccount, VariablesMode: t.OwnVariables.Mode,
		ID: t.ID, OwnerID: t.OwnerID, OwnerName: owner, Can: cp.Allowed(UserFrom(r), "trigger:", t.Resource()), NextRunAt: t.NextRunAt, LastEvent: t.LastEvent, LastEventAt: t.LastEventAt,
		ScheduleRequest: automation.ScheduleRequest{
			Name: t.Name, RepoURL: t.RepoURL, Blueprint: t.Blueprint, Agent: t.Agent, PermissionMode: t.PermissionMode,
			Instructions: t.Instructions, Cron: t.Cron, TimeZone: t.TimeZone, Paused: t.NextRunAt == nil, TeamID: t.TeamID, ConnectionID: ownConnection(r, t), Variables: ownVariables(r, t),
		},
	}
	if p := t.Playbook; p != nil {
		view.Playbook, view.Content = &automation.PlaybookChoice{ID: p.ID, Version: p.Version, Values: p.Values, Event: p.Event}, &p.Content
	}
	return view
}

func (a *AutomationRoutes) listSchedules(w http.ResponseWriter, r *http.Request) {
	list, err := a.Automation.ListSchedules(r.Context(), UserFrom(r))
	var states []cp.TriggerState
	if err == nil {
		states, err = a.Automation.States(r.Context(), list...)
	}
	if err != nil {
		writeDomainError(w, err)
		return
	}
	names, items := a.server.svc.OwnerNames(r.Context()), make([]scheduleView, 0, len(list))
	for i, t := range list {
		items = append(items, viewSchedule(r, t, names(t.OwnerID), states[i]))
	}
	writeList(w, r, scheduleList, items)
}

func (a *AutomationRoutes) createSchedule(w http.ResponseWriter, r *http.Request) {
	a.saveSchedule(w, r, http.StatusCreated, func(req automation.ScheduleRequest) (cp.Trigger, error) {
		return a.Automation.CreateSchedule(r.Context(), UserFrom(r), req)
	})
}

func (a *AutomationRoutes) updateSchedule(w http.ResponseWriter, r *http.Request) {
	a.saveSchedule(w, r, http.StatusOK, func(req automation.ScheduleRequest) (cp.Trigger, error) {
		return a.Automation.UpdateSchedule(r.Context(), UserFrom(r), r.PathValue("id"), req)
	})
}

func (a *AutomationRoutes) saveSchedule(w http.ResponseWriter, r *http.Request, status int, save func(automation.ScheduleRequest) (cp.Trigger, error)) {
	var req automation.ScheduleRequest
	if !DecodeJSON(w, r, &req) {
		return
	}
	t, err := save(req)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, status, viewSchedule(r, t, a.server.svc.OwnerNames(r.Context())(t.OwnerID), a.state(r, t)))
}

func (a *AutomationRoutes) runSchedule(w http.ResponseWriter, r *http.Request) {
	if err := a.Automation.RunSchedule(r.Context(), UserFrom(r), r.PathValue("id")); err != nil {
		writeDomainError(w, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}
