package api

import (
	"net/http"

	cp "remote-agents/internal/controlplane"
)

func (s *Server) teamRoutes(mux *http.ServeMux) {
	mux.Handle("GET /api/v1/organization", s.User(s.handleOrganization))
	mux.Handle("PUT /api/v1/organization", s.User(s.handleSetOrganization))
	mux.Handle("GET /api/v1/teams", s.User(s.handleListTeams))
	mux.Handle("POST /api/v1/teams", s.User(s.handleCreateTeam))
	mux.Handle("GET /api/v1/teams/{id}", s.User(s.handleGetTeam))
	mux.Handle("PUT /api/v1/teams/{id}", s.User(s.handleUpdateTeam))
	mux.Handle("DELETE /api/v1/teams/{id}", s.User(s.handleDeleteTeam))
	mux.Handle("GET /api/v1/teams/{id}/members", s.User(s.handleListMembers))
	mux.Handle("POST /api/v1/teams/{id}/members", s.User(s.handleAddMember))
	mux.Handle("PUT /api/v1/teams/{id}/members/{userId}", s.User(s.handleSetMember))
	mux.Handle("DELETE /api/v1/teams/{id}/members/{userId}", s.User(s.handleRemoveMember))
}

func (s *Server) handleOrganization(w http.ResponseWriter, r *http.Request) {
	respond(w, http.StatusOK)(s.teams.Organization(r.Context()))
}

func (s *Server) handleSetOrganization(w http.ResponseWriter, r *http.Request) {
	var req cp.Organization
	if !DecodeJSON(w, r, &req) {
		return
	}
	respond(w, http.StatusOK)(s.teams.SetOrganization(r.Context(), UserFrom(r), req))
}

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
	var req struct {
		Name string `json:"name"`
	}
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
	var req struct {
		Name   string        `json:"name"`
		Policy cp.TeamPolicy `json:"policy"`
	}
	if !DecodeJSON(w, r, &req) {
		return
	}
	t, err := s.teams.Update(r.Context(), UserFrom(r), r.PathValue("id"), req.Name, req.Policy)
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
	var req struct {
		Email string      `json:"email"`
		Role  cp.TeamRole `json:"role"`
	}
	if !DecodeJSON(w, r, &req) {
		return
	}
	respond(w, http.StatusCreated)(s.teams.Add(r.Context(), UserFrom(r), r.PathValue("id"), req.Email, req.Role))
}

func (s *Server) handleSetMember(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Role cp.TeamRole `json:"role"`
	}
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
