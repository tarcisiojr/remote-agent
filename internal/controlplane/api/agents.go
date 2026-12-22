package api

import (
	"net/http"

	cp "remote-agents/internal/controlplane"
)

// agentRoutes expõe os agentes homologados: todos veem, para escolher na
// sessão; só o administrador muda.
func (s *Server) agentRoutes(mux *http.ServeMux) {
	mux.Handle("GET /api/v1/agents", s.User(s.handleAgents))
	mux.Handle("PUT /api/v1/agents", s.User(s.Allowed(cp.ManageAgents, s.handleSetAgents)))
	mux.Handle("DELETE /api/v1/agents", s.User(s.Allowed(cp.ManageAgents, s.handleResetAgents)))
	mux.Handle("POST /api/v1/agents/custom", s.User(s.Allowed(cp.ManageAgents, s.handleSaveAgent(true))))
	mux.Handle("PUT /api/v1/agents/custom/{id}", s.User(s.Allowed(cp.ManageAgents, s.handleSaveAgent(false))))
	mux.Handle("DELETE /api/v1/agents/custom/{id}", s.User(s.Allowed(cp.ManageAgents, s.handleDeleteAgent)))
}

// handleSaveAgent cadastra (create) ou altera um agente.
func (s *Server) handleSaveAgent(create bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var a cp.Agent
		if !DecodeJSON(w, r, &a) {
			return
		}
		status := http.StatusCreated
		if !create {
			a.ID, status = r.PathValue("id"), http.StatusOK
		}
		saved, err := s.svc.SaveAgent(r.Context(), UserFrom(r), a, create)
		if err != nil {
			writeDomainError(w, err)
			return
		}
		writeJSON(w, status, publicAgent(saved, true))
	}
}

// publicAgent tira o endereço interno da imagem e, para quem não administra,
// os detalhes da instalação: o que interessa é se o agente está pronto.
func publicAgent(a cp.Agent, admin bool) cp.Agent {
	a.Image = ""
	if !admin {
		a.Install, a.BuildLog = "", ""
	}
	return a
}

func (s *Server) handleDeleteAgent(w http.ResponseWriter, r *http.Request) {
	if err := s.svc.DeleteAgent(r.Context(), UserFrom(r), r.PathValue("id")); err != nil {
		writeDomainError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleAgents(w http.ResponseWriter, r *http.Request) {
	agents, err := s.svc.Agents(r.Context())
	if err != nil {
		writeDomainError(w, err)
		return
	}
	admin := cp.Can(UserFrom(r), cp.ManageAgents, cp.Organization)
	for i := range agents {
		agents[i] = publicAgent(agents[i], admin)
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
