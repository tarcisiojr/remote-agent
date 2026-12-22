package api

import (
	"cmp"
	"net/http"
	"strconv"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/connections"
	"remote-agents/internal/controlplane/teams"
)

// repositoryRoutes expõe os repositórios que a organização e os times liberam.
// Nenhuma aceita token de API: ele não pode mudar o que o limita.
func (s *Server) repositoryRoutes(mux *http.ServeMux) {
	needs := []string{"all", "only"}
	changes := append(needs, "previous")
	s.routes(mux,
		route{pattern: "GET /api/v1/organization/repositories", summary: "Mostra os repositórios que a organização libera", handler: s.handleOrganizationRepos, out: cp.RepoRule{}},
		route{
			pattern: "PUT /api/v1/organization/repositories", summary: "Muda os repositórios que a organização libera", handler: s.handleSetOrganizationRepos,
			note: "Com `all` falso, só valem os de `only`; vazia, nenhum. Vale na hora. `previous` é a lista lida antes: se não é mais a que vale, a resposta é 409.", body: cp.RepoRuleChange{}, needs: changes, out: cp.RepoRule{},
		},
		route{pattern: "POST /api/v1/organization/repositories/impact", summary: "Conta o que uma lista nova pararia na organização", handler: s.handleOrganizationImpact, body: cp.RepoRule{}, needs: needs, out: teams.RepoImpact{}},
		route{pattern: "GET /api/v1/teams/{id}/repositories", summary: "Mostra os repositórios que o time libera", handler: s.handleTeamRepos, out: cp.RepoRule{}},
		route{
			pattern: "PUT /api/v1/teams/{id}/repositories", summary: "Muda os repositórios que o time libera", handler: s.handleSetTeamRepos,
			note: "Vale junto com a da organização: nunca amplia. `previous`, como na da organização.", body: cp.RepoRuleChange{}, needs: changes, out: cp.RepoRule{},
		},
		route{pattern: "POST /api/v1/teams/{id}/repositories/impact", summary: "Conta o que uma lista nova pararia no time", handler: s.handleTeamImpact, body: cp.RepoRule{}, needs: needs, out: teams.RepoImpact{}},
	)
}

func (s *Server) handleOrganizationRepos(w http.ResponseWriter, r *http.Request) {
	respond(w, http.StatusOK)(s.teams.OrganizationRepos(r.Context(), UserFrom(r)))
}

func (s *Server) handleSetOrganizationRepos(w http.ResponseWriter, r *http.Request) {
	var change cp.RepoRuleChange
	if DecodeJSON(w, r, &change) {
		respond(w, http.StatusOK)(s.teams.SetOrganizationRepos(r.Context(), UserFrom(r), change))
	}
}

func (s *Server) handleOrganizationImpact(w http.ResponseWriter, r *http.Request) {
	var rule cp.RepoRule
	if DecodeJSON(w, r, &rule) {
		respond(w, http.StatusOK)(s.teams.OrganizationImpact(r.Context(), UserFrom(r), rule))
	}
}

func (s *Server) handleTeamRepos(w http.ResponseWriter, r *http.Request) {
	respond(w, http.StatusOK)(s.teams.TeamRepos(r.Context(), UserFrom(r), r.PathValue("id")))
}

func (s *Server) handleSetTeamRepos(w http.ResponseWriter, r *http.Request) {
	var change cp.RepoRuleChange
	if DecodeJSON(w, r, &change) {
		respond(w, http.StatusOK)(s.teams.SetTeamRepos(r.Context(), UserFrom(r), r.PathValue("id"), change))
	}
}

func (s *Server) handleTeamImpact(w http.ResponseWriter, r *http.Request) {
	var rule cp.RepoRule
	if DecodeJSON(w, r, &rule) {
		respond(w, http.StatusOK)(s.teams.TeamImpact(r.Context(), UserFrom(r), r.PathValue("id"), rule))
	}
}

// connectionRepositories procura repositórios com o token da conta.
func (in *Integrations) connectionRepositories(w http.ResponseWriter, r *http.Request) {
	searchRepositories(w, r, in.Connections, r.PathValue("id"))
}

func searchRepositories(w http.ResponseWriter, r *http.Request, accounts *connections.Service, id string) {
	query := r.URL.Query()
	page, err := strconv.Atoi(cmp.Or(query.Get("page"), "1"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_parameter", "page é um número a partir de 1")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	respond(w, http.StatusOK)(accounts.Repositories(r.Context(), UserFrom(r), id, connections.RepoSearch{
		Term: query.Get("search"), Page: page, TeamID: query.Get("teamId"),
	}))
}

// connectionImpact mostra ao dono o que pararia com uma lista nova na conta.
func (in *Integrations) connectionImpact(w http.ResponseWriter, r *http.Request) {
	var rule cp.RepoRule
	if DecodeJSON(w, r, &rule) {
		respond(w, http.StatusOK)(in.Connections.Impact(r.Context(), UserFrom(r), r.PathValue("id"), rule))
	}
}
