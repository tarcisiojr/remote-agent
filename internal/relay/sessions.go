package relay

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"remote-agents/internal/protocol"
)

const maxSessionBody = 4 << 10

type createSessionRequest struct {
	Name string `json:"name"`
}

// handleCreateSession pede ao agentd uma nova sessão e devolve o nome criado.
func (s *Server) handleCreateSession(w http.ResponseWriter, r *http.Request) {
	var req createSessionRequest
	body := http.MaxBytesReader(w, r.Body, maxSessionBody)
	if err := json.NewDecoder(body).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "corpo JSON inválido")
		return
	}
	if req.Name != "" && !protocol.ValidID(req.Name) {
		writeError(w, http.StatusBadRequest, codeInvalidRequest,
			"nome de sessão inválido: use letras minúsculas, números e hífens")
		return
	}
	reply, ok := s.sessionCommand(w, r, func(requestID string) protocol.ControlMessage {
		return protocol.NewCreateSession(requestID, req.Name)
	})
	if ok {
		writeJSON(w, http.StatusCreated, map[string]string{"name": reply.Session})
	}
}

// handleKillSession pede ao agentd que encerre a sessão.
func (s *Server) handleKillSession(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if !protocol.ValidID(name) {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "nome de sessão inválido")
		return
	}
	if _, ok := s.sessionCommand(w, r, func(requestID string) protocol.ControlMessage {
		return protocol.NewKillSession(requestID, name)
	}); ok {
		w.WriteHeader(http.StatusNoContent)
	}
}

// sessionCommand envia o comando ao agentd e traduz falhas em respostas HTTP.
// Devolve ok=false quando já respondeu com erro.
func (s *Server) sessionCommand(
	w http.ResponseWriter, r *http.Request, build func(requestID string) protocol.ControlMessage,
) (protocol.ControlMessage, bool) {
	requestID, err := newID()
	if err != nil {
		writeError(w, http.StatusInternalServerError, codeInternal, "erro interno")
		return protocol.ControlMessage{}, false
	}
	ctx, cancel := context.WithTimeout(r.Context(), s.cfg.CallTimeout)
	defer cancel()

	reply, err := s.hub.call(ctx, r.PathValue("id"), build(requestID))
	switch {
	case errors.Is(err, ErrSandboxNotFound):
		writeError(w, http.StatusNotFound, codeSandboxNotFound, err.Error())
		return reply, false
	case errors.Is(err, context.DeadlineExceeded):
		writeError(w, http.StatusGatewayTimeout, codeAgentTimeout, "a sandbox não respondeu a tempo")
		return reply, false
	case err != nil:
		writeError(w, http.StatusBadGateway, codeAgentError, "falha ao falar com a sandbox")
		return reply, false
	}
	if reply.Error == "" {
		return reply, true
	}
	status, code := replyErrorStatus(reply.ErrorCode)
	writeError(w, status, code, reply.Error)
	return reply, false
}

// replyErrorStatus mapeia o código de erro do agentd para status e código da API.
func replyErrorStatus(agentCode string) (int, string) {
	switch agentCode {
	case protocol.ErrCodeSessionExists:
		return http.StatusConflict, codeSessionExists
	case protocol.ErrCodeSessionNotFound:
		return http.StatusNotFound, codeSessionNotFound
	case protocol.ErrCodeInvalid:
		return http.StatusBadRequest, codeInvalidRequest
	default:
		return http.StatusBadGateway, codeAgentError
	}
}
