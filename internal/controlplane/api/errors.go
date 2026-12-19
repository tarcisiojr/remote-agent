package api

import (
	"encoding/json"
	"errors"
	"net/http"

	cp "remote-agents/internal/controlplane"
)

type errorBody struct {
	Error errorDetail `json:"error"`
}

type errorDetail struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, errorBody{Error: errorDetail{Code: code, Message: message}})
}

// writeDomainError traduz erros de domínio em status HTTP e códigos estáveis.
func writeDomainError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, cp.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "não encontrado")
	case errors.Is(err, cp.ErrForbidden):
		writeError(w, http.StatusForbidden, "forbidden", "sem permissão")
	case errors.Is(err, cp.ErrInvalidInput):
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
	case errors.Is(err, cp.ErrInvalidTransition):
		writeError(w, http.StatusConflict, "invalid_state", err.Error())
	case errors.Is(err, cp.ErrConflict):
		writeError(w, http.StatusConflict, "conflict", err.Error())
	default:
		writeError(w, http.StatusInternalServerError, "internal", "erro interno")
	}
}
