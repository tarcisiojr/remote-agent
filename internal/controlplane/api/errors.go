package api

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/blueprints"
	"remote-agents/internal/controlplane/connections"
	"remote-agents/internal/controlplane/editor"
	"remote-agents/internal/controlplane/mcpservers"
	"remote-agents/internal/controlplane/network"
	"remote-agents/internal/controlplane/sharing"
	"remote-agents/internal/controlplane/themes"
)

type errorBody struct {
	Error errorDetail `json:"error"`
}

type errorDetail struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	// Details diz quais campos foram recusados, quando se sabe.
	Details   []errorItem `json:"details,omitempty"`
	RequestID string      `json:"requestId,omitempty"`
	// Sandboxes são as ligadas, quando a recusa é o limite delas.
	Sandboxes []cp.OnSandbox `json:"sandboxes,omitempty"`
	// Version é a que está em teste, quando é ela que impede a mudança.
	Version int `json:"version,omitempty"`
}

type errorItem struct {
	Field    string `json:"field"`
	Location string `json:"location"` // query ou body
	Message  string `json:"message"`
}

// apiError é uma recusa da própria API, já com status e código.
type apiError struct {
	status        int
	code, message string
	details       []errorItem
}

func (e *apiError) Error() string { return e.message }

func writeJSON(w http.ResponseWriter, status int, v any) {
	// Montado antes de responder: uma falha no meio sairia como 200 sem corpo.
	var body bytes.Buffer
	if err := json.NewEncoder(&body).Encode(v); err != nil {
		slog.Error("resposta que não vira JSON", "pedido", w.Header().Get(requestIDHeader), "erro", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "erro interno")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(body.Bytes())
}

// writeCreated responde a criação de um recurso que tem endereço próprio.
func writeCreated(w http.ResponseWriter, status int, location string, v any) {
	w.Header().Set("Location", location)
	writeJSON(w, status, v)
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeErrorDetails(w, &apiError{status: status, code: code, message: message})
}

func writeErrorDetails(w http.ResponseWriter, e *apiError) {
	writeJSON(w, e.status, errorBody{Error: errorDetail{
		Code: e.code, Message: e.message, Details: e.details, RequestID: w.Header().Get(requestIDHeader),
	}})
}

// writeDomainError traduz erros de domínio em status HTTP e códigos estáveis.
func writeDomainError(w http.ResponseWriter, err error) {
	var refused *apiError
	var missing *cp.AccountMissingError
	var rejected *cp.SCMError
	var token *connections.RejectedError
	var full *cp.RunningLimitError
	var teamFull *cp.TeamRunningLimitError
	var budget *cp.TeamBudgetError
	var suggestion *sharing.Refusal
	var image *cp.ImageError
	var trial *blueprints.TrialRunningError
	var restricted *network.Refusal
	var login *mcpservers.Failure
	switch {
	case errors.As(err, &trial):
		writeJSON(w, http.StatusConflict, errorBody{Error: errorDetail{
			Code: "trial_running", Message: err.Error(), Version: trial.Version, RequestID: w.Header().Get(requestIDHeader),
		}})
	case errors.Is(err, blueprints.ErrNoRefresh):
		writeError(w, http.StatusUnprocessableEntity, "upkeep_not_supported", err.Error())
	case errors.As(err, &full):
		writeJSON(w, http.StatusConflict, errorBody{Error: errorDetail{
			Code: "running_limit", Message: err.Error(), Sandboxes: full.Sandboxes, RequestID: w.Header().Get(requestIDHeader),
		}})
	case errors.As(err, &teamFull):
		writeJSON(w, http.StatusConflict, errorBody{Error: errorDetail{
			Code: "team_running_limit", Message: err.Error(), Sandboxes: teamFull.Sandboxes, RequestID: w.Header().Get(requestIDHeader),
		}})
	case errors.As(err, &budget):
		writeError(w, http.StatusConflict, "team_budget_reached", err.Error())
	case errors.As(err, &restricted):
		writeError(w, http.StatusConflict, restricted.Code, err.Error())
	case errors.As(err, &image):
		writeError(w, http.StatusConflict, image.Code, err.Error())
	case cp.RepoDenied(err):
		writeError(w, http.StatusForbidden, "repository_not_allowed", err.Error())
	case errors.As(err, &missing):
		writeAccountMissing(w, missing)
	case errors.As(err, &token):
		status := http.StatusBadGateway
		if token.BadToken() {
			status = http.StatusUnprocessableEntity
		}
		writeError(w, status, token.Provider.ID+"_rejected", err.Error())
	case errors.Is(err, connections.ErrTokensOff):
		writeError(w, http.StatusConflict, "personal_tokens_off", err.Error())
	case errors.As(err, &login):
		status := http.StatusBadGateway // o servidor de fora não serviu
		if login.Reason == mcpservers.ReasonNetwork || login.Reason == mcpservers.ReasonLoginClient || login.Reason == mcpservers.ReasonLoginChanged {
			status = http.StatusConflict // quem cuida do servidor resolve
		}
		writeError(w, status, "mcp_"+string(login.Reason), login.Error())
	case errors.Is(err, connections.ErrAuthorizationExpired), errors.Is(err, mcpservers.ErrAuthorizationExpired):
		writeError(w, http.StatusGone, "authorization_expired", err.Error())
	case errors.Is(err, connections.ErrIdentityChange):
		writeError(w, http.StatusConflict, "identity_change", err.Error())
	case errors.Is(err, connections.ErrPersonalAccount):
		writeError(w, http.StatusConflict, "personal_account", err.Error())
	case errors.As(err, &rejected):
		writeError(w, http.StatusBadGateway, rejected.Provider+"_error", err.Error())
	case errors.Is(err, editor.ErrRejected):
		writeError(w, http.StatusUnauthorized, "editor_access_ended", err.Error())
	case errors.Is(err, editor.ErrTooMany):
		writeError(w, http.StatusConflict, "editor_connections", err.Error())
	case errors.As(err, new(*cp.EditorOffError)):
		writeError(w, http.StatusForbidden, "editor_not_allowed", err.Error())
	case errors.As(err, new(*cp.WebEditorOffError)):
		writeError(w, http.StatusForbidden, "web_editor_not_allowed", err.Error())
	case errors.Is(err, cp.ErrNoWebEditor):
		writeError(w, http.StatusConflict, "web_editor_unavailable", err.Error())
	case errors.Is(err, cp.ErrEditorOutdated):
		writeError(w, http.StatusConflict, "sandbox_outdated", err.Error())
	case errors.Is(err, cp.ErrLoginEnded):
		writeError(w, http.StatusUnauthorized, "unauthenticated", err.Error())
	case errors.Is(err, cp.ErrSecretsUnavailable):
		writeError(w, http.StatusBadGateway, "secrets_unavailable", err.Error())
	case errors.Is(err, themes.ErrInvalid):
		writeError(w, http.StatusUnprocessableEntity, "invalid_theme", err.Error())
	case errors.As(err, &suggestion):
		status := http.StatusConflict
		switch suggestion.Code {
		case sharing.SuggestNotAllowed, sharing.DriveNotAllowed, sharing.PartNotGiven, sharing.PartNotOffered:
			status = http.StatusForbidden
		case sharing.TooManySuggestions:
			status = http.StatusTooManyRequests
		}
		writeError(w, status, suggestion.Code, suggestion.Message)
	case errors.As(err, &refused):
		writeErrorDetails(w, refused)
	case errors.Is(err, cp.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "não encontrado")
	case errors.Is(err, cp.ErrTokenForbidden):
		writeError(w, http.StatusForbidden, "token_not_allowed", err.Error())
	case errors.Is(err, cp.ErrForbidden):
		writeError(w, http.StatusForbidden, "forbidden", "sem permissão")
	case errors.Is(err, cp.ErrInvalidInput):
		writeError(w, http.StatusUnprocessableEntity, "validation_failed", err.Error())
	case errors.Is(err, cp.ErrInvalidTransition):
		writeError(w, http.StatusConflict, "invalid_state", err.Error())
	case errors.As(err, new(cp.OwnFactorNeededError)):
		writeError(w, http.StatusConflict, "second_factor_needed", err.Error())
	case errors.Is(err, cp.ErrConflict):
		writeError(w, http.StatusConflict, "conflict", err.Error())
	default:
		// O motivo fica no registro; quem chamou recebe só o número do pedido.
		slog.Error("erro interno na API", "pedido", w.Header().Get(requestIDHeader), "erro", err)
		writeError(w, http.StatusInternalServerError, "internal", "erro interno")
	}
}

// writeAccountMissing diz por que falta uma conta de código: conectar, trocar o
// token ou escolher entre as que servem.
func writeAccountMissing(w http.ResponseWriter, e *cp.AccountMissingError) {
	switch e.Reason {
	case cp.AccountNone:
		writeError(w, http.StatusPreconditionFailed, cmp.Or(e.Provider, "scm")+"_not_connected", e.Error())
	case cp.AccountAmbiguous:
		writeError(w, http.StatusConflict, e.Reason, e.Error())
	default:
		writeError(w, http.StatusPreconditionFailed, e.Reason, e.Error())
	}
}
