package api

import (
	"net/http"

	"remote-agents/internal/controlplane/connections"
)

func (in *Integrations) listConnections(w http.ResponseWriter, r *http.Request) {
	list, err := in.Connections.List(r.Context(), UserFrom(r))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeList(w, r, connectionList, list)
}

type connectionServers struct {
	Items []connections.Server `json:"items"`
}

// connectionServers diz onde dá para conectar uma conta, e em que endereço.
func (in *Integrations) connectionServers(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, connectionServers{in.Connections.Servers()})
}

func (in *Integrations) createConnection(w http.ResponseWriter, r *http.Request) {
	var req connections.Request
	if !DecodeJSON(w, r, &req) {
		return
	}
	c, err := in.Connections.Create(r.Context(), UserFrom(r), req)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, c)
}

func (in *Integrations) patchConnection(w http.ResponseWriter, r *http.Request) {
	var req connections.Patch
	if !DecodeJSON(w, r, &req) {
		return
	}
	c, err := in.Connections.Update(r.Context(), UserFrom(r), r.PathValue("id"), req)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, c)
}

func (in *Integrations) deleteConnection(w http.ResponseWriter, r *http.Request) {
	if err := in.Connections.Delete(r.Context(), UserFrom(r), r.PathValue("id")); err != nil {
		writeDomainError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// connectionPermissions confere ao vivo o que o token da conta permite.
func (in *Integrations) connectionPermissions(w http.ResponseWriter, r *http.Request) {
	report, err := in.Connections.Permissions(r.Context(), UserFrom(r), r.PathValue("id"))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, report)
}

// connectionUsage diz o que usa a conta, para a pessoa ver antes de apagá-la.
func (in *Integrations) connectionUsage(w http.ResponseWriter, r *http.Request) {
	usage, err := in.Connections.Usage(r.Context(), UserFrom(r), r.PathValue("id"))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, usage)
}

// matchConnection diz qual conta o repositório de repoUrl usaria.
func (in *Integrations) matchConnection(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	match, err := in.Connections.Match(r.Context(), UserFrom(r), connections.MatchQuery{
		RepoURL: query.Get("repoUrl"), TeamID: query.Get("teamId"), ConnectionID: query.Get("connectionId"), Unattended: query.Get("unattended") == "true",
		Existing: query.Get("existing") == "true",
	})
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, match)
}
