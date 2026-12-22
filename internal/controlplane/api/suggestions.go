package api

import (
	"net/http"

	"remote-agents/internal/controlplane/sharing"
)

// suggestionRoutes expõe as sugestões numa sessão compartilhada. Nenhuma aceita token
// de API: quem sugere e quem aceita é uma pessoa no navegador.
func (s *Server) suggestionRoutes(mux *http.ServeMux) {
	s.routes(mux,
		route{
			pattern: "POST /api/v1/shared-sessions/{id}/suggestions", summary: "Sugere um texto ao dono da sessão", handler: s.handleSuggest,
			note: "Precisa de um convite com `suggest`. O texto vira uma linha só, com o nome de quem sugere na frente, e nada chega ao agente sem o dono aceitar. Vence em 30 minutos. Recusa com 422 o que não aparece para quem lê.",
			body: suggestBody{}, needs: []string{"text"}, status: http.StatusCreated, out: sharing.Suggestion{},
		},
		route{
			pattern: "GET /api/v1/shared-sessions/{id}/suggestions", summary: "Mostra as suas sugestões na sessão e as respostas", handler: s.handleSuggested,
			note: "As respondidas ficam por 24 horas. As de outras pessoas não aparecem.", out: suggestionsBody{},
		},
		route{pattern: "DELETE /api/v1/shared-sessions/{id}/suggestions/{suggestionId}", summary: "Retira uma sugestão que ainda espera", handler: s.handleWithdraw},
		route{
			pattern: "POST /api/v1/sandboxes/{id}/suggestions/{suggestionId}/accept", summary: "Aceita uma sugestão e a envia ao agente", handler: s.handleAccept,
			note: "Só para quem é dono da sandbox. `digest` é o do texto que a pessoa leu. O texto só é digitado com o agente parado, à espera de uma instrução; senão, 409 com `agent_busy`, `agent_waiting`, `agent_unknown` ou `draft`, e a sugestão continua esperando. Com `copied`, só registra que a pessoa levou o texto. `delivery` diz o que houve: `sent`, `unsent` (na linha, sem o Enter), `unknown` ou `copied`.",
			body: sharing.Acceptance{}, needs: []string{"digest"}, out: sharing.Suggestion{},
		},
		route{pattern: "POST /api/v1/sandboxes/{id}/suggestions/{suggestionId}/refuse", summary: "Recusa uma sugestão", handler: s.handleRefuse},
	)
}

type suggestBody struct {
	Text string `json:"text"`
}

type suggestionsBody struct {
	Suggestions []sharing.Suggestion `json:"suggestions"`
}

func (s *Server) handleSuggest(w http.ResponseWriter, r *http.Request) {
	var req suggestBody
	if !DecodeJSON(w, r, &req) {
		return
	}
	respond(w, http.StatusCreated)(s.sharing.Suggest(r.Context(), UserFrom(r), r.PathValue("id"), req.Text))
}

func (s *Server) handleSuggested(w http.ResponseWriter, r *http.Request) {
	list, err := s.sharing.Suggested(r.Context(), UserFrom(r), r.PathValue("id"))
	respond(w, http.StatusOK)(suggestionsBody{list}, err)
}

func (s *Server) handleWithdraw(w http.ResponseWriter, r *http.Request) {
	respondEmpty(w, s.sharing.Withdraw(r.Context(), UserFrom(r), r.PathValue("id"), r.PathValue("suggestionId")))
}

func (s *Server) handleAccept(w http.ResponseWriter, r *http.Request) {
	var req sharing.Acceptance
	if !DecodeJSON(w, r, &req) {
		return
	}
	respond(w, http.StatusOK)(s.sharing.Accept(r.Context(), UserFrom(r), r.PathValue("id"), r.PathValue("suggestionId"), req))
}

func (s *Server) handleRefuse(w http.ResponseWriter, r *http.Request) {
	respondEmpty(w, s.sharing.Refuse(r.Context(), UserFrom(r), r.PathValue("id"), r.PathValue("suggestionId")))
}
