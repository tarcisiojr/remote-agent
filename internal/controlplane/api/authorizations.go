package api

import (
	"errors"
	"net/http"
	"net/url"
	"strings"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/connections"
)

// ConnectionReturnPath é o endereço fixo para onde os servidores de código
// devolvem a pessoa. A URL traz o código da autorização: a entrada da interface
// não a registra (deploy/images/web.nginx.conf).
const ConnectionReturnPath = "/api/auth/connection"

type codeAppsView struct {
	Items []connections.App `json:"items"`
	// CallbackURL é o endereço de retorno a cadastrar na aplicação.
	CallbackURL string `json:"callbackUrl"`
}

// authorizationRoutes conectam contas pelas aplicações dos servidores de código. A
// autorização só termina no login que a começou, também se ele for renovado no meio.
// Como as das contas, nenhuma aceita token de API.
func (in *Integrations) authorizationRoutes(s *Server, mux *http.ServeMux) {
	mux.HandleFunc("GET "+ConnectionReturnPath, in.returnFromServer(s))
	s.routes(mux,
		route{
			pattern: "POST /api/v1/connection-authorizations", summary: "Começa a conectar uma conta pela aplicação do servidor", handler: in.startAuthorization,
			note: "Mande `appId` e `repositories` para uma conta nova, ou `connectionId` para dar outra autorização a uma que existe. A resposta traz a página do servidor de código a abrir.",
			body: connections.AuthorizeRequest{}, status: http.StatusCreated, out: connections.Started{},
		},
		route{pattern: "GET /api/v1/connection-authorizations/{id}", summary: "Diz como uma autorização terminou", handler: in.showAuthorization, out: connections.Authorization{}},
		route{
			pattern: "POST /api/v1/connection-authorizations/{id}/confirm", summary: "Aceita que a conta passe a ser de outro usuário", handler: in.confirmAuthorization,
			out: connections.Authorization{},
		},
		route{pattern: "DELETE /api/v1/connection-authorizations/{id}", summary: "Desiste de uma autorização e a revoga", handler: in.cancelAuthorization},

		route{pattern: "GET /api/v1/code-apps", summary: "Lista as aplicações dos servidores de código", handler: in.listCodeApps, action: cp.ManageAccess, out: codeAppsView{}},
		route{
			pattern: "POST /api/v1/code-apps", summary: "Cadastra a aplicação de um servidor de código", handler: in.createCodeApp, action: cp.ManageAccess,
			note: "O segredo e a chave privada (`privateKey`, só no GitHub App) vão para o cofre e não voltam. A chave é conferida com o servidor.",
			body: connections.AppRequest{}, needs: []string{"provider", "clientId", "clientSecret"}, status: http.StatusCreated, out: connections.App{},
		},
		route{
			pattern: "PATCH /api/v1/code-apps/{id}", summary: "Troca o segredo, a chave privada ou o nome da aplicação", handler: in.patchCodeApp, action: cp.ManageAccess,
			body: connections.AppPatch{}, out: connections.App{},
		},
		route{
			pattern: "DELETE /api/v1/code-apps/{id}", summary: "Apaga a aplicação de um servidor de código", handler: in.deleteCodeApp, action: cp.ManageAccess,
			note: "As contas que ela autorizou continuam, e precisam ser conectadas de novo.",
		},
	)
}

func (in *Integrations) startAuthorization(w http.ResponseWriter, r *http.Request) {
	var req connections.AuthorizeRequest
	if DecodeJSON(w, r, &req) {
		respond(w, http.StatusCreated)(in.Connections.Authorize(r.Context(), UserFrom(r), loginFrom(r).ID, req))
	}
}

// returnFromServer recebe a pessoa de volta do servidor de código. É uma
// navegação, e não uma chamada da interface: responde sempre com um
// redirecionamento à própria plataforma, sem nada do que veio na URL.
func (in *Integrations) returnFromServer(s *Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		back := func(name, value string) {
			http.Redirect(w, r, strings.TrimRight(s.cfg.PublicURL, "/")+"/?"+url.Values{name: {value}}.Encode(), http.StatusFound)
		}
		user, login, err := s.sessionLogin(r)
		if err != nil {
			back("connection_error", "session")
			return
		}
		query := r.URL.Query()
		id, err := in.Connections.Return(r.Context(), user, login.ID, connections.Answer{State: query.Get("state"), Code: query.Get("code"), Error: query.Get("error")})
		switch {
		case errors.Is(err, connections.ErrAuthorizationOther):
			s.log.WarnContext(r.Context(), "autorização de conta de código recusada: começou em outra sessão", "usuario", user.ID)
			back("connection_error", "other")
		case err != nil:
			back("connection_error", "expired")
		default:
			back("connection", id)
		}
	}
}

func (in *Integrations) showAuthorization(w http.ResponseWriter, r *http.Request) {
	respond(w, http.StatusOK)(in.Connections.Authorization(UserFrom(r), loginFrom(r).ID, r.PathValue("id")))
}

func (in *Integrations) confirmAuthorization(w http.ResponseWriter, r *http.Request) {
	respond(w, http.StatusOK)(in.Connections.ConfirmAuthorization(r.Context(), UserFrom(r), loginFrom(r).ID, r.PathValue("id")))
}

func (in *Integrations) cancelAuthorization(w http.ResponseWriter, r *http.Request) {
	if err := in.Connections.CancelAuthorization(UserFrom(r), loginFrom(r).ID, r.PathValue("id")); err != nil {
		writeDomainError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (in *Integrations) listCodeApps(w http.ResponseWriter, r *http.Request) {
	list, err := in.Connections.Apps(r.Context(), UserFrom(r))
	respond(w, http.StatusOK)(codeAppsView{list, in.Connections.CallbackURL()}, err)
}

func (in *Integrations) createCodeApp(w http.ResponseWriter, r *http.Request) {
	var req connections.AppRequest
	if DecodeJSON(w, r, &req) {
		respond(w, http.StatusCreated)(in.Connections.CreateApp(r.Context(), UserFrom(r), req))
	}
}

func (in *Integrations) patchCodeApp(w http.ResponseWriter, r *http.Request) {
	var req connections.AppPatch
	if DecodeJSON(w, r, &req) {
		respond(w, http.StatusOK)(in.Connections.UpdateApp(r.Context(), UserFrom(r), r.PathValue("id"), req))
	}
}

func (in *Integrations) deleteCodeApp(w http.ResponseWriter, r *http.Request) {
	if err := in.Connections.DeleteApp(r.Context(), UserFrom(r), r.PathValue("id")); err != nil {
		writeDomainError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
