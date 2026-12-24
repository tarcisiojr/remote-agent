package mcpservers

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/mcpauth"
)

// Este arquivo cuida do login de cada pessoa num servidor MCP: onde ele é feito, quem o aprova,
// e ver e desfazer uma conexão (ADR 0061). O caminho da autorização está em authorize.go, e o
// uso dos tokens, em renew.go.

// LoginDeps é o que a plataforma empresta aos logins.
type LoginDeps struct {
	// Callback é o endereço fixo para onde os servidores de login devolvem a pessoa.
	Callback string
	// Document é o endereço público do documento que descreve a plataforma; vazio se a
	// instalação não é alcançada da internet.
	Document string
	Now      func() time.Time
}

// logins é o estado dos logins em memória. O que se perde num reinício se refaz: a pessoa
// começa a autorização de novo. A exceção é unsaved, que só tem algo enquanto o cofre falha.
type logins struct {
	LoginDeps
	work cp.Background
	// revoking são as revogações de um servidor que mudou: parar a plataforma não as espera.
	revoking cp.Background
	mu       sync.Mutex
	flows    map[string]*flow
	// unsaved são os tokens renovados que o cofre ainda não aceitou, por conexão. Os anteriores
	// já não valem.
	unsaved map[string]unsaved
	paused  map[string]time.Time
	// forced é quando um 401 fez renovar cada conexão pela última vez.
	forced map[string]time.Time
}

func newLogins() *logins {
	return &logins{LoginDeps: LoginDeps{Now: time.Now}, flows: map[string]*flow{}, unsaved: map[string]unsaved{}, paused: map[string]time.Time{}, forced: map[string]time.Time{}}
}

// UseLogins liga os logins, antes de a plataforma atender.
func (s *Service) UseLogins(deps LoginDeps) { s.logins.LoginDeps = deps }

// ClientDocument descreve a plataforma a um servidor de login; falso se a instalação não o
// publica.
func (s *Service) ClientDocument() (mcpauth.Document, bool) {
	d := s.logins.LoginDeps
	return mcpauth.Describe(d.Document, d.Callback, mcpauth.MethodNone), d.Document != ""
}

// CallbackURL é o endereço de retorno a cadastrar num client informado à mão.
func (s *Service) CallbackURL() string { return s.logins.Callback }

// Como a plataforma se cadastra no servidor de login.
const (
	ClientGiven     = "given"     // quem cuida do servidor informou o client
	ClientDocument  = "document"  // pelo endereço do documento dela
	ClientAutomatic = "automatic" // pelo cadastro automático
	ClientNone      = "none"      // falta informar o client
)

// FoundLogin é onde se faz o login num servidor, como quem cuida dele o confere.
type FoundLogin struct {
	Issuer string `json:"issuer"`
	// Host é o endereço em que cada pessoa vai autorizar.
	Host   string   `json:"host"`
	Scopes []string `json:"scopes"`
	// Client é como a plataforma se cadastra: given, document, automatic ou none.
	Client string `json:"client"`
	// CallbackURL é o endereço de retorno a informar no cadastro à mão.
	CallbackURL string `json:"callbackUrl"`
	// Approved diz que é o que alguém já aprovou.
	Approved bool `json:"approved"`
}

const discoverLimit = 30 * time.Second

// discover confere a rede e pergunta ao servidor onde se faz o login.
func (s *Service) discover(ctx context.Context, user cp.User, srv cp.MCPServer, approved string) (mcpauth.Login, error) {
	if srv.Auth != cp.MCPOAuth {
		return mcpauth.Login{}, fmt.Errorf("%w: este servidor não pede o login de cada pessoa", cp.ErrConflict)
	}
	hosts, err := s.networks.TargetHosts(ctx, cp.NetworkTarget{TeamID: srv.TeamID})
	if err != nil {
		return mcpauth.Login{}, err
	}
	if !cp.HostWithin(hosts, srv.Host()) {
		return mcpauth.Login{}, &Failure{Reason: ReasonNetwork}
	}
	leave, ok := s.busy.enter("login:" + user.ID)
	if !ok {
		return mcpauth.Login{}, fmt.Errorf("%w: %w", cp.ErrConflict, errBusy)
	}
	defer leave()
	ctx, cancel := context.WithTimeout(ctx, discoverLimit)
	defer cancel()
	login, err := s.client.auth.Discover(ctx, srv.URL, approved)
	if err != nil {
		failed := loginFailure(err)
		s.warn(ctx, srv, failed.cause)
		return mcpauth.Login{}, failed
	}
	return login, nil
}

// findLogin é a descoberta para a tela de quem cuida do servidor. O login que mudou volta com
// a falha, para poder ser conferido.
func (s *Service) findLogin(ctx context.Context, user cp.User, srv cp.MCPServer) (*FoundLogin, error) {
	login, err := s.discover(ctx, user, srv, srv.Issuer)
	if err != nil {
		return nil, err
	}
	found := &FoundLogin{
		Issuer: login.Issuer, Host: login.Host(), Scopes: login.Asks(srv.Scopes, nil), Client: s.clientKind(srv, login),
		CallbackURL: s.logins.Callback, Approved: srv.Issuer == login.Issuer,
	}
	if srv.Issuer != "" && !found.Approved {
		return found, &Failure{Reason: ReasonLoginChanged}
	}
	return found, nil
}

func (s *Service) clientKind(srv cp.MCPServer, login mcpauth.Login) string {
	switch {
	case srv.ClientID != "":
		return ClientGiven
	case s.logins.Document != "" && login.Documents:
		return ClientDocument
	case login.Register != "":
		return ClientAutomatic
	}
	return ClientNone
}

// app é a plataforma como o servidor de login a conhece, cadastrada agora se for preciso. Um
// cadastro só vale no servidor em que foi feito. Quem chama tem a trava do servidor.
func (s *Service) app(ctx context.Context, srv cp.MCPServer, login mcpauth.Login) (cp.MCPApp, error) {
	kept, err := s.vault.MCPApp(ctx, srv)
	if err != nil {
		return cp.MCPApp{}, s.vaultDown(ctx, srv, err)
	}
	now, app := s.logins.Now(), cp.MCPApp{}
	switch kind := s.clientKind(srv, login); {
	case kind == ClientGiven && kept.ID == "":
		return app, fmt.Errorf("%w: os dados do client não estão guardados; edite o servidor e informe-os de novo", cp.ErrConflict)
	case kind == ClientGiven && kept.Issuer != "" && kept.Issuer != login.Issuer:
		return app, fmt.Errorf("%w: o client informado é do servidor de login de antes; edite o servidor e informe o deste", cp.ErrConflict)
	case kind == ClientGiven:
		app = login.Given(kept)
	case kept.ID != "" && kept.Issuer == login.Issuer && kept.Callback == s.logins.Callback && (kept.ExpiresAt.IsZero() || now.Before(kept.ExpiresAt)):
		return kept, nil
	case kind == ClientDocument:
		app = cp.MCPApp{ID: s.logins.Document, Issuer: login.Issuer, Method: mcpauth.MethodNone, Callback: s.logins.Callback}
	case kind == ClientAutomatic:
		if app, err = s.client.auth.NewApp(ctx, login, s.logins.Callback); err != nil {
			failed := loginFailure(err)
			s.warn(ctx, srv, failed.cause)
			return cp.MCPApp{}, failed
		}
	default:
		return app, &Failure{Reason: ReasonLoginClient}
	}
	if app == kept {
		return app, nil
	}
	if err := s.vault.SetMCPApp(ctx, srv, app); err != nil {
		return cp.MCPApp{}, s.vaultDown(ctx, srv, err)
	}
	return app, nil
}

// keepApp guarda o client informado. fresh diz que o de antes não serve mais; sem ele, só o
// segredo novo entra no lugar.
func (s *Service) keepApp(ctx context.Context, srv cp.MCPServer, secret string, fresh bool) error {
	if !fresh && (srv.ClientID == "" || secret == "") {
		return nil
	}
	app, err := cp.MCPApp{}, error(nil)
	switch {
	case srv.ClientID == "":
		err = s.vault.DeleteMCPApp(ctx, srv.ID)
	default:
		if !fresh {
			app, err = s.vault.MCPApp(ctx, srv)
		}
		if err == nil {
			// Como se identificar depende de haver segredo: a próxima conexão decide de novo.
			app.ID, app.Secret, app.Method = srv.ClientID, secret, mcpauth.MethodBasic
			if secret == "" {
				app.Method = mcpauth.MethodNone
			}
			err = s.vault.SetMCPApp(ctx, srv, app)
		}
	}
	if err != nil {
		return s.vaultDown(ctx, srv, err)
	}
	return nil
}

// Approve fixa o servidor de login em que as pessoas vão autorizar: o que o servidor MCP indica
// agora, e que quem cuida dele acabou de ler. Só então alguém se conecta.
func (s *Service) Approve(ctx context.Context, user cp.User, id, issuer string) (cp.MCPServer, error) {
	srv, err := s.mine(ctx, user, id)
	if err != nil {
		return cp.MCPServer{}, err
	}
	policy, err := s.policyFor(ctx, srv.ProfileRef)
	if err == nil {
		err = acceptLogin(policy, srv)
	}
	if err != nil {
		return cp.MCPServer{}, err
	}
	login, err := s.discover(ctx, user, srv, issuer)
	if err != nil {
		return cp.MCPServer{}, err
	}
	if login.Issuer != issuer {
		return cp.MCPServer{}, &Failure{Reason: ReasonLoginChanged}
	}
	defer s.lock(id)()
	now, err := s.store.GetMCPServer(ctx, id)
	if err != nil {
		return cp.MCPServer{}, err
	}
	if now.Version != srv.Version || !now.Ready {
		return cp.MCPServer{}, fmt.Errorf("%w: o servidor mudou enquanto isso, ou não foi salvo por inteiro; abra-o e teste de novo", cp.ErrConflict)
	}
	if now.Issuer != issuer {
		if err := s.dropLogins(ctx, now); err != nil {
			return cp.MCPServer{}, err
		}
	}
	if _, err := s.app(ctx, now, login); err != nil {
		return cp.MCPServer{}, err
	}
	now.Issuer, now.SavedBy = issuer, user.ID
	if err := s.store.UpdateMCPServer(ctx, now); err != nil {
		return cp.MCPServer{}, err
	}
	if err := s.store.ReadyMCPServer(ctx, id); err != nil { // sobe a versão
		return cp.MCPServer{}, err
	}
	s.record(ctx, user, "issuer", now, "login em "+issuer+", autorizado em "+login.Host())
	return s.store.GetMCPServer(ctx, id)
}

// Estados de uma conexão.
const (
	LoginNone      = "none"
	LoginConnected = "connected"
	LoginExpired   = "expired"
	LoginAgain     = "reconnect"
)

// LoginView é a conexão da pessoa a um servidor, para ela.
type LoginView struct {
	// State é none, connected, expired ou reconnect.
	State string `json:"state"`
	// Reason é por que autorizar de novo: refused, client ou unsaved.
	Reason string   `json:"reason,omitempty"`
	Scopes []string `json:"scopes"`
	// Wanted é o que faltou num uso: conectar de novo pede também.
	Wanted []string `json:"wanted"`
	// Unattended diz se as tarefas sem ninguém por perto a usam.
	Unattended bool `json:"unattended"`
	// Since é quando ela se conectou pela primeira vez.
	Since *time.Time `json:"since,omitempty"`
}

func (s *Service) viewOf(l cp.MCPLogin) LoginView {
	v := LoginView{State: LoginConnected, Scopes: l.Scopes, Wanted: l.Wanted, Unattended: l.Unattended, Since: &l.CreatedAt}
	switch {
	case l.Reconnect == cp.MCPLoginExpired, l.EndsAt != nil && !s.logins.Now().Before(*l.EndsAt):
		v.State = LoginExpired
	case l.Reconnect != "":
		v.State, v.Reason = LoginAgain, l.Reconnect
	}
	return v
}

func (s *Service) loginView(ctx context.Context, user cp.User, srv cp.MCPServer) (*LoginView, error) {
	l, err := s.store.GetMCPLogin(ctx, srv.ID, user.ID)
	if errors.Is(err, cp.ErrNotFound) || err == nil && !l.Serves(srv) {
		return &LoginView{State: LoginNone, Scopes: []string{}, Wanted: []string{}}, nil
	}
	if err != nil {
		return nil, err
	}
	v := s.viewOf(l)
	return &v, nil
}

// OwnLogin é uma conexão na lista da pessoa, também a um servidor que ela não vê mais.
type OwnLogin struct {
	ServerID string          `json:"serverId"`
	Server   string          `json:"server"`
	Level    cp.ProfileLevel `json:"level"`
	TeamID   string          `json:"teamId,omitempty"`
	URL      string          `json:"url"`
	Issuer   string          `json:"issuer"`
	// Idle diz que ela não é usada agora: o servidor está desligado, a pessoa não o recebe mais
	// ou as regras não aceitam o login de cada uma.
	Idle bool `json:"idle"`
	LoginView
}

// own são os dados da própria pessoa.
func own(user cp.User) cp.Resource { return cp.Resource{OwnerID: user.ID} }

// OwnLogins são as conexões da pessoa.
func (s *Service) OwnLogins(ctx context.Context, user cp.User) ([]OwnLogin, error) {
	if err := cp.Authorize(user, cp.DisconnectMCP, own(user)); err != nil {
		return nil, err
	}
	list, err := s.store.MCPLogins(ctx, user.ID)
	if err != nil {
		return nil, err
	}
	out := []OwnLogin{}
	for _, l := range list {
		srv, err := s.store.GetMCPServer(ctx, l.ServerID)
		if errors.Is(err, cp.ErrNotFound) {
			continue // apagado neste instante
		}
		if err != nil {
			return nil, err
		}
		_, err = s.connectable(ctx, user, srv)
		out = append(out, OwnLogin{
			ServerID: srv.ID, Server: srv.Name, Level: srv.Level, TeamID: srv.TeamID, URL: l.URL, Issuer: l.Issuer,
			Idle: err != nil || !srv.Enabled || !l.Serves(srv), LoginView: s.viewOf(l),
		})
	}
	return out, nil
}

// connectable confere se a pessoa pode se conectar ao servidor, e devolve as regras.
func (s *Service) connectable(ctx context.Context, user cp.User, srv cp.MCPServer) (cp.ProfilePolicy, error) {
	err := cp.Authorize(user, srv.Action(cp.ReadProfile), srv.Resource())
	if err == nil {
		err = cp.Authorize(user, cp.ConnectMCP, own(user))
	}
	if err != nil {
		return cp.ProfilePolicy{}, err
	}
	policy, err := s.policyFor(ctx, srv.ProfileRef)
	if err == nil {
		err = acceptLogin(policy, srv)
	}
	return policy, err
}

func loginKey(serverID, userID string) string { return "login:" + serverID + ":" + userID }

// SetLoginTasks é a escolha da pessoa de deixar as tarefas sem ninguém por perto usarem o login
// dela. Nasce desligada, e quem cuida do servidor não a muda.
func (s *Service) SetLoginTasks(ctx context.Context, user cp.User, id string, on bool) (LoginView, error) {
	action := cp.DisconnectMCP
	if on {
		action = cp.ConnectMCP
	}
	if err := cp.Authorize(user, action, own(user)); err != nil {
		return LoginView{}, err
	}
	defer s.lock(loginKey(id, user.ID))()
	l, err := s.store.GetMCPLogin(ctx, id, user.ID)
	if err != nil {
		return LoginView{}, err
	}
	srv, err := s.store.GetMCPServer(ctx, id)
	if err != nil {
		return LoginView{}, err
	}
	if l.Unattended != on {
		l.Unattended = on
		if err := s.store.PutMCPLogin(ctx, l); err != nil {
			return LoginView{}, err
		}
		s.record(ctx, user, "login_tasks", srv, fmt.Sprintf("tarefas=%t", on))
	}
	return s.viewOf(l), nil
}

// O que houve com o acesso no servidor de login quando a conexão foi desfeita.
const (
	RevocationDone = "revoked"
	// RevocationFailed é a que ele não confirmou.
	RevocationFailed = "failed"
	// RevocationManual é a de quem não oferece revogação, ou de um acesso que já tinha acabado.
	RevocationManual = "manual"
)

// Disconnected é o que resta fazer depois de desfazer uma conexão.
type Disconnected struct {
	Revocation string `json:"revocation"`
	Issuer     string `json:"issuer"`
}

const revokeLimit = 20 * time.Second

// Disconnect desfaz a conexão da pessoa, que para na hora, e a revoga no servidor de login.
func (s *Service) Disconnect(ctx context.Context, user cp.User, id string) (Disconnected, error) {
	if err := cp.Authorize(user, cp.DisconnectMCP, own(user)); err != nil {
		return Disconnected{}, err
	}
	srv, err := s.store.GetMCPServer(ctx, id)
	if err != nil {
		return Disconnected{}, err
	}
	l, err := s.store.GetMCPLogin(ctx, id, user.ID)
	if err != nil {
		return Disconnected{}, err
	}
	given, err := s.forget(ctx, srv, l)
	if err != nil {
		return Disconnected{}, err
	}
	out := Disconnected{Revocation: s.revoke(context.WithoutCancel(ctx), srv, given), Issuer: l.Issuer}
	s.record(ctx, user, "login_disconnect", srv, "login em "+l.Issuer+", revogação: "+out.Revocation)
	return out, nil
}

// given é o que se recebeu de um servidor de login, com o cadastro que o pediu.
type given struct {
	app   cp.MCPApp
	grant cp.MCPGrant
}

// forget apaga os tokens e a conexão, e devolve o que falta revogar. Se o cofre falha, ela
// fica, para alguém poder tentar de novo.
func (s *Service) forget(ctx context.Context, srv cp.MCPServer, l cp.MCPLogin) (given, error) {
	defer s.lock(loginKey(l.ServerID, l.UserID))()
	// Sem eles ainda dá para apagar: só a revogação fica por fazer.
	grant, err := s.grant(ctx, l)
	s.warn(ctx, srv, err)
	app, err := s.vault.MCPApp(ctx, srv)
	s.warn(ctx, srv, err)
	if err := s.vault.DeleteMCPGrant(ctx, l.ID); err != nil {
		return given{}, s.vaultDown(ctx, srv, err)
	}
	s.logins.clear(l.ID)
	if err := s.store.DeleteMCPLogin(ctx, l.ID); err != nil && !errors.Is(err, cp.ErrNotFound) {
		return given{}, err
	}
	return given{app, grant}, nil
}

// revoke encerra os tokens no servidor que os deu.
func (s *Service) revoke(ctx context.Context, srv cp.MCPServer, g given) string {
	if g.grant.Access == "" || g.grant.RevokeURL == "" {
		return RevocationManual
	}
	ctx, cancel := context.WithTimeout(ctx, revokeLimit)
	defer cancel()
	if g.app.ID != g.grant.ClientID {
		return RevocationFailed
	}
	if err := s.client.auth.Revoke(ctx, g.app, g.grant); err != nil {
		s.warn(ctx, srv, err)
		return RevocationFailed
	}
	return RevocationDone
}

// dropLogins desfaz as conexões de todas as pessoas a um servidor que mudou ou saiu do cadastro.
// A revogação segue em segundo plano. Quem chama tem a trava dele.
func (s *Service) dropLogins(ctx context.Context, srv cp.MCPServer) error {
	list, err := s.store.MCPServerLogins(ctx, srv.ID)
	if err != nil {
		return err
	}
	var all []given
	for _, l := range list {
		one, err := s.forget(ctx, srv, l)
		if err != nil {
			return err
		}
		all = append(all, one)
	}
	if len(all) > 0 {
		s.logins.revoking.GoFrom(ctx, time.Duration(len(all))*revokeLimit, func(ctx context.Context) {
			for _, one := range all {
				s.revoke(ctx, srv, one)
			}
		})
	}
	return nil
}
