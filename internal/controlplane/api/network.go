package api

import (
	"crypto/subtle"
	"net/http"
	"strings"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/network"
	"remote-agents/internal/protocol"
)

// NetworkRoutes expõe os destinos da internet liberados para as sandboxes e a
// rota interna que o proxy de saída consulta.
type NetworkRoutes struct {
	Network *network.Service
	// Token é o segredo que o proxy apresenta (o mesmo do Relay).
	Token string
}

// Register adiciona as rotas.
func (n *NetworkRoutes) Register(mux *http.ServeMux, s *Server) {
	s.routes(mux,
		route{pattern: "GET /api/v1/network/hosts", summary: "Lista os destinos da internet", handler: n.handleHosts, action: cp.ManageNetwork, list: &networkHostList, out: network.Host{}},
		route{pattern: "POST /api/v1/network/hosts", summary: "Libera um destino", handler: n.handleAllow, action: cp.ManageNetwork, body: hostBody{}, needs: []string{"host"}, status: http.StatusCreated, out: network.Host{}},
		route{pattern: "DELETE /api/v1/network/hosts/{host}", summary: "Bloqueia um destino", handler: n.handleRemove, action: cp.ManageNetwork},
		route{pattern: "GET /api/v1/network/blocks", summary: "Lista as tentativas recusadas", handler: n.handleBlocks, action: cp.ManageNetwork, list: &networkBlockList, out: cp.NetworkBlock{}},
	)
	mux.HandleFunc("POST "+protocol.EgressPolicyPath, n.handleEgressSync)
}

func (n *NetworkRoutes) handleHosts(w http.ResponseWriter, r *http.Request) {
	hosts, err := n.Network.Hosts(r.Context())
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeList(w, r, networkHostList, hosts)
}

type hostBody struct {
	Host string `json:"host"`
}

func (n *NetworkRoutes) handleAllow(w http.ResponseWriter, r *http.Request) {
	var body hostBody
	if !DecodeJSON(w, r, &body) {
		return
	}
	host, err := n.Network.Allow(r.Context(), UserFrom(r), body.Host)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, host)
}

func (n *NetworkRoutes) handleRemove(w http.ResponseWriter, r *http.Request) {
	if err := n.Network.Remove(r.Context(), UserFrom(r), r.PathValue("host")); err != nil {
		writeDomainError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (n *NetworkRoutes) handleBlocks(w http.ResponseWriter, r *http.Request) {
	blocks, err := n.Network.Blocks(r.Context())
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeList(w, r, networkBlockList, blocks)
}

// handleEgressSync atende o proxy de saída. Só ele conhece o token; a rota fica
// fora de /api e a interface web não a publica.
func (n *NetworkRoutes) handleEgressSync(w http.ResponseWriter, r *http.Request) {
	token, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if n.Token == "" || subtle.ConstantTimeCompare([]byte(token), []byte(n.Token)) != 1 {
		writeError(w, http.StatusUnauthorized, "unauthorized", "não autorizado")
		return
	}
	var body protocol.EgressSync
	if !DecodeJSON(w, r, &body) {
		return
	}
	blocked := make([]cp.NetworkBlock, 0, len(body.Blocked))
	for _, b := range body.Blocked {
		blocked = append(blocked, cp.NetworkBlock{Host: b.Host, Count: b.Count, LastAt: b.LastAt})
	}
	allow, err := n.Network.Sync(r.Context(), body.Base, blocked)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, protocol.EgressPolicy{Allow: allow})
}
