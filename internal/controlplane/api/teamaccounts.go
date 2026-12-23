package api

import (
	"fmt"
	"net/http"
	"strconv"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/connections"
	"remote-agents/internal/controlplane/scm"
)

// teamAccountRoutes expõe as contas de código dos times. Como as pessoais, são
// credenciais: nenhuma rota aceita token de API.
func (in *Integrations) teamAccountRoutes(s *Server, mux *http.ServeMux) {
	s.routes(mux,
		route{
			pattern: "GET /api/v1/teams/{id}/connections", summary: "Lista as contas de código do time", handler: in.listTeamAccounts,
			note: "`rules` diz se o time pode ter contas e se a lista de uma pode ser \"todos\". Só quem cuida das contas recebe `createdBy`.", out: connections.TeamAccounts{},
		},
		route{
			pattern: "POST /api/v1/teams/{id}/connections", summary: "Cadastra uma conta de código no time", handler: in.createTeamAccount,
			note: "Se alguém já usa a conta como pessoal, a resposta é 409 (`personal_account`) até vir `confirm`.",
			body: connections.Request{}, needs: []string{"provider", "token", "repositories"}, status: http.StatusCreated, out: cp.Connection{},
		},
		route{
			pattern: "GET /api/v1/teams/{id}/installations", summary: "Lista onde a pessoa pode usar um GitHub App como conta do time", handler: in.listInstallations,
			note: "Só as aplicações com chave privada. `connected` falso: a pessoa precisa conectar a própria conta por essa aplicação, para provar o que administra.", out: installationsView{},
		},
		route{
			pattern: "GET /api/v1/teams/{id}/installations/{installationId}/repositories", summary: "Lista os repositórios da instalação que a pessoa administra", handler: in.installationRepositories,
			query: []param{{name: "appId", about: "A aplicação"}}, out: connections.AdministeredRepos{},
		},
		route{
			pattern: "POST /api/v1/teams/{id}/installations", summary: "Cadastra no time a conta de um GitHub App instalado", handler: in.installTeamAccount,
			note: "Quem pede precisa administrar cada repositório da lista. Ela é de repositórios um a um, sem grupos.",
			body: connections.InstallRequest{}, needs: []string{"appId", "installationId", "repositories"}, status: http.StatusCreated, out: cp.Connection{},
		},
		route{
			pattern: "PUT /api/v1/teams/{id}/connections/{connectionId}/installation", summary: "Passa a conta do time para um GitHub App instalado, ou confirma o que ela usa", handler: in.reinstallTeamAccount,
			note: "A conta continua a mesma para sandboxes e gatilhos. Se ela passaria a ser de outro usuário, a resposta é 409 (`identity_change`) até vir `confirm`.",
			body: connections.ReinstallRequest{}, needs: []string{"appId", "installationId", "repositories"}, out: cp.Connection{},
		},
		route{pattern: "PATCH /api/v1/teams/{id}/connections/{connectionId}", summary: "Muda uma conta de código do time", handler: in.patchTeamAccount, body: connections.Patch{}, out: cp.Connection{}},
		route{pattern: "DELETE /api/v1/teams/{id}/connections/{connectionId}", summary: "Apaga uma conta de código do time", handler: in.deleteTeamAccount},
		route{pattern: "GET /api/v1/teams/{id}/connections/{connectionId}/permissions", summary: "Confere o que o token da conta do time permite", handler: in.teamAccountPermissions, out: scm.TokenReport{}},
		route{pattern: "GET /api/v1/teams/{id}/connections/{connectionId}/usage", summary: "Mostra o que usa a conta do time", handler: in.teamAccountUsage, out: connections.Usage{}},
		route{
			pattern: "GET /api/v1/teams/{id}/connections/{connectionId}/repositories", summary: "Procura repositórios que a conta do time alcança", handler: in.teamAccountRepositories,
			note:  "Os membros recebem só os liberados, sem aviso do que ficou de fora.",
			query: []param{{name: "search", about: "Parte do caminho"}, {name: "page", about: "Página, a partir de 1"}}, out: connections.RepoResults{},
		},
		route{
			pattern: "POST /api/v1/teams/{id}/connections/{connectionId}/repositories/impact", summary: "Mostra o que uma lista nova da conta do time pararia", handler: in.teamAccountImpact,
			body: cp.RepoRule{}, needs: []string{"all", "only"}, out: connections.Usage{},
		},
	)
}

// team são as contas do time do endereço.
func (in *Integrations) team(r *http.Request) *connections.Service {
	return in.Connections.Team(r.PathValue("id"))
}

func (in *Integrations) listTeamAccounts(w http.ResponseWriter, r *http.Request) {
	respond(w, http.StatusOK)(in.team(r).Accounts(r.Context(), UserFrom(r)))
}

func (in *Integrations) createTeamAccount(w http.ResponseWriter, r *http.Request) {
	var req connections.Request
	if DecodeJSON(w, r, &req) {
		respond(w, http.StatusCreated)(in.team(r).Create(r.Context(), UserFrom(r), req))
	}
}

func (in *Integrations) patchTeamAccount(w http.ResponseWriter, r *http.Request) {
	var req connections.Patch
	if DecodeJSON(w, r, &req) {
		respond(w, http.StatusOK)(in.team(r).Update(r.Context(), UserFrom(r), r.PathValue("connectionId"), req))
	}
}

func (in *Integrations) deleteTeamAccount(w http.ResponseWriter, r *http.Request) {
	if _, err := in.team(r).Delete(r.Context(), UserFrom(r), r.PathValue("connectionId")); err != nil {
		writeDomainError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (in *Integrations) teamAccountPermissions(w http.ResponseWriter, r *http.Request) {
	respond(w, http.StatusOK)(in.team(r).Permissions(r.Context(), UserFrom(r), r.PathValue("connectionId")))
}

func (in *Integrations) teamAccountUsage(w http.ResponseWriter, r *http.Request) {
	respond(w, http.StatusOK)(in.team(r).Usage(r.Context(), UserFrom(r), r.PathValue("connectionId")))
}

func (in *Integrations) teamAccountRepositories(w http.ResponseWriter, r *http.Request) {
	searchRepositories(w, r, in.team(r), r.PathValue("connectionId"))
}

func (in *Integrations) teamAccountImpact(w http.ResponseWriter, r *http.Request) {
	var rule cp.RepoRule
	if DecodeJSON(w, r, &rule) {
		respond(w, http.StatusOK)(in.team(r).Impact(r.Context(), UserFrom(r), r.PathValue("connectionId"), rule))
	}
}

type installationsView struct {
	Items []connections.AppInstallations `json:"items"`
}

func (in *Integrations) listInstallations(w http.ResponseWriter, r *http.Request) {
	list, err := in.team(r).Installations(r.Context(), UserFrom(r))
	respond(w, http.StatusOK)(installationsView{list}, err)
}

func (in *Integrations) installationRepositories(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("installationId"), 10, 64)
	if err != nil {
		writeDomainError(w, fmt.Errorf("%w: a instalação é um número", cp.ErrInvalidInput))
		return
	}
	respond(w, http.StatusOK)(in.team(r).InstallationRepositories(r.Context(), UserFrom(r), r.URL.Query().Get("appId"), id))
}

func (in *Integrations) installTeamAccount(w http.ResponseWriter, r *http.Request) {
	var req connections.InstallRequest
	if DecodeJSON(w, r, &req) {
		respond(w, http.StatusCreated)(in.team(r).Install(r.Context(), UserFrom(r), req))
	}
}

func (in *Integrations) reinstallTeamAccount(w http.ResponseWriter, r *http.Request) {
	var req connections.ReinstallRequest
	if DecodeJSON(w, r, &req) {
		respond(w, http.StatusOK)(in.team(r).Reinstall(r.Context(), UserFrom(r), r.PathValue("connectionId"), req))
	}
}
