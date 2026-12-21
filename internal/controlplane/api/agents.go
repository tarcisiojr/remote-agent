package api

import (
	"net/http"

	cp "remote-agents/internal/controlplane"
)

// agentRoutes expõe os agentes homologados: todos veem, para escolher na
// sessão; só o administrador muda.
func (s *Server) agentRoutes(mux *http.ServeMux) {
	mux.Handle("GET /api/v1/agents", s.User(s.handleAgents))
	mux.Handle("PUT /api/v1/agents", s.User(s.Admin(s.handleSetAgents)))
	mux.Handle("DELETE /api/v1/agents", s.User(s.Admin(s.handleResetAgents)))
}

func (s *Server) handleAgents(w http.ResponseWriter, r *http.Request) {
	agents, err := s.svc.Agents(r.Context())
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string][]cp.Agent{"items": agents})
}

func (s *Server) handleSetAgents(w http.ResponseWriter, r *http.Request) {
	var a cp.AgentSettings
	if DecodeJSON(w, r, &a) {
		s.setAgents(w, r, &a)
	}
}

func (s *Server) handleResetAgents(w http.ResponseWriter, r *http.Request) { s.setAgents(w, r, nil) }

func (s *Server) setAgents(w http.ResponseWriter, r *http.Request, a *cp.AgentSettings) {
	if err := s.svc.SetAgents(r.Context(), UserFrom(r), a); err != nil {
		writeDomainError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
