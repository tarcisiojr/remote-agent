package relay

import (
	"encoding/json"
	"net/http"
)

// Códigos de erro estáveis da API do Relay.
const (
	codeInvalidRequest     = "invalid_request"
	codeSandboxNotFound    = "sandbox_not_found"
	codeSessionNotFound    = "session_not_found"
	codeAttachmentNotFound = "attachment_not_found"
	codeSandboxOutdated    = "sandbox_outdated"
	codeOwnerAway          = "owner_away"
	codeOwnerTyped         = "owner_typed"
	codeSessionExists      = "session_exists"
	codeTooLarge           = "too_large"
	codeLengthRequired     = "length_required"
	codeUploadRejected     = "upload_rejected"
	codeAgentTimeout       = "agent_timeout"
	codeAgentError         = "agent_error"
	codeInternal           = "internal"
)

type errorBody struct {
	Error errorDetail `json:"error"`
}

type errorDetail struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// writeError responde no envelope de erro padrão: {"error": {"code", "message"}}.
func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, errorBody{Error: errorDetail{Code: code, Message: message}})
}

// writeJSON serializa v como resposta JSON com o status dado.
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
