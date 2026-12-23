package api

import (
	"encoding/json"
	"net/http"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/variables"
	"remote-agents/internal/protocol"
)

// VariableRoutes expõe as variáveis de time e as da pessoa num repositório. São
// credenciais: nenhuma rota aceita token de API, e nenhuma devolve um valor.
type VariableRoutes struct{ Variables *variables.Service }

// Register adiciona as rotas.
func (v *VariableRoutes) Register(mux *http.ServeMux, s *Server) {
	const putNote = "Se já existe uma com o nome no mesmo repositório, troca o valor dela. `repo` é a URL ou `servidor/caminho` de um repositório; um grupo não vale."
	s.routes(mux,
		route{pattern: "GET /api/v1/variables", summary: "Lista as variáveis da pessoa que valem num repositório", handler: v.listOwn, note: "As que valem em todos os repositórios ficam em `/secrets`.", out: variables.List{}},
		route{pattern: "PUT /api/v1/variables", summary: "Guarda uma variável da pessoa num repositório", handler: v.putOwn, note: putNote, body: variables.Request{}, needs: []string{"name", "value", "repo"}, out: variables.Item{}},
		route{pattern: "DELETE /api/v1/variables/{id}", summary: "Apaga uma variável da pessoa num repositório", handler: v.deleteVariable},
		route{
			pattern: "GET /api/v1/teams/{id}/variables", summary: "Lista os nomes das variáveis do time", handler: v.listTeam,
			note: "`enabled` diz se as sandboxes do time as recebem, e quem decidiu. Só quem cuida delas recebe `savedBy`.", out: variables.TeamList{},
		},
		route{
			pattern: "PUT /api/v1/teams/{id}/variables", summary: "Guarda uma variável do time", handler: v.putTeam,
			note: putNote + " Sem `repo`, vale em todos.", body: variables.Request{}, needs: []string{"name", "value"}, out: variables.Item{},
		},
		route{pattern: "DELETE /api/v1/teams/{id}/variables/{variableId}", summary: "Apaga uma variável do time", handler: v.deleteTeamVariable},
		route{
			pattern: "GET /api/v1/sandboxes/{id}/variables", summary: "Mostra de onde vem cada variável da sandbox", handler: s.sandboxVariables,
			note: "Só a dona da sandbox vê, e nunca os valores. `over` são as de mesmo nome que cederam.", out: cp.SandboxVariables{},
		},
		route{
			pattern: "PUT /api/v1/sandboxes/{id}/variables/{name}", summary: "Libera ao agente de uma tarefa uma variável do dono", handler: s.freeVariable(true),
			note: "Só na sandbox que um gatilho ou agendamento abriu, e só para as sessões novas dela.",
		},
		route{pattern: "DELETE /api/v1/sandboxes/{id}/variables/{name}", summary: "Desfaz a liberação", handler: s.freeVariable(false)},
	)
}

func (v *VariableRoutes) listOwn(w http.ResponseWriter, r *http.Request) {
	respond(w, http.StatusOK)(v.Variables.Own(r.Context(), UserFrom(r)))
}

func (v *VariableRoutes) putOwn(w http.ResponseWriter, r *http.Request) {
	var req variables.Request
	if DecodeJSON(w, r, &req) {
		respond(w, http.StatusOK)(v.Variables.PutOwn(r.Context(), UserFrom(r), req))
	}
}

func (v *VariableRoutes) deleteVariable(w http.ResponseWriter, r *http.Request) {
	respondEmpty(w, v.Variables.Delete(r.Context(), UserFrom(r), "", r.PathValue("id")))
}

func (v *VariableRoutes) listTeam(w http.ResponseWriter, r *http.Request) {
	respond(w, http.StatusOK)(v.Variables.Team(r.Context(), UserFrom(r), r.PathValue("id")))
}

func (v *VariableRoutes) putTeam(w http.ResponseWriter, r *http.Request) {
	var req variables.Request
	if DecodeJSON(w, r, &req) {
		respond(w, http.StatusOK)(v.Variables.PutTeam(r.Context(), UserFrom(r), r.PathValue("id"), req))
	}
}

func (v *VariableRoutes) deleteTeamVariable(w http.ResponseWriter, r *http.Request) {
	respondEmpty(w, v.Variables.Delete(r.Context(), UserFrom(r), r.PathValue("id"), r.PathValue("variableId")))
}

func (s *Server) sandboxVariables(w http.ResponseWriter, r *http.Request) {
	respond(w, http.StatusOK)(s.svc.SandboxVariables(r.Context(), UserFrom(r), r.PathValue("id")))
}

func (s *Server) freeVariable(on bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		respondEmpty(w, s.svc.FreeVariable(r.Context(), UserFrom(r), r.PathValue("id"), r.PathValue("name"), on))
	}
}

// handleAgentVariables entrega à sandbox que o Relay autenticou as variáveis dela, com os
// valores. É a única resposta que os traz.
func (s *Server) handleAgentVariables(w http.ResponseWriter, r *http.Request) {
	vars, err := s.svc.StartingVariables(r.Context(), r.Header.Get(protocol.SandboxHeader))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(vars)
}
