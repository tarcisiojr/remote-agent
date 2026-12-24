package mcpservers

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"sync"
	"sync/atomic"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/mcpauth"
)

// Este arquivo cuida do login de cada pessoa num servidor MCP: onde ele é feito, quem o aprova,
// e ver e desfazer uma conexão (ADR 0061). O caminho da autorização está em authorize.go, e o
// uso dos tokens, em renew.go.

// LoginDeps é o que a plataforma empresta aos logins.
type LoginDeps struct {
	// Callback é o começo do endereço para onde os servidores de login devolvem a pessoa. Cada
	// servidor MCP tem o seu, com o id dele no fim: a resposta de um não serve a outro (RFC 9700,
	// 4.4.2).
	Callback string
	// Documents diz que a internet alcança os documentos que descrevem a plataforma.
	Documents bool
	Now       func() time.Time
}

func (d LoginDeps) callback(serverID string) string { return d.Callback + "/" + serverID }

// document é o endereço do que descreve a plataforma a quem faz o login deste servidor.
func (d LoginDeps) document(serverID string) string { return d.callback(serverID) + "/client.json" }

// logins é o estado dos logins em memória. O que se perde num reinício se refaz: a pessoa
// começa a autorização de novo. A exceção é unsaved, que só tem algo enquanto o cofre falha.
type logins struct {
	LoginDeps
	work cp.Background
	// revoking são as revogações de um servidor que mudou, e revokes, quantas faltam. Parar a
	// plataforma as espera só por revokeWait.
	revoking cp.Background
	revokes  atomic.Int64
	// revokeWait só muda nos testes.
	revokeWait time.Duration
	mu         sync.Mutex
	flows      map[string]*flow
	// unsaved são os tokens renovados que o cofre ainda não aceitou, por conexão. Os anteriores
	// já não valem.
	unsaved map[string]unsaved
	paused  map[string]time.Time
	// forced é quando um 401 fez renovar cada conexão pela última vez.
	forced map[string]time.Time
}

func newLogins() *logins {
	return &logins{LoginDeps: LoginDeps{Now: time.Now}, flows: map[string]*flow{}, unsaved: map[string]unsaved{}, paused: map[string]time.Time{}, forced: map[string]time.Time{}, revokeWait: revokeWait}
}

// UseLogins liga os logins, antes de a plataforma atender.
func (s *Service) UseLogins(deps LoginDeps) { s.logins.LoginDeps = deps }

var serverID = regexp.MustCompile(`^mcp-[a-z0-9]{1,40}$`)

// ClientDocument descreve a plataforma ao servidor de login de um servidor MCP; falso se a
// instalação não o publica. Ele é público, e não diz se o servidor existe.
func (s *Service) ClientDocument(id string) (mcpauth.Document, bool) {
	d := s.logins.LoginDeps
	return mcpauth.Describe(d.document(id), d.callback(id), mcpauth.MethodNone), d.Documents && serverID.MatchString(id)
}

// Como a plataforma se cadastra no servidor de login.
const (
	ClientGiven     = "given"     // quem cuida do servidor informou o client
	ClientDocument  = "document"  // pelo endereço do documento dela
	ClientAutomatic = "automatic" // pelo cadastro automático
	ClientNone      = "none"      // falta informar o client
	ClientOther     = "other"     // o client informado é de outro servidor de login
)

// FoundLogin é onde se faz o login num servidor, como quem cuida dele o confere.
type FoundLogin struct {
	Issuer string `json:"issuer"`
	// Host é o endereço em que cada pessoa vai autorizar.
	Host   string   `json:"host"`
	Scopes []string `json:"scopes"`
	// Resource é para o que o acesso vale, se for mais que este servidor.
	Resource string `json:"resource,omitempty"`
	// Client é como a plataforma se cadastra: given, document, automatic, none ou other.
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
		CallbackURL: s.logins.callback(srv.ID), Resource: login.Beyond(srv.URL), Approved: approved(srv, login),
	}
	if found.Client == ClientGiven {
		kept, err := s.vault.MCPApp(ctx, srv)
		if err != nil {
			return nil, s.vaultDown(ctx, srv, err)
		}
		if otherLogin(kept, login) {
			found.Client = ClientOther
		}
	}
	if srv.Issuer != "" && !found.Approved {
		return found, &Failure{Reason: ReasonLoginChanged}
	}
	return found, nil
}

// approved diz se o login é o que alguém aprovou: o servidor, a página e para o que ele vale.
func approved(srv cp.MCPServer, login mcpauth.Login) bool {
	return srv.Issuer == login.Issuer && srv.LoginHost == login.Host() && srv.LoginResource == login.Beyond(srv.URL)
}

// otherLogin diz que o client informado já foi usado em outro servidor de login.
func otherLogin(kept cp.MCPApp, login mcpauth.Login) bool {
	return kept.Issuer != "" && kept.Issuer != login.Issuer
}

func (s *Service) clientKind(srv cp.MCPServer, login mcpauth.Login) string {
	switch {
	case srv.ClientID != "":
		return ClientGiven
	case s.logins.Documents && login.Documents:
		return ClientDocument
	case login.Register != "":
		return ClientAutomatic
	}
	return ClientNone
}

// app é a plataforma como o servidor de login a conhece, cadastrada agora se for preciso.
// Quem chama tem a trava do servidor.
func (s *Service) app(ctx context.Context, srv cp.MCPServer, login mcpauth.Login) (cp.MCPApp, error) {
	kept, err := s.vault.MCPApp(ctx, srv)
	if err != nil {
		return cp.MCPApp{}, s.vaultDown(ctx, srv, err)
	}
	app, err := s.appIn(ctx, srv, login, kept)
	if err != nil || app == kept {
		return app, err
	}
	if err := s.vault.SetMCPApp(ctx, srv, app); err != nil {
		return cp.MCPApp{}, s.vaultDown(ctx, srv, err)
	}
	return app, nil
}

// appIn é app sem gravar: kept, o que o cofre tem, pode ainda ser preciso para revogar. Um
// cadastro só vale no servidor em que foi feito.
func (s *Service) appIn(ctx context.Context, srv cp.MCPServer, login mcpauth.Login, kept cp.MCPApp) (cp.MCPApp, error) {
	now, callback := s.logins.Now(), s.logins.callback(srv.ID)
	switch kind := s.clientKind(srv, login); {
	case kind == ClientGiven && kept.ID == "":
		return cp.MCPApp{}, fmt.Errorf("%w: os dados do client não estão guardados; edite o servidor e informe-os de novo", cp.ErrConflict)
	case kind == ClientGiven && otherLogin(kept, login):
		return cp.MCPApp{}, fmt.Errorf("%w: o client informado é do servidor de login de antes; edite o servidor e informe o deste", cp.ErrConflict)
	case kind == ClientGiven:
		return login.Given(kept), nil
	case kept.ID != "" && kept.Issuer == login.Issuer && kept.Callback == callback && (kept.ExpiresAt.IsZero() || now.Before(kept.ExpiresAt)):
		return kept, nil
	case kind == ClientDocument:
		return cp.MCPApp{ID: s.logins.document(srv.ID), Issuer: login.Issuer, Method: mcpauth.MethodNone, Callback: callback}, nil
	case kind == ClientAutomatic:
		app, err := s.client.auth.NewApp(ctx, login, callback)
		if err != nil {
			failed := loginFailure(err)
			s.warn(ctx, srv, failed.cause)
			return cp.MCPApp{}, failed
		}
		return app, nil
	}
	return cp.MCPApp{}, &Failure{Reason: ReasonLoginClient}
}

// checkSecret diz em srv se o client tem segredo, e recusa a mudança que o perderia: o cofre só
// o tem para o mesmo endereço, e pode tê-lo perdido numa restauração. another diz que o login
// de antes não vale mais.
func (s *Service) checkSecret(ctx context.Context, old cp.MCPServer, srv *cp.MCPServer, secret string, another bool) error {
	kept := srv.ClientID != "" && srv.ClientID == old.ClientID && old.HasSecret
	srv.HasSecret = srv.ClientID != "" && (secret != "" || kept)
	if secret != "" || !kept {
		return nil
	}
	if !another {
		app, err := s.vault.MCPApp(ctx, old)
		if err != nil {
			return s.vaultDown(ctx, old, err)
		}
		if app.Secret != "" {
			return nil
		}
	}
	return fmt.Errorf("%w: informe de novo o segredo do client; o de antes não está guardado, ou era de outro endereço", cp.ErrInvalidInput)
}

// keepApp guarda o client informado. fresh diz que um cadastro automático não serve mais.
func (s *Service) keepApp(ctx context.Context, srv cp.MCPServer, secret string, fresh bool) error {
	if srv.ClientID == "" {
		if !fresh {
			return nil
		}
		if err := s.vault.DeleteMCPApp(ctx, srv.ID); err != nil {
			return s.vaultDown(ctx, srv, err)
		}
		return s.solved(ctx, srv)
	}
	app, err := s.vault.MCPApp(ctx, srv) // vazio, se é o de outro endereço ou de outro client
	if err == nil && (secret != "" || app.ID == "") {
		// Como se identificar depende de haver segredo: a próxima conexão decide de novo.
		app.ID, app.Secret, app.Method = srv.ClientID, secret, mcpauth.MethodBasic
		if secret == "" {
			app.Method = mcpauth.MethodNone
		}
		if err = s.vault.SetMCPApp(ctx, srv, app); err == nil {
			return s.solved(ctx, srv)
		}
	}
	if err != nil {
		return s.vaultDown(ctx, srv, err)
	}
	return nil
}

// solved esquece o problema do client de antes, e deixa os logins tentarem renovar já.
func (s *Service) solved(ctx context.Context, srv cp.MCPServer) error {
	if _, err := s.store.SetMCPLoginProblem(ctx, srv.ID, ""); err != nil {
		return err
	}
	list, err := s.store.MCPServerLogins(ctx, srv.ID)
	s.logins.mu.Lock()
	defer s.logins.mu.Unlock()
	for _, l := range list {
		delete(s.logins.paused, l.ID)
	}
	return err
}

// Approval é o login que quem cuida do servidor leu no teste.
type Approval struct {
	Issuer string `json:"issuer"`
	// Host é o endereço da página de login.
	Host string `json:"host"`
	// Resource é para o que o acesso vale, se o teste disse que é mais que este servidor.
	Resource string `json:"resource,omitempty"`
}

// Approve fixa o servidor de login em que as pessoas vão autorizar: o que o servidor MCP indica
// agora, e que quem cuida dele acabou de ler. Só então alguém se conecta.
func (s *Service) Approve(ctx context.Context, user cp.User, id string, read Approval) (cp.MCPServer, error) {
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
	login, err := s.discover(ctx, user, srv, read.Issuer)
	if err != nil {
		return cp.MCPServer{}, err
	}
	if (Approval{login.Issuer, login.Host(), login.Beyond(srv.URL)}) != read {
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
	if err := s.enter(ctx, user, now, login); err != nil {
		return cp.MCPServer{}, err
	}
	now.Issuer, now.LoginHost, now.LoginResource, now.SavedBy = read.Issuer, read.Host, read.Resource, user.ID
	if err := s.store.UpdateMCPServer(ctx, now); err != nil {
		return cp.MCPServer{}, err
	}
	if err := s.store.ReadyMCPServer(ctx, id); err != nil { // sobe a versão
		return cp.MCPServer{}, err
	}
	detail := "login em " + read.Issuer + ", autorizado em " + read.Host
	if read.Resource != "" {
		detail += ", vale para " + read.Resource
	}
	s.record(ctx, user, "issuer", now, detail)
	return s.store.GetMCPServer(ctx, id)
}

// enter prepara o cadastro da plataforma no login aprovado. As conexões ao de antes só se
// desfazem quando nada mais pode recusar o novo, e com o cadastro antigo ainda no cofre, que é
// preciso para revogá-las.
func (s *Service) enter(ctx context.Context, user cp.User, srv cp.MCPServer, login mcpauth.Login) error {
	if srv.Issuer == login.Issuer {
		_, err := s.app(ctx, srv, login)
		return err
	}
	kept, err := s.vault.MCPApp(ctx, srv)
	if err != nil {
		return s.vaultDown(ctx, srv, err)
	}
	app, err := s.appIn(ctx, srv, login, kept)
	if err != nil {
		return err
	}
	if kept.ID != "" { // a prova de que o cofre grava
		if err := s.vault.SetMCPApp(ctx, srv, kept); err != nil {
			return s.vaultDown(ctx, srv, err)
		}
	}
	if err := s.dropLogins(ctx, user, srv, droppedChanged); err != nil {
		return err
	}
	if err := s.vault.SetMCPApp(ctx, srv, app); err != nil {
		return s.vaultDown(ctx, srv, err)
	}
	return nil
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

// O que a pessoa lê quando a conexão dela é desfeita com as dos outros.
const (
	droppedChanged = "mudou, e a sua conexão a ele foi desfeita. Para os agentes voltarem a usá-lo, conecte de novo em " + whereToConnect + "."
	droppedHeaders = "não usa mais o login de cada pessoa, e a sua conexão a ele foi desfeita. Você não precisa fazer nada."
	droppedGone    = "saiu do cadastro, e a sua conexão a ele foi desfeita."
)

// dropLogins desfaz as conexões de todas as pessoas a um servidor que mudou ou saiu do cadastro,
// avisa cada uma e registra quantas foram. A revogação segue em segundo plano. Quem chama tem a
// trava dele.
func (s *Service) dropLogins(ctx context.Context, user cp.User, srv cp.MCPServer, why string) error {
	list, err := s.store.MCPServerLogins(ctx, srv.ID)
	if err != nil {
		return err
	}
	var all []given
	for _, l := range list {
		var one given
		if one, err = s.forget(ctx, srv, l); err != nil {
			break
		}
		all = append(all, one)
		s.sandboxes.Notify(l.UserID, "O servidor MCP "+srv.Name+" "+why)
	}
	if len(all) == 0 {
		return err
	}
	s.record(ctx, user, "login_disconnect", srv, fmt.Sprintf("conexões desfeitas com a mudança: %d de %d", len(all), len(list)))
	s.logins.revokes.Add(int64(len(all)))
	s.logins.revoking.GoFrom(ctx, time.Duration(len(all))*revokeLimit, func(ctx context.Context) {
		for _, one := range all {
			s.revoke(ctx, srv, one)
			s.logins.revokes.Add(-1)
		}
	})
	return err
}
