package api

import (
	"net/http"
	"strconv"

	"remote-agents/internal/controlplane/network"
)

func (n *NetworkRoutes) handleBlueprintNetwork(w http.ResponseWriter, r *http.Request) {
	view, err := n.Network.List(r.Context(), UserFrom(r), r.PathValue("id"))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (n *NetworkRoutes) handleSetBlueprintNetwork(w http.ResponseWriter, r *http.Request) {
	var body network.ListRequest
	if !DecodeJSON(w, r, &body) {
		return
	}
	view, err := n.Network.SetList(r.Context(), UserFrom(r), r.PathValue("id"), body)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (n *NetworkRoutes) handleClearBlueprintNetwork(w http.ResponseWriter, r *http.Request) {
	// Sem um número, a revisão não é a de lista nenhuma: a recusa é a mesma.
	revision, _ := strconv.Atoi(r.URL.Query().Get("revision"))
	if err := n.Network.ClearList(r.Context(), UserFrom(r), r.PathValue("id"), revision); err != nil {
		writeDomainError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
