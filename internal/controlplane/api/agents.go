package api

import (
	"cmp"
	"net/http"

	cp "remote-agents/internal/controlplane"
)

// agentRoutes expõe os agentes homologados: todos veem, para escolher na
// sessão; só o administrador muda.
func (s *Server) agentRoutes(mux *http.ServeMux) {
	s.routes(mux,
		route{pattern: "GET /api/v1/agents", summary: "Lista os agentes cadastrados", handler: s.handleAgents, out: agentsView{}, note: "`blocked` diz por que as regras da organização deixam o agente fora das sandboxes novas; as que já o têm continuam com ele."},
		route{pattern: "PUT /api/v1/agents", summary: "Escolhe os agentes homologados e o padrão", handler: s.handleSetAgents, action: cp.ManageAgents, body: cp.AgentSettings{}, needs: []string{"enabled", "default"}},
		route{pattern: "DELETE /api/v1/agents", summary: "Volta à escolha da instalação", handler: s.handleResetAgents, action: cp.ManageAgents},
		route{
			pattern: "POST /api/v1/agents/custom", summary: "Cadastra um agente", handler: s.handleSaveAgent(true), action: cp.ManageAgents,
			body: cp.Agent{}, needs: []string{"id", "name", "args"}, status: http.StatusCreated, out: cp.Agent{},
		},
		route{
			pattern: "PUT /api/v1/agents/custom/{id}", summary: "Altera um agente cadastrado", handler: s.handleSaveAgent(false), action: cp.ManageAgents,
			body: cp.Agent{}, needs: []string{"name", "args"}, out: cp.Agent{},
		},
		route{pattern: "DELETE /api/v1/agents/custom/{id}", summary: "Apaga um agente cadastrado", handler: s.handleDeleteAgent, action: cp.ManageAgents},
	)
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

type agentsView struct {
	Items []agentView `json:"items"`
}

// agentView é o agente e por que ele fica fora das sandboxes novas.
type agentView struct {
	cp.Agent
	Blocked string `json:"blocked,omitempty"`
	// MCPServers diz se ele recebe os servidores MCP do cadastro.
	MCPServers bool `json:"mcpServers"`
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
	admin := cp.Can(UserFrom(r), cp.ManageAgents, cp.OrgWide)
	blocked, err := s.svc.BlockedAgents(r.Context(), agents)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	items := make([]agentView, len(agents))
	for i, a := range agents {
		items[i] = agentView{publicAgent(a, admin), blocked[cmp.Or(a.LoginOf, a.ID)], a.TakesMCP()}
	}
	writeJSON(w, http.StatusOK, agentsView{items})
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
