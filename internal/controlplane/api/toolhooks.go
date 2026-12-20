package api

import (
	"errors"
	"net/http"
	"strings"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/automation"
	"remote-agents/internal/controlplane/toolhook"
)

// toolToken lê o token do webhook: "Authorization: Bearer", a senha do Basic
// ou X-Webhook-Token, para caber no que cada ferramenta permite configurar.
func toolToken(r *http.Request) string {
	if _, password, ok := r.BasicAuth(); ok {
		return password
	}
	if token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); ok {
		return strings.TrimSpace(token)
	}
	return r.Header.Get("X-Webhook-Token")
}

// toolHook recebe eventos do Grafana, do Datadog e de outras ferramentas.
func (a *AutomationRoutes) toolHook(s *Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		body, ok := readHook(w, r)
		if !ok {
			return
		}
		id := r.PathValue("id")
		t, err := a.Automation.VerifyTool(r.Context(), id, body, toolToken(r), r.Header.Get("X-Hub-Signature-256"))
		if err != nil {
			a.refuse(w, r, s, id, "token do webhook inválido", err)
			return
		}
		ev, err := toolhook.Parse(t.Provider, body)
		if err != nil {
			a.malformed(w, r, id, err.Error())
			return
		}
		if ev.Resolved {
			a.accept(w, r, id, "ignorado: aviso de que o problema foi resolvido")
			return
		}
		task, err := a.Automation.StartEventTask(r.Context(), t, ev)
		switch {
		case errors.Is(err, cp.ErrConflict):
			a.accept(w, r, id, "ignorado: este evento já abriu uma tarefa")
		case errors.Is(err, automation.ErrTooManyEvents):
			a.accept(w, r, id, "ignorado: o gatilho chegou ao limite de tarefas por hora")
		case err != nil:
			s.log.Error("não foi possível iniciar a tarefa", "erro", err)
			writeDomainError(w, err)
		default:
			a.started(w, r, id, task)
		}
	}
}

// accept responde que o evento chegou e guarda o resultado para o dono ver.
func (a *AutomationRoutes) accept(w http.ResponseWriter, r *http.Request, triggerID, result string) {
	a.Automation.RecordEvent(r.Context(), triggerID, result)
	writeJSON(w, http.StatusAccepted, map[string]string{"result": result})
}

func (a *AutomationRoutes) started(w http.ResponseWriter, r *http.Request, triggerID string, task cp.Task) {
	a.Automation.RecordEvent(r.Context(), triggerID, "tarefa iniciada")
	writeJSON(w, http.StatusAccepted, map[string]string{"result": "tarefa iniciada", "task": task.ID})
}

func (a *AutomationRoutes) malformed(w http.ResponseWriter, r *http.Request, triggerID, message string) {
	a.Automation.RecordEvent(r.Context(), triggerID, "recusado: "+message)
	writeError(w, http.StatusBadRequest, "invalid_request", message)
}

// refuse nega a chamada. O dono vê a recusa: quase sempre é o segredo colado errado.
func (a *AutomationRoutes) refuse(w http.ResponseWriter, r *http.Request, s *Server, triggerID, message string, err error) {
	s.log.Warn("webhook recusado", "gatilho", triggerID, "erro", err)
	a.Automation.RecordEvent(r.Context(), triggerID, "recusado: "+message)
	writeError(w, http.StatusUnauthorized, "unauthorized", message)
}
