package api

import (
	"cmp"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"

	cp "remote-agents/internal/controlplane"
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
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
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
	switch {
	case errors.As(err, &missing):
		writeError(w, http.StatusPreconditionFailed, cmp.Or(missing.Provider, "scm")+"_not_connected", err.Error())
	case errors.As(err, &rejected):
		writeError(w, http.StatusBadGateway, rejected.Provider+"_error", err.Error())
	case errors.Is(err, cp.ErrSecretsUnavailable):
		writeError(w, http.StatusBadGateway, "secrets_unavailable", err.Error())
	case errors.Is(err, themes.ErrInvalid):
		writeError(w, http.StatusUnprocessableEntity, "invalid_theme", err.Error())
	case errors.As(err, &refused):
		writeErrorDetails(w, refused)
	case errors.Is(err, cp.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "não encontrado")
	case errors.Is(err, cp.ErrForbidden):
		writeError(w, http.StatusForbidden, "forbidden", "sem permissão")
	case errors.Is(err, cp.ErrInvalidInput):
		writeError(w, http.StatusUnprocessableEntity, "validation_failed", err.Error())
	case errors.Is(err, cp.ErrInvalidTransition):
		writeError(w, http.StatusConflict, "invalid_state", err.Error())
	case errors.Is(err, cp.ErrConflict):
		writeError(w, http.StatusConflict, "conflict", err.Error())
	default:
		// O motivo fica no registro; quem chamou recebe só o número do pedido.
		slog.Error("erro interno na API", "pedido", w.Header().Get(requestIDHeader), "erro", err)
		writeError(w, http.StatusInternalServerError, "internal", "erro interno")
	}
}
