package api

import (
	"net/http"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/automation"
)

// scheduleRoutes expõe as tarefas agendadas, só para o dono delas.
func (a *AutomationRoutes) scheduleRoutes(mux *http.ServeMux, s *Server) {
	mux.Handle("GET /api/v1/schedules", s.User(a.listSchedules))
	mux.Handle("POST /api/v1/schedules", s.User(a.createSchedule))
	mux.Handle("PUT /api/v1/schedules/{id}", s.User(a.updateSchedule))
	mux.Handle("POST /api/v1/schedules/{id}/run", s.User(a.runSchedule))
	mux.Handle("DELETE /api/v1/schedules/{id}", s.User(a.deleteTrigger))
}

type scheduleView struct {
	ID string `json:"id"`
	automation.ScheduleRequest
	// NextRunAt é nulo quando a tarefa está pausada.
	NextRunAt   *time.Time `json:"nextRunAt"`
	LastEvent   string     `json:"lastEvent"`
	LastEventAt *time.Time `json:"lastEventAt"`
}

func viewSchedule(t cp.Trigger) scheduleView {
	return scheduleView{
		ID: t.ID, NextRunAt: t.NextRunAt, LastEvent: t.LastEvent, LastEventAt: t.LastEventAt,
		ScheduleRequest: automation.ScheduleRequest{
			Name: t.Name, RepoURL: t.RepoURL, Blueprint: t.Blueprint, Agent: t.Agent, PermissionMode: t.PermissionMode,
			Instructions: t.Instructions, Cron: t.Cron, TimeZone: t.TimeZone, Paused: t.NextRunAt == nil,
		},
	}
}

func (a *AutomationRoutes) listSchedules(w http.ResponseWriter, r *http.Request) {
	list, err := a.Automation.ListSchedules(r.Context(), UserFrom(r))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	items := make([]scheduleView, 0, len(list))
	for _, t := range list {
		items = append(items, viewSchedule(t))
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
	writeJSON(w, status, viewSchedule(t))
}

func (a *AutomationRoutes) runSchedule(w http.ResponseWriter, r *http.Request) {
	if err := a.Automation.RunSchedule(r.Context(), UserFrom(r), r.PathValue("id")); err != nil {
		writeDomainError(w, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}
