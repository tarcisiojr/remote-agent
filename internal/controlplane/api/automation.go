package api

import (
	"errors"
	"io"
	"net/http"
	"strings"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/gitlab"
)

// maxWebhookBody limita o corpo dos webhooks recebidos.
const maxWebhookBody = 1 << 20

// AutomationRoutes expõe gatilhos, tarefas e o endpoint dos webhooks.
type AutomationRoutes struct {
	Automation *cp.Automation
	// HookBaseURL é a URL pública do control plane, usada para montar a URL do webhook.
	HookBaseURL string
}

// Register adiciona as rotas.
func (a *AutomationRoutes) Register(mux *http.ServeMux, s *Server) {
	mux.Handle("GET /api/v1/triggers", s.User(a.listTriggers))
	mux.Handle("POST /api/v1/triggers", s.User(a.createTrigger))
	mux.Handle("DELETE /api/v1/triggers/{id}", s.User(a.deleteTrigger))
	mux.Handle("GET /api/v1/tasks", s.User(a.listTasks))
	// Chamado pelo GitLab: autenticado pelo segredo do gatilho, não por sessão.
	mux.HandleFunc("POST /api/hooks/gitlab/{id}", a.gitlabHook(s))
}

func (a *AutomationRoutes) hookURL(id string) string {
	return strings.TrimRight(a.HookBaseURL, "/") + "/api/hooks/gitlab/" + id
}

type triggerView struct {
	cp.Trigger
	WebhookURL string `json:"webhookUrl"`
	// Secret só é preenchido na criação: depois disso não é mais recuperável.
	Secret string `json:"secret,omitempty"`
}

func (a *AutomationRoutes) listTriggers(w http.ResponseWriter, r *http.Request) {
	list, err := a.Automation.ListTriggers(r.Context(), UserFrom(r))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	items := make([]triggerView, 0, len(list))
	for _, t := range list {
		items = append(items, triggerView{Trigger: t, WebhookURL: a.hookURL(t.ID)})
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (a *AutomationRoutes) createTrigger(w http.ResponseWriter, r *http.Request) {
	var req cp.CreateTriggerRequest
	if !DecodeJSON(w, r, &req) {
		return
	}
	t, secret, err := a.Automation.CreateTrigger(r.Context(), UserFrom(r), req)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, triggerView{Trigger: t, WebhookURL: a.hookURL(t.ID), Secret: secret})
}

func (a *AutomationRoutes) deleteTrigger(w http.ResponseWriter, r *http.Request) {
	if err := a.Automation.DeleteTrigger(r.Context(), UserFrom(r), r.PathValue("id")); err != nil {
		writeDomainError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *AutomationRoutes) listTasks(w http.ResponseWriter, r *http.Request) {
	list, err := a.Automation.ListTasks(r.Context(), UserFrom(r))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": list})
}

// gitlabHook recebe Issue Hook e Note Hook. Responde rápido (o GitLab tem
// timeout curto) e executa a tarefa em segundo plano.
func (a *AutomationRoutes) gitlabHook(s *Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		t, err := a.Automation.VerifyHook(r.Context(), r.PathValue("id"), r.Header.Get("X-Gitlab-Token"))
		if err != nil {
			s.log.Warn("webhook recusado", "gatilho", r.PathValue("id"), "erro", err)
			writeError(w, http.StatusUnauthorized, "unauthorized", "segredo do webhook inválido")
			return
		}
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxWebhookBody))
		if err != nil {
			writeError(w, http.StatusRequestEntityTooLarge, "too_large", "corpo do webhook grande demais")
			return
		}
		event, err := gitlab.ParseWebhook(body)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
			return
		}
		switch ev := event.(type) {
		case *gitlab.IssueEvent:
			a.onIssue(w, r, s, t, ev)
		case *gitlab.NoteEvent:
			a.onNote(w, r, s, t, ev)
		default:
			writeJSON(w, http.StatusAccepted, map[string]string{"result": "ignorado"})
		}
	}
}

func (a *AutomationRoutes) onIssue(w http.ResponseWriter, r *http.Request, s *Server, t cp.Trigger, ev *gitlab.IssueEvent) {
	project, err := gitlab.ProjectPath(t.RepoURL, t.RepoURL)
	wanted := ev.HasLabel(t.Label) && (ev.Action == "open" || ev.Action == "reopen" || ev.LabelJustAdded(t.Label))
	if err != nil || !strings.EqualFold(project, ev.Project) || !wanted {
		writeJSON(w, http.StatusAccepted, map[string]string{"result": "ignorado"})
		return
	}
	task, err := a.Automation.StartIssueTask(r.Context(), t, cp.IssueInput{
		Project: ev.Project, IID: ev.IID, Title: ev.Title, Description: ev.Description, URL: ev.URL,
	})
	if errors.Is(err, cp.ErrConflict) {
		writeJSON(w, http.StatusAccepted, map[string]string{"result": "já em andamento"})
		return
	}
	if err != nil {
		s.log.Error("não foi possível iniciar a tarefa", "erro", err)
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]string{"result": "tarefa iniciada", "task": task.ID})
}

func (a *AutomationRoutes) onNote(w http.ResponseWriter, r *http.Request, s *Server, t cp.Trigger, ev *gitlab.NoteEvent) {
	err := a.Automation.HandleNote(r.Context(), t, cp.NoteInput{
		Project: ev.Project, MRIID: ev.MRIID, SourceBranch: ev.SourceBranch, Author: ev.Author, Body: ev.Body,
	})
	switch {
	case errors.Is(err, cp.ErrForbidden):
		writeJSON(w, http.StatusAccepted, map[string]string{"result": "autor não autorizado"})
	case err != nil:
		s.log.Error("não foi possível entregar a instrução", "erro", err)
		writeError(w, http.StatusBadGateway, "delivery_failed", err.Error())
	default:
		writeJSON(w, http.StatusAccepted, map[string]string{"result": "ok"})
	}
}
