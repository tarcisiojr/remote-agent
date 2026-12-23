package api

import (
	"errors"
	"net/http"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/connections"
	"remote-agents/internal/controlplane/scm"
	"remote-agents/internal/controlplane/secrets"
)

// Integrations expõe os segredos da pessoa e as contas dela nos servidores de
// código.
type Integrations struct {
	Secrets     *secrets.Store
	Connections *connections.Service
}

// Register adiciona as rotas.
func (in *Integrations) Register(mux *http.ServeMux, s *Server) {
	s.routes(mux,
		route{pattern: "GET /api/v1/secrets", summary: "Lista os nomes das variáveis da pessoa", handler: in.listSecrets, list: &secretList, out: secretName{}},
		route{pattern: "PUT /api/v1/secrets/{name}", summary: "Guarda uma variável", handler: in.putSecret(s), body: secretValue{}, needs: []string{"value"}},
		route{pattern: "DELETE /api/v1/secrets/{name}", summary: "Apaga uma variável", handler: in.deleteSecret(s)},

		// As contas de código são credenciais: nenhuma rota delas aceita token.
		route{pattern: "GET /api/v1/connections", summary: "Lista as contas de código da pessoa", handler: in.listConnections, list: &connectionList, out: cp.Connection{}},
		route{
			pattern: "POST /api/v1/connections", summary: "Conecta uma conta de código", handler: in.createConnection,
			body: connections.Request{}, needs: []string{"provider", "token", "repositories"}, status: http.StatusCreated, out: cp.Connection{},
		},
		route{
			pattern: "GET /api/v1/connections/match", summary: "Diz qual conta um repositório usaria", handler: in.matchConnection,
			query: []param{
				{name: "repoUrl", about: "Endereço do repositório", required: true}, {name: "teamId", about: "Time do recurso"},
				{name: "connectionId", about: "Conta já escolhida, para conferir a lista dela"},
				{name: "unattended", about: "`true` para um gatilho ou agendamento: num novo, a conta do time vem antes da pessoal"},
				{name: "existing", about: "`true` para um recurso que já existe: a conta do time não entra sozinha nele"},
			}, out: connections.Match{},
		},
		route{pattern: "GET /api/v1/connections/servers", summary: "Lista os servidores de código da instalação", handler: in.connectionServers, out: connections.Options{}},
		route{pattern: "PATCH /api/v1/connections/{id}", summary: "Muda uma conta de código", handler: in.patchConnection, body: connections.Patch{}, out: cp.Connection{}},
		route{pattern: "DELETE /api/v1/connections/{id}", summary: "Desconecta uma conta de código", handler: in.deleteConnection, out: connections.Disconnected{},
			note: "`revocation` diz se o acesso acabou no servidor de código: `revoked`, `failed` ou, no token pessoal, `manual`."},
		route{pattern: "GET /api/v1/connections/{id}/permissions", summary: "Confere o que o token da conta permite", handler: in.connectionPermissions, out: scm.TokenReport{}},
		route{pattern: "GET /api/v1/connections/{id}/usage", summary: "Mostra o que usa a conta", handler: in.connectionUsage, out: connections.Usage{}},
		route{
			pattern: "GET /api/v1/connections/{id}/repositories", summary: "Procura repositórios que a conta alcança", handler: in.connectionRepositories,
			note:  "Pergunta ao servidor de código com o token da conta. `allowed` diz se as listas da organização, do time e da conta liberam o repositório.",
			query: []param{{name: "search", about: "Parte do caminho"}, {name: "page", about: "Página, a partir de 1"}, {name: "teamId", about: "Time do recurso"}}, out: connections.RepoResults{},
		},
		route{
			pattern: "POST /api/v1/connections/{id}/repositories/impact", summary: "Mostra o que uma lista nova da conta pararia", handler: in.connectionImpact,
			body: cp.RepoRule{}, needs: []string{"all", "only"}, out: connections.Usage{},
		},
	)
	in.teamAccountRoutes(s, mux)
	in.authorizationRoutes(s, mux)
}

type (
	secretName struct {
		Name string `json:"name"`
	}
	secretValue struct {
		Value string `json:"value"`
	}
)

func (in *Integrations) listSecrets(w http.ResponseWriter, r *http.Request) {
	names, err := in.Secrets.EnvNames(r.Context(), UserFrom(r).ID)
	if err != nil {
		writeError(w, http.StatusBadGateway, "secrets_unavailable", err.Error())
		return
	}
	items := make([]secretName, 0, len(names))
	for _, n := range names {
		items = append(items, secretName{n})
	}
	writeList(w, r, secretList, items)
}

func (in *Integrations) putSecret(s *Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var body secretValue
		if !DecodeJSON(w, r, &body) {
			return
		}
		user, name := UserFrom(r), r.PathValue("name")
		if err := in.Secrets.SetEnv(r.Context(), user.ID, name, body.Value); err != nil {
			if errors.Is(err, secrets.ErrInvalid) {
				writeError(w, http.StatusUnprocessableEntity, "validation_failed", err.Error())
				return
			}
			writeError(w, http.StatusBadGateway, "secrets_unavailable", err.Error())
			return
		}
		s.svc.Audit(r.Context(), user, "secret.put", name, "")
		s.svc.PushEnvLater(user, name, &body.Value)
		w.WriteHeader(http.StatusNoContent)
	}
}

func (in *Integrations) deleteSecret(s *Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user, name := UserFrom(r), r.PathValue("name")
		if err := in.Secrets.DeleteEnv(r.Context(), user.ID, name); err != nil {
			writeDomainError(w, err)
			return
		}
		s.svc.Audit(r.Context(), user, "secret.delete", name, "")
		s.svc.PushEnvLater(user, name, nil)
		w.WriteHeader(http.StatusNoContent)
	}
}
