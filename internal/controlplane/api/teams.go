package api

import (
	"net/http"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/teams"
)

func (s *Server) teamRoutes(mux *http.ServeMux) {
	s.repositoryRoutes(mux)
	s.policyFileRoutes(mux)
	s.routes(mux,
		route{pattern: "GET /api/v1/organization", summary: "Mostra a organização e as regras dela", handler: s.handleOrganization, out: cp.Organization{}},
		route{pattern: "PUT /api/v1/organization", summary: "Muda a organização", handler: s.handleSetOrganization, body: teamBody{}, needs: []string{"name"}, out: cp.Organization{}},
		route{pattern: "GET /api/v1/teams", summary: "Lista os times", handler: s.handleListTeams, list: &teamList, out: teamView{}},
		route{pattern: "POST /api/v1/teams", summary: "Cria um time", handler: s.handleCreateTeam, body: newTeamBody{}, needs: []string{"name"}, status: http.StatusCreated, out: teamView{}},
		route{pattern: "GET /api/v1/teams/{id}", summary: "Mostra um time", handler: s.handleGetTeam, out: teamView{}},
		route{pattern: "PUT /api/v1/teams/{id}", summary: "Muda o nome e as regras do time", handler: s.handleUpdateTeam, body: teamBody{}, needs: []string{"name"}, out: teamView{}},
		route{pattern: "DELETE /api/v1/teams/{id}", summary: "Apaga um time", handler: s.handleDeleteTeam},
		route{pattern: "GET /api/v1/teams/{id}/members", summary: "Lista os membros", handler: s.handleListMembers, list: &memberList, out: cp.Member{}},
		route{
			pattern: "POST /api/v1/teams/{id}/members", summary: "Põe uma pessoa no time", handler: s.handleAddMember,
			body: newMember{}, needs: []string{"email", "role"}, status: http.StatusCreated, out: cp.Member{},
		},
		route{
			pattern: "PUT /api/v1/teams/{id}/members/{userId}", summary: "Muda o papel no time", handler: s.handleSetMember,
			body: memberRole{}, needs: []string{"role"}, out: cp.Member{},
		},
		route{pattern: "DELETE /api/v1/teams/{id}/members/{userId}", summary: "Tira a pessoa do time", handler: s.handleRemoveMember},
	)
}

func (s *Server) handleOrganization(w http.ResponseWriter, r *http.Request) {
	respond(w, http.StatusOK)(s.teams.Organization(r.Context()))
}

func (s *Server) handleSetOrganization(w http.ResponseWriter, r *http.Request) {
	var req teamBody
	if !DecodeJSON(w, r, &req) {
		return
	}
	respond(w, http.StatusOK)(s.teams.SetOrganization(r.Context(), UserFrom(r), req.Name, req.Policy, req.Revision))
}

type (
	newTeamBody struct {
		Name string `json:"name"`
	}
	teamBody struct {
		Name   string             `json:"name"`
		Policy teams.PolicyChange `json:"policy"`
		// Revision é a que a pessoa viu: se as regras mudaram desde então, 409.
		Revision string `json:"revision,omitempty"`
	}
	newMember struct {
		Email string      `json:"email"`
		Role  cp.TeamRole `json:"role"`
	}
	memberRole struct {
		Role cp.TeamRole `json:"role"`
	}
)

// teamView é o time com o que quem pediu pode fazer nele.
type teamView struct {
	cp.Team
	Can []cp.Action `json:"can"`
}

func viewTeam(user cp.User, t cp.Team) teamView {
	return teamView{t, cp.Allowed(user, "team:", t.Resource())}
}

func (s *Server) handleListTeams(w http.ResponseWriter, r *http.Request) {
	list, err := s.teams.List(r.Context(), UserFrom(r))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	items := make([]teamView, 0, len(list))
	for _, t := range list {
		items = append(items, viewTeam(UserFrom(r), t))
	}
	writeList(w, r, teamList, items)
}

func (s *Server) handleCreateTeam(w http.ResponseWriter, r *http.Request) {
	var req newTeamBody
	if !DecodeJSON(w, r, &req) {
		return
	}
	t, err := s.teams.Create(r.Context(), UserFrom(r), req.Name)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeCreated(w, http.StatusCreated, "/api/v1/teams/"+t.ID, viewTeam(UserFrom(r), t))
}

func (s *Server) handleGetTeam(w http.ResponseWriter, r *http.Request) {
	t, err := s.teams.Get(r.Context(), UserFrom(r), cp.ViewTeam, r.PathValue("id"))
	respond(w, http.StatusOK)(viewTeam(UserFrom(r), t), err)
}

func (s *Server) handleUpdateTeam(w http.ResponseWriter, r *http.Request) {
	var req teamBody
	if !DecodeJSON(w, r, &req) {
		return
	}
	t, err := s.teams.Update(r.Context(), UserFrom(r), r.PathValue("id"), req.Name, req.Policy, req.Revision)
	respond(w, http.StatusOK)(viewTeam(UserFrom(r), t), err)
}

func (s *Server) handleDeleteTeam(w http.ResponseWriter, r *http.Request) {
	if err := s.teams.Delete(r.Context(), UserFrom(r), r.PathValue("id")); err != nil {
		writeDomainError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleListMembers(w http.ResponseWriter, r *http.Request) {
	list, err := s.teams.Members(r.Context(), UserFrom(r), r.PathValue("id"))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeList(w, r, memberList, list)
}

func (s *Server) handleAddMember(w http.ResponseWriter, r *http.Request) {
	var req newMember
	if !DecodeJSON(w, r, &req) {
		return
	}
	respond(w, http.StatusCreated)(s.teams.Add(r.Context(), UserFrom(r), r.PathValue("id"), req.Email, req.Role))
}

func (s *Server) handleSetMember(w http.ResponseWriter, r *http.Request) {
	var req memberRole
	if !DecodeJSON(w, r, &req) {
		return
	}
	respond(w, http.StatusOK)(s.teams.SetRole(r.Context(), UserFrom(r), r.PathValue("id"), r.PathValue("userId"), req.Role))
}

func (s *Server) handleRemoveMember(w http.ResponseWriter, r *http.Request) {
	if err := s.teams.Remove(r.Context(), UserFrom(r), r.PathValue("id"), r.PathValue("userId")); err != nil {
		writeDomainError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// respond escreve o resultado de uma operação do domínio, ou o erro dela.
func respond(w http.ResponseWriter, status int) func(any, error) {
	return func(v any, err error) {
		if err != nil {
			writeDomainError(w, err)
			return
		}
		writeJSON(w, status, v)
	}
}
