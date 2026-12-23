package relay

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"time"

	"remote-agents/internal/ids"
	"remote-agents/internal/protocol"
)

const maxSessionBody = 4 << 10

type createSessionRequest struct {
	Name    string                 `json:"name"`
	Command string                 `json:"command"`
	Agent   *protocol.SessionAgent `json:"agent"`
	// Trailers marcam os commits da sessão.
	Trailers []string `json:"trailers"`
	// Requires são os recursos (protocol.Feature*) sem os quais a sessão rodaria
	// outra coisa: se o agentd não os declara, o Relay recusa.
	Requires []string `json:"requires"`
}

// handleCreateSession pede ao agentd uma nova sessão e devolve o nome criado.
func (s *Server) handleCreateSession(w http.ResponseWriter, r *http.Request) {
	var req createSessionRequest
	body := http.MaxBytesReader(w, r.Body, protocol.MaxCommandSize+maxSessionBody)
	if err := json.NewDecoder(body).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "corpo JSON inválido")
		return
	}
	if req.Name != "" && !protocol.ValidID(req.Name) {
		writeError(w, http.StatusBadRequest, codeInvalidRequest,
			"nome de sessão inválido: use letras minúsculas, números e hífens")
		return
	}
	if !protocol.ValidTrailers(req.Trailers) {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "marca dos commits inválida")
		return
	}
	if req.Agent != nil {
		if err := req.Agent.Validate(); err != nil {
			writeError(w, http.StatusBadRequest, codeInvalidRequest, err.Error())
			return
		}
	}
	if len(req.Requires) > 0 && !s.requires(w, r.PathValue("id"), req.Requires...) {
		return
	}
	reply, ok := s.sessionCommand(w, r, func(requestID string) protocol.ControlMessage {
		return protocol.NewCreateSession(requestID, req.Name, req.Command, req.Agent, req.Trailers)
	})
	if ok {
		writeJSON(w, http.StatusCreated, map[string]string{"name": reply.Session})
	}
}

// requires recusa o pedido se o agentd da sandbox não declarou todos os recursos.
func (s *Server) requires(w http.ResponseWriter, sandboxID string, features ...string) bool {
	agent, err := s.hub.agent(sandboxID)
	if err != nil {
		writeError(w, http.StatusNotFound, codeSandboxNotFound, err.Error())
		return false
	}
	for _, feature := range features {
		if !slices.Contains(agent.features, feature) {
			writeError(w, http.StatusConflict, codeSandboxOutdated, "o agentd desta sandbox não conhece o recurso "+feature)
			return false
		}
	}
	return true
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

// handleSendInput digita um texto (seguido de Enter) numa sessão: é assim que
// a plataforma entrega uma nova instrução a um agente que já está trabalhando.
func (s *Server) handleSendInput(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	var req struct {
		Text string `json:"text"`
	}
	body := http.MaxBytesReader(w, r.Body, protocol.MaxInputSize+maxSessionBody)
	if err := json.NewDecoder(body).Decode(&req); err != nil || !protocol.ValidID(name) || req.Text == "" {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "informe a sessão e o texto")
		return
	}
	if _, ok := s.sessionCommand(w, r, func(requestID string) protocol.ControlMessage {
		return protocol.NewSendInput(requestID, name, req.Text)
	}); ok {
		w.WriteHeader(http.StatusNoContent)
	}
}

// handleSuggest digita um texto que o dono aceitou, se o agente espera uma instrução,
// e devolve o que houve com ele. Um 4xx garante que nada foi digitado.
func (s *Server) handleSuggest(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	var req struct {
		CreatedAt time.Time `json:"createdAt"`
		Text      string    `json:"text"`
		LineEmpty bool      `json:"lineEmpty"`
	}
	body := http.MaxBytesReader(w, r.Body, 6*protocol.MaxInputSize+maxSessionBody) // "<" vira \u003c
	if err := json.NewDecoder(body).Decode(&req); err != nil || !protocol.ValidID(name) || req.Text == "" || len(req.Text) > protocol.MaxInputSize {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "informe a sessão e o texto")
		return
	}
	if !s.requires(w, r.PathValue("id"), protocol.FeatureSuggest) {
		return
	}
	reply, ok := s.sessionCommand(w, r, func(requestID string) protocol.ControlMessage {
		return protocol.NewSuggestInput(requestID, name, req.CreatedAt, req.Text, req.LineEmpty)
	})
	if ok {
		writeJSON(w, http.StatusOK, map[string]string{"delivery": reply.Delivery})
	}
}

// sessionCommand envia o comando ao agentd e traduz falhas em respostas HTTP.
// Devolve ok=false quando já respondeu com erro.
func (s *Server) sessionCommand(
	w http.ResponseWriter, r *http.Request, build func(requestID string) protocol.ControlMessage,
) (protocol.ControlMessage, bool) {
	return s.commandWithin(s.cfg.CallTimeout, w, r, build)
}

// commandWithin é sessionCommand com outro prazo para a resposta.
func (s *Server) commandWithin(
	limit time.Duration, w http.ResponseWriter, r *http.Request, build func(requestID string) protocol.ControlMessage,
) (protocol.ControlMessage, bool) {
	requestID := ids.Hex(16)
	ctx, cancel := context.WithTimeout(r.Context(), limit)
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
	case protocol.ErrCodeAgentBusy, protocol.ErrCodeAgentWaiting, protocol.ErrCodeAgentUnknown, protocol.ErrCodeDraft:
		return http.StatusConflict, agentCode
	case protocol.ErrCodeBrowser, protocol.ErrCodeBrowserMemory:
		return http.StatusUnprocessableEntity, agentCode
	default:
		return http.StatusBadGateway, codeAgentError
	}
}
