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
		route{pattern: "GET /api/v1/network/blocks", summary: "Lista as tentativas recusadas", handler: n.handleBlocks, action: cp.ManageNetwork, list: &networkBlockList, out: network.BlockedHost{}},
		route{
			pattern: "GET /api/v1/blueprints/{id}/network", summary: "Mostra os destinos da internet de um blueprint", handler: n.handleBlueprintNetwork, scopes: []cp.Scope{cp.BlueprintsRead}, out: network.BlueprintNetwork{},
			note: "Sem `restricted`, o blueprint usa os destinos da organização. Com ele e `hosts` vazio, as sandboxes só falam com o agente. Um destino `outside` está na lista, mas a organização não o libera.",
		},
		route{pattern: "PUT /api/v1/blueprints/{id}/network", summary: "Restringe os destinos da internet de um blueprint", handler: n.handleSetBlueprintNetwork, body: network.ListRequest{}, needs: []string{"hosts"}, out: network.BlueprintNetwork{},
			note: "Vale para todas as sandboxes do blueprint, inclusive as abertas. `revision` é a da lista lida; 0, se não havia lista."},
		route{pattern: "DELETE /api/v1/blueprints/{id}/network", summary: "Volta um blueprint aos destinos da organização", handler: n.handleClearBlueprintNetwork, query: []param{{name: "revision", about: "a revisão da lista lida", required: true}}},
		route{pattern: "GET /api/v1/network/identity", summary: "Diz se o proxy reconhece de que sandbox é o tráfego", handler: n.handleIdentity, action: cp.ManageNetwork, out: identityBody{},
			note: "`unknown`: ainda não houve tráfego. `failing`: nenhum endereço era de uma sandbox, e as listas por blueprint ficam indisponíveis."},
		route{pattern: "GET /api/v1/sandboxes/{id}/network", summary: "Mostra ao dono os destinos recusados à sandbox", handler: n.handleSandboxNetwork, out: network.SandboxNetwork{},
			note: "Só os que continuam fora do alcance dela. `next` diz o que a pessoa pode fazer."},
		route{pattern: "GET /api/v1/network/requests", summary: "Lista os pedidos de destinos", handler: n.handleRequests, list: &networkRequestList, out: network.Request{},
			note: "Quem administra a rede vê todos; as outras pessoas, os que fizeram."},
		route{pattern: "POST /api/v1/network/requests", summary: "Pede um destino para um blueprint ou um time", handler: n.handleRequest, body: network.NewRequest{}, needs: []string{"host", "reason"}, status: http.StatusCreated, out: network.Request{},
			note: "Mande `blueprintId` ou `teamId`. Se o mesmo destino já foi pedido para ele, devolve o pedido que existe. Com `sandboxId`, a sandbox em que ele foi recusado, dá para pedir o nome completo de um destino que só um curinga libera."},
		route{pattern: "DELETE /api/v1/network/requests/{id}", summary: "Retira um pedido", handler: n.handleWithdraw},
		route{pattern: "POST /api/v1/network/requests/{id}/approve", summary: "Libera o destino para o blueprint ou o time do pedido", handler: n.handleApprove, action: cp.ManageNetwork, body: network.Approval{}, out: network.Request{},
			note: "`days` é 7, 30 ou 90; sem ele, 90. Para não ter prazo, mande `forever`."},
		route{pattern: "POST /api/v1/network/requests/{id}/reject", summary: "Recusa um pedido", handler: n.handleReject, action: cp.ManageNetwork, body: network.Rejection{}, out: network.Request{}},
		route{pattern: "GET /api/v1/network/grants", summary: "Lista os destinos liberados por blueprint e por time", handler: n.handleGrants, action: cp.ManageNetwork, list: &networkGrantList, out: network.Grant{}},
		route{pattern: "DELETE /api/v1/network/grants/{blueprint}/{host}", summary: "Encerra a liberação de um blueprint", handler: n.handleRevoke, action: cp.ManageNetwork},
		route{pattern: "GET /api/v1/teams/{id}/network", summary: "Mostra os destinos da internet de um time", handler: n.handleTeamNetwork, out: network.TeamNetwork{},
			note: "Só as sandboxes do time os alcançam, além dos da organização. Quem é do time vê; quem administra, também."},
		route{pattern: "DELETE /api/v1/teams/{id}/network/{host}", summary: "Encerra a liberação de um time", handler: n.handleRevokeTeam, action: cp.ManageNetwork},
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
