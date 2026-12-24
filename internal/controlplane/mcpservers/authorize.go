package mcpservers

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"fmt"
	"maps"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/mcpauth"
	"remote-agents/internal/ids"
)

const (
	// flowTTL é quanto a pessoa tem para autorizar.
	flowTTL = 10 * time.Minute
	// maxFlows é quantas autorizações abertas cada pessoa tem; a mais antiga sai.
	maxFlows = 5
	// exchangeLimit é quanto dura a troca do código, mesmo que a página se feche.
	exchangeLimit = 30 * time.Second
)

var (
	// ErrAuthorizationExpired é uma volta que não corresponde a nenhuma autorização aberta.
	ErrAuthorizationExpired = errors.New("esta autorização venceu ou já foi usada; comece de novo")
	// ErrAuthorizationOther é uma volta em outra sessão ou de outra pessoa.
	ErrAuthorizationOther = errors.New("esta autorização foi começada em outra sessão; comece de novo nesta")
)

// Started é a página em que a pessoa autoriza, com o que ela precisa ler antes de ir.
type Started struct {
	URL string `json:"url"`
	// Host é o endereço da página, e Issuer, o servidor de login que quem cuida aprovou.
	Host   string `json:"host"`
	Issuer string `json:"issuer"`
	// Scopes são as permissões pedidas; vazia, o servidor de login decide.
	Scopes []string `json:"scopes"`
}

// Authorization é como uma autorização terminou.
type Authorization struct {
	// State é waiting, connected ou failed.
	State   string `json:"state"`
	Message string `json:"message,omitempty"`
	// Server e Level dizem de que servidor ela é.
	Server string          `json:"server"`
	Level  cp.ProfileLevel `json:"level"`
	TeamID string          `json:"teamId,omitempty"`
}

// Estados de uma autorização, além de LoginConnected.
const (
	AuthorizationWaiting = "waiting"
	AuthorizationFailed  = "failed"
)

// flow é uma autorização em andamento, presa à pessoa, à sessão dela e ao servidor de login. O
// estado que vai na URL só fica como hash.
type flow struct {
	id, userID     string
	session, state [32]byte
	verifier       string
	expires        time.Time
	server         cp.MCPServer
	login          mcpauth.Login
	app            cp.MCPApp
	scopes         []string
	result         Authorization
}

func (f *flow) belongs(user cp.User, session string) bool {
	sum := sha256.Sum256([]byte(session))
	return f.userID == user.ID && subtle.ConstantTimeCompare(f.session[:], sum[:]) == 1
}

// Connect começa a conexão da pessoa ao servidor. session é a sessão web dela: só ela termina a
// autorização.
func (s *Service) Connect(ctx context.Context, user cp.User, session, id string) (Started, error) {
	srv, err := s.store.GetMCPServer(ctx, id)
	if err == nil {
		_, err = s.connectable(ctx, user, srv)
	}
	if err != nil {
		return Started{}, err
	}
	if srv.Auth != cp.MCPOAuth || srv.Issuer == "" || !srv.Enabled || !srv.Ready {
		return Started{}, fmt.Errorf("%w: este servidor não está pronto para receber logins; fale com quem cuida dele", cp.ErrConflict)
	}
	login, err := s.discover(ctx, user, srv, srv.Issuer)
	if err != nil {
		return Started{}, err
	}
	if !approved(srv, login) {
		return Started{}, &Failure{Reason: ReasonLoginChanged}
	}
	app, err := s.appFor(ctx, srv, login)
	if err != nil {
		return Started{}, err
	}
	old, err := s.store.GetMCPLogin(ctx, id, user.ID)
	if err != nil && !errors.Is(err, cp.ErrNotFound) {
		return Started{}, err
	}
	state := ids.Hex(32)
	f := &flow{
		id: ids.New("mca-"), userID: user.ID, session: sha256.Sum256([]byte(session)), state: sha256.Sum256([]byte(state)), verifier: ids.Hex(32),
		expires: s.logins.Now().Add(flowTTL), server: srv, login: login, app: app, scopes: login.Asks(srv.Scopes, old.Wanted),
	}
	f.result = f.ended(AuthorizationWaiting, "")
	s.logins.open(f)
	return Started{URL: login.AuthorizeURL(app, s.logins.callback(id), state, f.verifier, f.scopes), Host: login.Host(), Issuer: login.Issuer, Scopes: f.scopes}, nil
}

// appFor é app com a trava do servidor: duas pessoas ao mesmo tempo fazem um cadastro só.
func (s *Service) appFor(ctx context.Context, srv cp.MCPServer, login mcpauth.Login) (cp.MCPApp, error) {
	defer s.lock(srv.ID)()
	now, err := s.store.GetMCPServer(ctx, srv.ID)
	if err == nil && now.Version != srv.Version {
		err = changedMeanwhile
	}
	if err != nil {
		return cp.MCPApp{}, err
	}
	return s.app(ctx, srv, login)
}

var changedMeanwhile = fmt.Errorf("%w: o servidor mudou enquanto você se conectava; comece de novo", cp.ErrConflict)

func (f *flow) ended(state, message string) Authorization {
	return Authorization{State: state, Message: message, Server: f.server.Name, Level: f.server.Level, TeamID: f.server.TeamID}
}

// open guarda a autorização. As vencidas saem aqui: não há o que revogar nelas.
func (l *logins) open(f *flow) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.Now()
	maps.DeleteFunc(l.flows, func(_ string, o *flow) bool { return now.After(o.expires) })
	for {
		var mine []*flow
		var oldest *flow
		for _, o := range l.flows {
			if o.userID != f.userID {
				continue
			}
			if mine = append(mine, o); oldest == nil || o.expires.Before(oldest.expires) {
				oldest = o
			}
		}
		if len(mine) < maxFlows {
			break
		}
		delete(l.flows, oldest.id)
	}
	l.flows[f.id] = f
}

// claim acha a autorização pelo estado e o gasta: uma segunda volta com o mesmo não acha nada.
func (l *logins) claim(state string) *flow {
	l.mu.Lock()
	defer l.mu.Unlock()
	sum := sha256.Sum256([]byte(state))
	for _, f := range l.flows {
		if f.state != [32]byte{} && subtle.ConstantTimeCompare(f.state[:], sum[:]) == 1 {
			f.state = [32]byte{}
			if l.Now().After(f.expires) {
				return nil
			}
			return f
		}
	}
	return nil
}

func (l *logins) settle(f *flow, result Authorization) {
	l.mu.Lock()
	defer l.mu.Unlock()
	f.result = result
}

// Answer é o que veio na volta. Tudo aqui vem da URL.
type Answer struct {
	// Server é o servidor MCP do endereço de retorno em que ela chegou.
	Server                     string
	State, Code, Error, Issuer string
}

const (
	otherIssuer  = "A resposta não veio do servidor de login que foi aprovado, e nada foi enviado a ele. Comece de novo; se repetir, avise quem cuida do servidor."
	notGranted   = "Você não autorizou o acesso, e nada mudou."
	notConcluded = "O servidor de login não concluiu a autorização, e nada mudou. Tente de novo; se continuar, fale com quem cuida do servidor."
)

// Return termina a autorização com o que veio na volta, e devolve o id com que a tela lê o
// resultado.
func (s *Service) Return(ctx context.Context, user cp.User, session string, answer Answer) (string, error) {
	f := s.logins.claim(answer.State)
	if f == nil {
		return "", ErrAuthorizationExpired
	}
	if !f.belongs(user, session) {
		s.logins.mu.Lock()
		delete(s.logins.flows, f.id)
		s.logins.mu.Unlock()
		return "", ErrAuthorizationOther
	}
	switch {
	// Primeiro, quem respondeu: o código, e até o erro, de outro servidor não são para nós.
	case answer.Server != f.server.ID, answer.Issuer != f.login.Issuer && (answer.Issuer != "" || f.login.SaysIssuer):
		s.log.WarnContext(ctx, "volta de outro servidor de login", "servidor", f.server.ID)
		s.logins.settle(f, f.ended(AuthorizationFailed, otherIssuer))
	case answer.Code == "" && answer.Error == "access_denied":
		s.logins.settle(f, f.ended(AuthorizationFailed, notGranted))
	case answer.Code == "":
		s.logins.settle(f, f.ended(AuthorizationFailed, notConcluded))
	default:
		s.finish(ctx, user, f, answer.Code)
	}
	return f.id, nil
}

// finish troca o código e guarda a conexão, até o fim, mesmo que a página se feche.
func (s *Service) finish(ctx context.Context, user cp.User, f *flow, code string) {
	done := make(chan struct{})
	s.logins.work.GoFrom(ctx, exchangeLimit, func(ctx context.Context) {
		defer close(done)
		result := f.ended(LoginConnected, "")
		if err := s.connect(ctx, user, f, code); err != nil {
			s.log.WarnContext(ctx, "conexão a um servidor MCP não concluída", "servidor", f.server.ID, "erro", err)
			result = f.ended(AuthorizationFailed, explainConnect(err))
		}
		s.logins.settle(f, result)
	})
	<-done
}

// explainConnect é o que a pessoa lê: o texto de um servidor de fora não passa.
func explainConnect(err error) string {
	switch {
	case errors.Is(err, cp.ErrConflict), errors.Is(err, cp.ErrSecretsUnavailable):
		return "A conexão não foi guardada. Comece de novo; se continuar, fale com quem administra."
	case errors.Is(err, cp.ErrForbidden), errors.Is(err, cp.ErrNotFound):
		return "Você não recebe mais este servidor."
	case errors.Is(err, mcpauth.ErrApp):
		return "O servidor de login não reconheceu o cadastro da plataforma. Avise quem cuida do servidor."
	}
	return notConcluded
}

func (s *Service) connect(ctx context.Context, user cp.User, f *flow, code string) error {
	got, err := s.client.auth.Exchange(ctx, f.login, f.app, s.logins.callback(f.server.ID), code, f.verifier)
	if errors.Is(err, mcpauth.ErrApp) && f.server.ClientID == "" {
		s.staleApp(ctx, f.server, f.app)
	} else if errors.Is(err, mcpauth.ErrApp) {
		s.clientRefused(ctx, f.server)
	}
	if err != nil {
		return err
	}
	s.clientAccepted(ctx, f.server)
	g := s.granted(got)
	g.ClientID, g.Resource, g.TokenURL, g.RevokeURL = f.app.ID, f.login.Resource, f.login.Token, f.login.Revoke
	if err := s.keepLogin(ctx, user, f, g, got.Scopes); err != nil {
		s.revoke(ctx, f.server, given{f.app, g})
		return err
	}
	return nil
}

// keepLogin confere de novo o servidor, que pode ter mudado, e guarda a conexão.
func (s *Service) keepLogin(ctx context.Context, user cp.User, f *flow, g cp.MCPGrant, scopes []string) error {
	defer s.lock(f.server.ID)()
	srv, err := s.store.GetMCPServer(ctx, f.server.ID)
	if err == nil {
		_, err = s.connectable(ctx, user, srv)
	}
	if err != nil {
		return err
	}
	// Sem Ready, ele está saindo do cadastro: ninguém apagaria os tokens guardados agora.
	if !srv.Ready || srv.URL != f.server.URL || !approved(srv, f.login) || srv.Auth != cp.MCPOAuth || srv.ClientID != f.server.ClientID {
		return changedMeanwhile
	}
	defer s.lock(loginKey(srv.ID, user.ID))()
	l, err := s.store.GetMCPLogin(ctx, srv.ID, user.ID)
	if errors.Is(err, cp.ErrNotFound) {
		l, err = cp.MCPLogin{ID: ids.New("mcl-"), ServerID: srv.ID, UserID: user.ID}, nil
	}
	if err != nil {
		return err
	}
	if len(scopes) == 0 {
		scopes = f.scopes
	}
	l.URL, l.Issuer, l.Scopes, l.Wanted, l.EndsAt = srv.URL, srv.Issuer, scopes, nil, endOf(g)
	// O registro antes, marcado: tokens que ele não aponta não seriam achados para apagar.
	l.Reconnect = cp.MCPLoginUnsaved
	if err := s.store.PutMCPLogin(ctx, l); err != nil {
		return err
	}
	if err := s.vault.SetMCPGrant(ctx, l, g); err != nil {
		return s.vaultDown(ctx, srv, err)
	}
	s.logins.clear(l.ID)
	l.Reconnect = ""
	if err := s.store.PutMCPLogin(ctx, l); err != nil {
		return err
	}
	s.record(ctx, user, "login_connect", srv, fmt.Sprintf("login em %s, %d permissões", srv.Issuer, len(l.Scopes)))
	return nil
}

// Authorization diz à pessoa, na sessão em que ela começou, como a autorização terminou.
func (s *Service) Authorization(user cp.User, session, id string) (Authorization, error) {
	s.logins.mu.Lock()
	defer s.logins.mu.Unlock()
	f := s.logins.flows[id]
	if f == nil || !f.belongs(user, session) || s.logins.Now().After(f.expires) {
		return Authorization{}, ErrAuthorizationExpired
	}
	return f.result, nil
}
