package api

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/protocol"
)

// handleAgentRenew troca a credencial do agentd. A resposta só vai para ele.
func (s *Server) handleAgentRenew(w http.ResponseWriter, r *http.Request) {
	var req protocol.RenewRequest
	if !DecodeJSON(w, r, &req) {
		return
	}
	reply, err := s.svc.RenewAgent(r.Context(), r.Header.Get(protocol.SandboxHeader), req.Credential)
	if err != nil {
		s.refuseAgent(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, reply)
}

// handleAgentBoot diz ao Relay se o token do ambiente da sandbox ainda serve.
func (s *Server) handleAgentBoot(w http.ResponseWriter, r *http.Request) {
	var issued time.Time
	if ms, err := strconv.ParseInt(r.URL.Query().Get(protocol.BootIssuedParam), 10, 64); err == nil {
		issued = time.UnixMilli(ms)
	}
	if err := s.svc.CheckBootToken(r.Context(), r.Header.Get(protocol.SandboxHeader), issued); err != nil {
		s.refuseAgent(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// refuseAgent responde o mesmo a toda recusa. Um 404, para o Relay, seria um
// control plane sem estas rotas.
func (s *Server) refuseAgent(w http.ResponseWriter, err error) {
	if errors.Is(err, cp.ErrNotFound) || errors.Is(err, cp.ErrForbidden) || errors.Is(err, cp.ErrConflict) {
		writeError(w, http.StatusForbidden, "access_refused", "a sandbox não tem mais acesso à plataforma")
		return
	}
	writeDomainError(w, err)
}
