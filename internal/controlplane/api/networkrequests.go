package api

import (
	"net/http"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/network"
)

type identityBody struct {
	State     string    `json:"state"`
	CheckedAt time.Time `json:"checkedAt,omitzero"`
}

func (n *NetworkRoutes) handleIdentity(w http.ResponseWriter, r *http.Request) {
	identity, err := n.Network.Identity(r.Context())
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, identityBody{identity.State, identity.CheckedAt})
}

func (n *NetworkRoutes) handleSandboxNetwork(w http.ResponseWriter, r *http.Request) {
	view, err := n.Network.Sandbox(r.Context(), UserFrom(r), r.PathValue("id"))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (n *NetworkRoutes) handleRequests(w http.ResponseWriter, r *http.Request) {
	list, err := n.Network.Requests(r.Context(), UserFrom(r))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeList(w, r, networkRequestList, list)
}

func (n *NetworkRoutes) handleRequest(w http.ResponseWriter, r *http.Request) {
	var body network.NewRequest
	if !DecodeJSON(w, r, &body) {
		return
	}
	view, err := n.Network.Request(r.Context(), UserFrom(r), body)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, view)
}

func (n *NetworkRoutes) handleWithdraw(w http.ResponseWriter, r *http.Request) {
	if err := n.Network.Withdraw(r.Context(), UserFrom(r), r.PathValue("id")); err != nil {
		writeDomainError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (n *NetworkRoutes) handleApprove(w http.ResponseWriter, r *http.Request) {
	var body network.Approval
	if !DecodeJSON(w, r, &body) {
		return
	}
	view, err := n.Network.Approve(r.Context(), UserFrom(r), r.PathValue("id"), body)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (n *NetworkRoutes) handleReject(w http.ResponseWriter, r *http.Request) {
	var body network.Rejection
	if !DecodeJSON(w, r, &body) {
		return
	}
	view, err := n.Network.Reject(r.Context(), UserFrom(r), r.PathValue("id"), body)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (n *NetworkRoutes) handleGrants(w http.ResponseWriter, r *http.Request) {
	list, err := n.Network.Grants(r.Context(), UserFrom(r))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeList(w, r, networkGrantList, list)
}

func (n *NetworkRoutes) handleRevoke(w http.ResponseWriter, r *http.Request) {
	n.revoke(w, r, cp.NetworkTarget{BlueprintID: r.PathValue("blueprint")})
}

func (n *NetworkRoutes) handleRevokeTeam(w http.ResponseWriter, r *http.Request) {
	n.revoke(w, r, cp.NetworkTarget{TeamID: r.PathValue("id")})
}

func (n *NetworkRoutes) revoke(w http.ResponseWriter, r *http.Request, of cp.NetworkTarget) {
	if err := n.Network.Revoke(r.Context(), UserFrom(r), of, r.PathValue("host")); err != nil {
		writeDomainError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (n *NetworkRoutes) handleTeamNetwork(w http.ResponseWriter, r *http.Request) {
	view, err := n.Network.Team(r.Context(), UserFrom(r), r.PathValue("id"))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}
