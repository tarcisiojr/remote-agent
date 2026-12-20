package api

import (
	"errors"
	"io"
	"net/http"
	"strings"

	"remote-agents/internal/controlplane/automation"
)

// maxWebhookBody limita o corpo dos webhooks recebidos.
const maxWebhookBody = 1 << 20

// repoHook recebe os eventos do GitLab, do GitHub e de outros servidores de
// código. Responde rápido (o GitLab espera pouco); a tarefa segue em segundo plano.
func (a *AutomationRoutes) repoHook(w http.ResponseWriter, r *http.Request) {
	if body, ok := readHook(w, r); ok {
		writeOutcome(w)(a.Automation.ReceiveRepo(r.Context(), r.PathValue("provider"), r.PathValue("id"), r.Header, body))
	}
}

// toolHook recebe eventos do Grafana, do Datadog e de outras ferramentas.
func (a *AutomationRoutes) toolHook(w http.ResponseWriter, r *http.Request) {
	if body, ok := readHook(w, r); ok {
		writeOutcome(w)(a.Automation.ReceiveTool(r.Context(), r.PathValue("id"), body, toolToken(r), r.Header.Get("X-Hub-Signature-256")))
	}
}

func readHook(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxWebhookBody))
	if err != nil {
		writeError(w, http.StatusRequestEntityTooLarge, "too_large", "corpo do webhook grande demais")
	}
	return body, err == nil
}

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

func writeOutcome(w http.ResponseWriter) func(automation.Outcome, error) {
	return func(out automation.Outcome, err error) {
		switch {
		case errors.Is(err, automation.ErrUnauthorizedHook):
			writeError(w, http.StatusUnauthorized, "unauthorized", err.Error())
		case errors.Is(err, automation.ErrMalformedHook):
			writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		case errors.Is(err, automation.ErrDelivery):
			writeError(w, http.StatusBadGateway, "delivery_failed", err.Error())
		case err != nil:
			writeDomainError(w, err)
		case out.Result == "":
			w.WriteHeader(http.StatusAccepted)
		default:
			answer := map[string]string{"result": out.Result}
			if out.TaskID != "" {
				answer["task"] = out.TaskID
			}
			writeJSON(w, http.StatusAccepted, answer)
		}
	}
}
