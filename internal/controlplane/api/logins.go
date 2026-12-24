package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/access"
	"remote-agents/internal/controlplane/auth"
)

// LoginRoutes são as formas de entrar configuradas pelo administrador: contas
// próprias, Google e outros provedores OpenID Connect.
type LoginRoutes struct {
	Logins *access.Service
	// Secret lê do cofre o segredo do client de um provedor.
	Secret func(ctx context.Context, providerID string) (string, error)
	// Discovery troca o endereço de descoberta do provedor nos testes.
	Discovery string

	server *Server
}

// Register adiciona as rotas e passa a atender os provedores no login.
func (l *LoginRoutes) Register(mux *http.ServeMux, s *Server) {
	l.server, s.logins = s, l
	mux.HandleFunc("GET /api/auth/options", l.handleOptions)
	mux.HandleFunc("POST /api/auth/password", l.handlePassword)
	l.registerSecondFactor(mux, s)
	s.routes(mux,
		route{pattern: "PUT /api/v1/me/password", summary: "Troca a própria senha", handler: l.handleChangePassword, note: "Encerra os seus outros logins. Com `revokeTokens`, apaga também os tokens de API e desfaz as contas de chat ligadas.", body: passwordChange{}, needs: []string{"current", "new"}},
		route{pattern: "GET /api/v1/access", summary: "Mostra como se entra na plataforma", handler: l.handleAccess, action: cp.ManageAccess, out: accessView{}},
		route{pattern: "PATCH /api/v1/access", summary: "Liga ou desliga o login com senha", handler: l.handleLocal, action: cp.ManageAccess, body: localLogin{}, needs: []string{"local"}},
		route{pattern: "GET /api/v1/access/providers", summary: "Lista os provedores de login", handler: l.handleProviders, action: cp.ManageAccess, list: &providerList, out: cp.LoginProvider{}},
		route{pattern: "GET /api/v1/access/people", summary: "Lista as pessoas", handler: l.handlePeople, action: cp.ManageAccess, list: &personList, out: personView{}},
		route{
			pattern: "POST /api/v1/access/providers", summary: "Cadastra um provedor de login", handler: l.handleSaveProvider(http.StatusCreated), action: cp.ManageAccess,
			body: providerBody{}, needs: []string{"name", "kind", "clientId"}, status: http.StatusCreated, out: cp.LoginProvider{},
		},
		route{
			pattern: "PUT /api/v1/access/providers/{id}", summary: "Altera um provedor de login", handler: l.handleSaveProvider(http.StatusOK), action: cp.ManageAccess,
			body: providerBody{}, needs: []string{"name", "kind", "clientId"}, out: cp.LoginProvider{},
		},
		route{
			pattern: "GET /api/v1/access/groups/{provider}", summary: "Mostra que grupos de um provedor de login dão que times", handler: s.handleLoginGroups, action: cp.ManageAccess, out: cp.LoginGroups{},
			note: "`provider` é o ID do provedor, ou `sso` para o da instalação.",
		},
		route{
			pattern: "PUT /api/v1/access/groups/{provider}", summary: "Liga os grupos de um provedor de login a times", handler: s.handleSetLoginGroups, action: cp.ManageAccess,
			note: "Com `source` `login`, vale a partir do próximo login de cada pessoa; com `claim` vazio, os grupos deixam de valer e as ligações ficam guardadas. Com `scim`, vale na hora para quem está em cada grupo de `received` escolhido por `groupId`; quem fica sem ligação sai no próximo login.",
			body: loginGroupsBody{}, needs: []string{"claim", "links"}, out: cp.LoginGroups{},
		},
		route{pattern: "DELETE /api/v1/access/providers/{id}", summary: "Apaga um provedor de login", handler: l.handleDeleteProvider, action: cp.ManageAccess},
		route{
			pattern: "POST /api/v1/access/people", summary: "Cria uma conta com senha provisória", handler: l.handleCreatePerson, action: cp.ManageAccess,
			body: newPerson{}, needs: []string{"email", "name", "role"}, status: http.StatusCreated, out: personCreated{},
		},
		route{pattern: "PUT /api/v1/access/people/{id}", summary: "Muda o papel e o bloqueio", handler: l.handleSetAccess, action: cp.ManageAccess, body: personAccess{}, needs: []string{"role"}},
		route{pattern: "POST /api/v1/access/people/{id}/password", summary: "Gera outra senha provisória", note: "Encerra os logins, apaga os tokens de API e desfaz as contas de chat da pessoa.", handler: l.handleResetPassword, action: cp.ManageAccess, out: newPassword{}},
		route{
			pattern: "DELETE /api/v1/access/people/{id}/logins", summary: "Encerra os logins de uma pessoa no navegador", handler: s.handleEndPerson, action: cp.ManageAccess,
			note: "O terminal e os previews abertos dela caem na hora. Ela pode entrar de novo; para impedir, bloqueie o acesso. Os tokens de API continuam.", status: http.StatusOK, out: endedLogins{},
		},
		route{pattern: "GET /api/v1/me/logins", summary: "Lista onde você está conectado", handler: s.handlePlaces, list: &placeList, out: access.Place{}},
		route{
			pattern: "DELETE /api/v1/me/logins", summary: "Sai de todos os lugares", handler: s.handleEndPlaces,
			note:  "Quando este também acaba, `logoutUrl` é onde sair do provedor de login; vazio, não há sessão a encerrar nele. A sessão do provedor nos outros navegadores continua.",
			query: []param{{name: "others", about: "Com true, este login continua."}}, status: http.StatusOK, out: loggedOut{},
		},
		route{pattern: "DELETE /api/v1/me/logins/{id}", summary: "Sai de um lugar", handler: s.handleEndPlace},
		route{pattern: "GET /api/v1/me/login", summary: "Diz quanto falta para o seu login vencer", note: "Consultar não conta como uso.", handler: s.handleLoginTime, out: access.LoginTime{}},
		route{pattern: "POST /api/v1/me/login/activity", summary: "Avisa que você está usando a plataforma", note: "É só isto que conta como uso.", handler: s.handleLoginUsed, status: http.StatusOK, out: access.LoginTime{}},
	)
}

// Corpos e respostas das rotas de acesso.
type (
	passwordChange struct {
		Current string `json:"current"`
		New     string `json:"new"`
		// RevokeTokens apaga também os tokens de API e desfaz as contas de chat da pessoa.
		RevokeTokens bool `json:"revokeTokens"`
	}
	accessView struct {
		Local         bool   `json:"local"`
		LocalRequired bool   `json:"localRequired"`
		SSO           bool   `json:"sso"`
		CallbackURL   string `json:"callbackUrl"`
	}
	localLogin struct {
		Local *bool `json:"local"`
	}
	providerBody struct {
		cp.LoginProvider
		ClientSecret string `json:"clientSecret"`
	}
	newPerson struct {
		Email string  `json:"email"`
		Name  string  `json:"name"`
		Role  cp.Role `json:"role"`
	}
	personCreated struct {
		Person   personView `json:"person"`
		Password string     `json:"password"`
	}
	personAccess struct {
		Role     cp.Role `json:"role"`
		Disabled bool    `json:"disabled"`
	}
	newPassword struct {
		Password string `json:"password"`
	}
	loginGroupsBody struct {
		// Source é "login" ou "scim"; ausente, fica a que está.
		Source       cp.GroupSource `json:"source"`
		AdminGroupID string         `json:"adminGroupId"`
		// Claim é o campo do id_token que traz os grupos.
		Claim string `json:"claim"`
		// AdminGroup é o grupo que dá o papel de administrador; ausente ou vazio, nenhum dá.
		AdminGroup string         `json:"adminGroup"`
		Links      []cp.GroupLink `json:"links"`
		// Revision é a que a pessoa viu: se as regras ou o endereço do provedor mudaram desde
		// então, 409.
		Revision string `json:"revision,omitempty"`
	}
)

func (l *LoginRoutes) callbackURL() string {
	return strings.TrimRight(l.server.cfg.PublicURL, "/") + "/api/auth/callback"
}

// authenticator prepara o login por um provedor cadastrado e ligado.
func (l *LoginRoutes) authenticator(ctx context.Context, id string) (auth.Authenticator, error) {
	p, err := l.Logins.Provider(ctx, id)
	if err != nil {
		return nil, err
	}
	if !p.Enabled {
		return nil, cp.ErrNotFound
	}
	secret, err := l.Secret(ctx, id)
	if err != nil {
		return nil, err
	}
	return l.connect(ctx, p, secret)
}

func (l *LoginRoutes) connect(ctx context.Context, p cp.LoginProvider, secret string) (*auth.Registered, error) {
	// A conexão com o provedor usa ctx: o limite vale só para a descoberta.
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return auth.NewRegistered(ctx, p, secret, l.callbackURL(), l.Discovery)
}

type loginOption struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Kind string `json:"kind"`
}

// handleOptions diz à tela de login o que oferecer.
func (l *LoginRoutes) handleOptions(w http.ResponseWriter, r *http.Request) {
	local, err := l.Logins.LocalEnabled(r.Context())
	if err != nil {
		writeDomainError(w, err)
		return
	}
	list, err := l.Logins.Providers(r.Context())
	if err != nil {
		writeDomainError(w, err)
		return
	}
	options := []loginOption{}
	for _, p := range list {
		if p.Enabled {
			options = append(options, loginOption{ID: p.ID, Name: p.Name, Kind: p.Kind})
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"local": local, "sso": l.server.auth != nil, "providers": options})
}

func writeLoginError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, access.ErrWrongPassword):
		writeError(w, http.StatusUnauthorized, "wrong_password", err.Error())
	case errors.Is(err, access.ErrTooManyAttempts):
		writeError(w, http.StatusTooManyRequests, "too_many_attempts", err.Error())
	case errors.Is(err, access.ErrMustChangePassword):
		writeError(w, http.StatusForbidden, "password_change_required", err.Error())
	case errors.Is(err, access.ErrWrongCode):
		writeError(w, http.StatusUnauthorized, "wrong_code", err.Error())
	case errors.Is(err, access.ErrLoginStep):
		writeError(w, http.StatusUnauthorized, "login_step_ended", err.Error())
	default:
		writeDomainError(w, err)
	}
}

func (l *LoginRoutes) handlePassword(w http.ResponseWriter, r *http.Request) {
	// Sem o cabeçalho, outro site poderia entrar com a conta dele neste navegador.
	if r.Header.Get(csrfHeader) == "" {
		writeError(w, http.StatusForbidden, "csrf", "requisição sem o cabeçalho "+csrfHeader)
		return
	}
	var req struct {
		Email       string `json:"email"`
		Password    string `json:"password"`
		NewPassword string `json:"newPassword"`
	}
	if !DecodeJSON(w, r, &req) {
		return
	}
	in, err := l.Logins.CheckPassword(r.Context(), req.Email, req.Password, req.NewPassword)
	if err == nil && in.Step != "" {
		l.waitForFactor(w, in)
		return
	}
	if err == nil {
		err = l.server.startSession(w, r, in.User, false)
	}
	if err != nil {
		writeLoginError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (l *LoginRoutes) handleChangePassword(w http.ResponseWriter, r *http.Request) {
	var req passwordChange
	if !DecodeJSON(w, r, &req) {
		return
	}
	user := UserFrom(r)
	err := l.Logins.ChangePassword(r.Context(), user, req.Current, req.New, req.RevokeTokens)
	if err == nil {
		// A troca encerra as sessões; esta, de quem trocou, continua.
		err = l.server.startSession(w, r, user, loginFrom(r).SecondFactor)
	}
	if err != nil {
		writeLoginError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type personView struct {
	ID        string  `json:"id"`
	Name      string  `json:"name"`
	Email     string  `json:"email"`
	Role      cp.Role `json:"role"`
	Origin    string  `json:"origin"` // "local", "sso" ou o ID do provedor
	RoleFixed bool    `json:"roleFixed"`
	Disabled  bool    `json:"disabled"`
	// ByProvider diz que quem bloqueou foi o provedor de login, por SCIM: só ele libera.
	ByProvider bool `json:"blockedByProvider,omitempty"`
	// Managed diz que o provedor de login a mandou por SCIM, e é ele que a bloqueia e libera.
	Managed   bool      `json:"managed,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
	// SecondFactor diz se a conta com senha tem segundo fator; o das outras é do provedor.
	SecondFactor bool `json:"secondFactor"`
}

func toPersonView(u cp.User) personView {
	return personView{ID: u.ID, Name: u.Name, Email: u.Email, Role: u.Role, Origin: u.Origin(), RoleFixed: u.ExternalRole, Disabled: u.Disabled, ByProvider: u.BlockedByProvider, CreatedAt: u.CreatedAt, SecondFactor: u.SecondFactor}
}

func (l *LoginRoutes) handleAccess(w http.ResponseWriter, r *http.Request) {
	local, err := l.Logins.LocalEnabled(r.Context())
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, accessView{Local: local, LocalRequired: l.Logins.LocalRequired, SSO: l.server.auth != nil, CallbackURL: l.callbackURL()})
}

func (l *LoginRoutes) handleProviders(w http.ResponseWriter, r *http.Request) {
	providers, err := l.Logins.Providers(r.Context())
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeList(w, r, providerList, providers)
}

func (l *LoginRoutes) handlePeople(w http.ResponseWriter, r *http.Request) {
	users, err := l.Logins.People(r.Context())
	if err != nil {
		writeDomainError(w, err)
		return
	}
	managed, err := l.server.directory.Managed(r.Context())
	if err != nil {
		writeDomainError(w, err)
		return
	}
	people := make([]personView, 0, len(users))
	for _, u := range users {
		p := toPersonView(u)
		p.Managed = managed[u.ID]
		people = append(people, p)
	}
	writeList(w, r, personList, people)
}

func (l *LoginRoutes) handleLocal(w http.ResponseWriter, r *http.Request) {
	var req localLogin
	if !DecodeJSON(w, r, &req) {
		return
	}
	if req.Local == nil {
		writeDomainError(w, fmt.Errorf("%w: diga se o login com senha fica ligado (local)", cp.ErrInvalidInput))
		return
	}
	if err := l.Logins.SetLocalEnabled(r.Context(), UserFrom(r), *req.Local); err != nil {
		writeDomainError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleSaveProvider cria (sem id no caminho) ou edita um provedor, depois de
// confirmar, se estiver ligado, que ele responde.
func (l *LoginRoutes) handleSaveProvider(status int) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req providerBody
		if !DecodeJSON(w, r, &req) {
			return
		}
		secret := strings.TrimSpace(req.ClientSecret)
		p, err := access.NormalizeProvider(req.LoginProvider)
		if err != nil {
			writeDomainError(w, err)
			return
		}
		p.ID = r.PathValue("id")
		if p.ID != "" {
			old, err := l.Logins.Provider(r.Context(), p.ID)
			if err != nil {
				writeDomainError(w, err)
				return
			}
			// Quem não conhece a exigência de segundo fator não a desliga sem querer.
			if req.RequireACR == nil && p.Kind == cp.LoginOIDC {
				p.RequireACR = old.RequireACR
			}
			if req.RequireAMR == nil && p.Kind == cp.LoginOIDC {
				p.RequireAMR = old.RequireAMR
			}
			// O segredo guardado não pode ser enviado a outro endereço.
			if old.IssuerURL != p.IssuerURL && secret == "" {
				writeError(w, http.StatusUnprocessableEntity, "validation_failed", "ao mudar o endereço do provedor, informe o segredo de novo")
				return
			}
		}
		// Desligar precisa funcionar também com o provedor fora do ar.
		if p.Enabled {
			if _, err := l.connect(r.Context(), p, secret); err != nil {
				l.server.log.WarnContext(r.Context(), "provedor de login não respondeu", "endereco", p.IssuerURL, "erro", err)
				writeError(w, http.StatusUnprocessableEntity, "provider_unreachable", "não foi possível ler a configuração do provedor; confira o endereço")
				return
			}
		}
		p, err = l.Logins.SaveProvider(r.Context(), UserFrom(r), p, secret)
		if err != nil {
			writeDomainError(w, err)
			return
		}
		writeJSON(w, status, p)
	}
}

func (l *LoginRoutes) handleDeleteProvider(w http.ResponseWriter, r *http.Request) {
	if err := l.Logins.DeleteProvider(r.Context(), UserFrom(r), r.PathValue("id")); err != nil {
		writeDomainError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleLoginGroups(w http.ResponseWriter, r *http.Request) {
	respond(w, http.StatusOK)(s.groups.Rules(r.Context(), r.PathValue("provider")))
}

func (s *Server) handleSetLoginGroups(w http.ResponseWriter, r *http.Request) {
	var req loginGroupsBody
	if !DecodeJSON(w, r, &req) {
		return
	}
	respond(w, http.StatusOK)(s.groups.SetRules(r.Context(), UserFrom(r), cp.LoginGroups{Provider: r.PathValue("provider"), Source: req.Source, Claim: req.Claim, AdminGroup: req.AdminGroup, AdminGroupID: req.AdminGroupID, Links: req.Links, Revision: req.Revision}))
}

func (l *LoginRoutes) handleCreatePerson(w http.ResponseWriter, r *http.Request) {
	var req newPerson
	if !DecodeJSON(w, r, &req) {
		return
	}
	u, password, err := l.Logins.CreatePerson(r.Context(), UserFrom(r), req.Email, req.Name, req.Role)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, personCreated{toPersonView(u), password})
}

func (l *LoginRoutes) handleSetAccess(w http.ResponseWriter, r *http.Request) {
	var req personAccess
	if !DecodeJSON(w, r, &req) {
		return
	}
	if err := l.Logins.SetAccess(r.Context(), UserFrom(r), r.PathValue("id"), req.Role, req.Disabled); err != nil {
		writeDomainError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (l *LoginRoutes) handleResetPassword(w http.ResponseWriter, r *http.Request) {
	password, err := l.Logins.ResetPassword(r.Context(), UserFrom(r), r.PathValue("id"))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, newPassword{password})
}

// loginFailed volta à interface com o motivo: quem está entrando vê a tela de
// login, não uma resposta da API.
func (s *Server) loginFailed(w http.ResponseWriter, r *http.Request, code string) {
	http.Redirect(w, r, strings.TrimRight(s.cfg.PublicURL, "/")+"/?"+url.Values{"login_error": {code}}.Encode(), http.StatusFound)
}
