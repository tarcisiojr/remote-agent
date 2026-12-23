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
		route{
			pattern: "GET /api/v1/blueprints/{id}/network", summary: "Mostra os destinos da internet de um blueprint", handler: n.handleBlueprintNetwork, scopes: []cp.Scope{cp.BlueprintsRead}, out: network.BlueprintNetwork{},
			note: "Sem `restricted`, o blueprint usa os destinos da organização. Com ele e `hosts` vazio, as sandboxes só falam com o agente. Um destino `outside` está na lista, mas a organização não o libera.",
		},
		route{pattern: "PUT /api/v1/blueprints/{id}/network", summary: "Restringe os destinos da internet de um blueprint", handler: n.handleSetBlueprintNetwork, body: network.ListRequest{}, needs: []string{"hosts"}, out: network.BlueprintNetwork{},
			note: "Vale para todas as sandboxes do blueprint, inclusive as abertas. `revision` é a da lista lida; 0, se não havia lista."},
		route{pattern: "DELETE /api/v1/blueprints/{id}/network", summary: "Volta um blueprint aos destinos da organização", handler: n.handleClearBlueprintNetwork, query: []param{{name: "revision", about: "a revisão da lista lida", required: true}}},
	)
	mux.HandleFunc("POST "+protocol.EgressPolicyPath, n.internal(n.handleEgressSync))
	mux.HandleFunc("POST "+protocol.EgressCallerPath, n.internal(n.handleEgressCaller))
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

// maxSyncBody é o corpo de uma sincronia do proxy, com os bloqueios de cada sandbox.
const maxSyncBody = 512 << 10

// internal atende só o proxy de saída. Só ele conhece o token; as rotas ficam fora de /api
// e a interface web não as publica.
func (n *NetworkRoutes) internal(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if n.Token == "" || subtle.ConstantTimeCompare([]byte(token), []byte(n.Token)) != 1 {
			writeError(w, http.StatusUnauthorized, "unauthorized", "não autorizado")
			return
		}
		next(w, r)
	}
}

func (n *NetworkRoutes) handleEgressSync(w http.ResponseWriter, r *http.Request) {
	var body protocol.EgressSync
	if !decodeLimited(w, r, &body, maxSyncBody) {
		return
	}
	policy, err := n.Network.Sync(r.Context(), body)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, policy)
}

func (n *NetworkRoutes) handleEgressCaller(w http.ResponseWriter, r *http.Request) {
	var body protocol.EgressCallerQuery
	if !DecodeJSON(w, r, &body) {
		return
	}
	caller, err := n.Network.Caller(r.Context(), body.IP)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, caller)
}
