package api

import (
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/github"
	"remote-agents/internal/controlplane/gitlab"
	"remote-agents/internal/controlplane/scm"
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
	mux.Handle("GET /api/v1/triggers/{id}/webhook", s.User(a.triggerWebhook))
	mux.Handle("PUT /api/v1/triggers/{id}/users", s.User(a.setTriggerUsers))
	mux.Handle("PUT /api/v1/triggers/{id}/instructions", s.User(a.setTriggerInstructions))
	mux.Handle("DELETE /api/v1/triggers/{id}", s.User(a.deleteTrigger))
	mux.Handle("GET /api/v1/tasks", s.User(a.listTasks))
	// Chamado pelo GitLab: autenticado pelo segredo do gatilho, não por sessão.
	mux.HandleFunc("POST /api/hooks/gitlab/{id}", a.gitlabHook(s))
	// Chamado pelo GitHub: autenticado pela assinatura do corpo.
	mux.HandleFunc("POST /api/hooks/github/{id}", a.githubHook(s))
}

func (a *AutomationRoutes) hookURL(t cp.Trigger) string {
	return strings.TrimRight(a.HookBaseURL, "/") + "/api/hooks/" + t.Provider + "/" + t.ID
}

type triggerView struct {
	cp.Trigger
	WebhookURL string `json:"webhookUrl"`
	// Secret só é preenchido na criação e na consulta do webhook, pelo dono.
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
		items = append(items, triggerView{Trigger: t, WebhookURL: a.hookURL(t)})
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
	writeJSON(w, http.StatusCreated, triggerView{Trigger: t, WebhookURL: a.hookURL(t), Secret: secret})
}

// triggerWebhook mostra ao dono o que configurar no servidor de código.
func (a *AutomationRoutes) triggerWebhook(w http.ResponseWriter, r *http.Request) {
	t, secret, err := a.Automation.WebhookSecret(r.Context(), UserFrom(r), r.PathValue("id"))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, triggerView{Trigger: t, WebhookURL: a.hookURL(t), Secret: secret})
}

func (a *AutomationRoutes) setTriggerUsers(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Users []string `json:"users"`
	}
	if !DecodeJSON(w, r, &req) {
		return
	}
	t, err := a.Automation.SetTriggerUsers(r.Context(), UserFrom(r), r.PathValue("id"), req.Users)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, triggerView{Trigger: t, WebhookURL: a.hookURL(t)})
}

func (a *AutomationRoutes) setTriggerInstructions(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Instructions string `json:"instructions"`
	}
	if !DecodeJSON(w, r, &req) {
		return
	}
	t, err := a.Automation.SetTriggerInstructions(r.Context(), UserFrom(r), r.PathValue("id"), req.Instructions)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, triggerView{Trigger: t, WebhookURL: a.hookURL(t)})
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
		body, ok := readHook(w, r)
		if !ok {
			return
		}
		event, err := gitlab.ParseWebhook(body)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
			return
		}
		switch ev := event.(type) {
		case *gitlab.IssueEvent:
			if !ev.HasLabel(t.Label) || (ev.Action != "open" && ev.Action != "reopen" && !ev.LabelJustAdded(t.Label)) {
				ignoreHook(w)
				return
			}
			a.onIssue(w, r, s, t, cp.IssueInput{
				Project: ev.Project, IID: ev.IID, Title: ev.Title, Description: ev.Description, URL: ev.URL, Author: ev.Author,
			})
		case *gitlab.NoteEvent:
			a.onNote(w, r, s, t, cp.NoteInput{
				Project: ev.Project, MRIID: ev.MRIID, SourceBranch: ev.SourceBranch, Author: ev.Author, Body: ev.Body,
			})
		default:
			ignoreHook(w)
		}
	}
}

// githubHook recebe os eventos de issues e de comentários do GitHub.
func (a *AutomationRoutes) githubHook(s *Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		body, ok := readHook(w, r)
		if !ok {
			return
		}
		t, err := a.Automation.VerifySignature(r.Context(), r.PathValue("id"), body, r.Header.Get("X-Hub-Signature-256"))
		if err != nil {
			s.log.Warn("webhook recusado", "gatilho", r.PathValue("id"), "erro", err)
			writeError(w, http.StatusUnauthorized, "unauthorized", "assinatura do webhook inválida")
			return
		}
		event, err := github.ParseWebhook(r.Header.Get("X-GitHub-Event"), githubPayload(r, body))
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
			return
		}
		switch ev := event.(type) {
		case *github.IssueEvent:
			if !strings.EqualFold(ev.Label, t.Label) {
				ignoreHook(w)
				return
			}
			a.onIssue(w, r, s, t, cp.IssueInput{
				Project: ev.Project, IID: ev.Number, Title: ev.Title, Description: ev.Description, URL: ev.URL, Author: ev.Sender,
			})
		case *github.CommentEvent:
			if ev.Fork {
				ignoreHook(w)
				return
			}
			a.onNote(w, r, s, t, cp.NoteInput{
				Project: ev.Project, MRIID: ev.Number, SourceBranch: ev.Branch, Author: ev.Author, Body: ev.Body, Location: ev.Location,
			})
		default:
			ignoreHook(w)
		}
	}
}

func readHook(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxWebhookBody))
	if err != nil {
		writeError(w, http.StatusRequestEntityTooLarge, "too_large", "corpo do webhook grande demais")
	}
	return body, err == nil
}

// githubPayload tira o JSON do formulário, que é o content type padrão do
// GitHub ao criar um webhook. A assinatura já foi conferida sobre o corpo inteiro.
func githubPayload(r *http.Request, body []byte) []byte {
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/x-www-form-urlencoded") {
		return body
	}
	form, err := url.ParseQuery(string(body))
	if err != nil {
		return body
	}
	return []byte(form.Get("payload"))
}

func ignoreHook(w http.ResponseWriter) {
	writeJSON(w, http.StatusAccepted, map[string]string{"result": "ignorado"})
}

// sameProject confere se o evento é do repositório do gatilho.
func sameProject(t cp.Trigger, project string) bool {
	own, err := scm.ProjectPath(t.RepoURL, t.RepoURL)
	return err == nil && strings.EqualFold(own, project)
}

func (a *AutomationRoutes) onIssue(w http.ResponseWriter, r *http.Request, s *Server, t cp.Trigger, in cp.IssueInput) {
	if !sameProject(t, in.Project) {
		ignoreHook(w)
		return
	}
	task, err := a.Automation.StartIssueTask(r.Context(), t, in)
	switch {
	case errors.Is(err, cp.ErrConflict):
		writeJSON(w, http.StatusAccepted, map[string]string{"result": "já em andamento"})
	case errors.Is(err, cp.ErrForbidden):
		writeJSON(w, http.StatusAccepted, map[string]string{"result": "autor não autorizado"})
	case err != nil:
		s.log.Error("não foi possível iniciar a tarefa", "erro", err)
		writeDomainError(w, err)
	default:
		writeJSON(w, http.StatusAccepted, map[string]string{"result": "tarefa iniciada", "task": task.ID})
	}
}

func (a *AutomationRoutes) onNote(w http.ResponseWriter, r *http.Request, s *Server, t cp.Trigger, in cp.NoteInput) {
	if !sameProject(t, in.Project) {
		ignoreHook(w)
		return
	}
	err := a.Automation.HandleNote(r.Context(), t, in)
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
