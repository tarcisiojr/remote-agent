package relay

import (
	"encoding/json"
	"net/http"

	"remote-agents/internal/protocol"
)

// maxEnvBody comporta o maior valor com o envelope JSON e escapes.
const maxEnvBody = 2*protocol.MaxEnvValue + 1024

// handleSetEnv entrega à sandbox ligada uma variável que a pessoa salvou ou
// apagou depois de criá-la. O valor não é registrado em lugar nenhum aqui.
func (s *Server) handleSetEnv(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	var req struct {
		Value string `json:"value"`
	}
	if r.Method == http.MethodPut {
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxEnvBody)).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, codeInvalidRequest, "informe o valor")
			return
		}
	}
	msg := func(requestID string) protocol.ControlMessage {
		if r.Method == http.MethodDelete {
			return protocol.NewUnsetEnv(requestID, name)
		}
		return protocol.NewSetEnv(requestID, name, req.Value)
	}
	if err := msg("x").Validate(); err != nil {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "nome ou valor de variável inválido")
		return
	}
	if _, ok := s.sessionCommand(w, r, msg); ok {
		w.WriteHeader(http.StatusNoContent)
	}
}

// handleSessionNote anota numa sessão o que o agente pediu à pessoa.
func (s *Server) handleSessionNote(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Text string `json:"text"`
		Want string `json:"want"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4*protocol.MaxNoteText)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "informe a anotação")
		return
	}
	session := r.PathValue("name")
	msg := func(requestID string) protocol.ControlMessage {
		return protocol.NewSessionNote(requestID, session, req.Text, req.Want)
	}
	if err := msg("x").Validate(); err != nil {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "anotação inválida")
		return
	}
	if _, ok := s.sessionCommand(w, r, msg); ok {
		w.WriteHeader(http.StatusNoContent)
	}
}

// handleApplyProfile pede à sandbox que busque e aplique o perfil de agora.
func (s *Server) handleApplyProfile(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.sessionCommand(w, r, protocol.NewApplyProfile); ok {
		w.WriteHeader(http.StatusNoContent)
	}
}

// handleRefreshEnv pede à sandbox que busque as variáveis de agora.
func (s *Server) handleRefreshEnv(w http.ResponseWriter, r *http.Request) {
	if !s.requires(w, r.PathValue("id"), protocol.FeatureVariables) {
		return
	}
	if _, ok := s.sessionCommand(w, r, protocol.NewRefreshEnv); ok {
		w.WriteHeader(http.StatusNoContent)
	}
}

// handleWorkspace pergunta à sandbox o que mudou no workspace: o resumo ou,
// com ?path=, o diff de um arquivo. A resposta do agentd vai como veio.
func (s *Server) handleWorkspace(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Query().Get("path")
	msg := func(requestID string) protocol.ControlMessage { return protocol.NewWorkspace(requestID, path) }
	if err := msg("x").Validate(); err != nil {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "caminho inválido")
		return
	}
	if reply, ok := s.sessionCommand(w, r, msg); ok {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(reply.Data)
	}
}
