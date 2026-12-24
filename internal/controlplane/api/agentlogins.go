package api

import (
	"context"
	"fmt"
	"net/http"

	cp "remote-agents/internal/controlplane"
)

// agentLoginAnswer é a conta sobre a qual a pessoa decidiu, como a tela a mostrou.
type agentLoginAnswer struct {
	// Account vazia é o login que não diz de que conta é.
	Account *string `json:"account"`
}

// agentLoginRoutes só atendem o navegador: a resposta é da pessoa, e nunca de quem tem um token
// de API, que pode ser um agente.
func (s *Server) agentLoginRoutes(mux *http.ServeMux) {
	s.routes(mux,
		route{
			pattern: "GET /api/v1/agent-logins", summary: "Diz de que conta é o login de cada agente da pessoa", handler: s.handleAgentLogins,
			note: "Com `state` igual a `asked`, o login mudou de conta, e nenhuma sandbox da pessoa liga até ela responder. `confirm` diz se a regra vale em alguma sandbox da pessoa, pessoal ou de um time dela.", out: cp.AgentLoginList{},
		},
		route{
			pattern: "POST /api/v1/agent-logins/{agent}/confirm", summary: "Confirma que foi a própria pessoa que trocou de conta", handler: s.answerAgentLogin(s.svc.ConfirmAgentLogin),
			note: "`account` é a conta que a tela mostrou, e pode ser vazia. Se o login mudou de novo, ou com `odd` na lista, a resposta é 409.", body: agentLoginAnswer{}, needs: []string{"account"},
		},
		route{
			pattern: "POST /api/v1/agent-logins/{agent}/erase", summary: "Apaga o login guardado de um agente", handler: s.answerAgentLogin(s.svc.EraseAgentLogin),
			note: "A conta dele deixa de ser aceita sem perguntar, mesmo que fosse a única. A pessoa entra de novo na próxima sandbox. Se o login guardado já é de outra conta, nada é apagado, e a resposta é 409.", body: agentLoginAnswer{}, needs: []string{"account"},
		},
	)
}

func (s *Server) handleAgentLogins(w http.ResponseWriter, r *http.Request) {
	respond(w, http.StatusOK)(s.svc.AgentLogins(r.Context(), UserFrom(r)))
}

// answerAgentLogin leva a resposta da pessoa sobre a conta que ela viu.
func (s *Server) answerAgentLogin(answer func(ctx context.Context, user cp.User, agent, account string) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var body agentLoginAnswer
		if !DecodeJSON(w, r, &body) {
			return
		}
		if body.Account == nil {
			writeDomainError(w, fmt.Errorf("%w: diga sobre qual conta é a resposta, em account", cp.ErrInvalidInput))
			return
		}
		respondEmpty(w, answer(r.Context(), UserFrom(r), r.PathValue("agent"), *body.Account))
	}
}
