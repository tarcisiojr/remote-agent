package connections

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"fmt"
	"slices"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/scm"
	"remote-agents/internal/ids"
)

const (
	// flowTTL é quanto a pessoa tem para autorizar e, se for o caso, confirmar.
	flowTTL = 10 * time.Minute
	// maxFlows é quantas autorizações abertas cada pessoa tem; a mais antiga sai.
	maxFlows = 5
	// exchangeLimit é quanto dura a troca do código, mesmo que a página se feche.
	exchangeLimit = 40 * time.Second
)

var (
	// ErrAuthorizationExpired indica uma volta que não corresponde a nenhuma
	// autorização aberta: venceu, já foi usada ou a plataforma reiniciou.
	ErrAuthorizationExpired = errors.New("esta autorização venceu ou já foi usada; comece de novo")
	// ErrAuthorizationOther indica uma volta em outra sessão ou de outra pessoa.
	ErrAuthorizationOther = errors.New("esta autorização foi começada em outra sessão; comece de novo nesta")
)

// AuthorizeRequest começa uma autorização: a de uma conta nova, na aplicação
// AppID, ou a de uma que já existe, que continua a mesma.
type AuthorizeRequest struct {
	ConnectionID string       `json:"connectionId"`
	AppID        string       `json:"appId"`
	Name         string       `json:"name"`
	Scopes       []string     `json:"scopes"`
	Default      bool         `json:"default"`
	Repositories *cp.RepoRule `json:"repositories"`
}

// Started é a página do servidor de código em que a pessoa autoriza.
type Started struct {
	URL string `json:"url"`
}

// Estados de uma autorização.
const (
	AuthorizationWaiting   = "waiting"
	AuthorizationConnected = "connected"
	// AuthorizationConfirm espera a pessoa aceitar que a conta passe a ser de outro usuário.
	AuthorizationConfirm = "confirm"
	AuthorizationFailed  = "failed"
)

// Authorization é como uma autorização terminou, para a tela mostrar.
type Authorization struct {
	State   string `json:"state"`
	Message string `json:"message,omitempty"`
	// Connection é a conta conectada.
	Connection *cp.Connection `json:"connection,omitempty"`
}

// authorized é o que o servidor devolveu depois de a pessoa autorizar ou, com
// installation, a instalação de um App que ela provou administrar.
type authorized struct {
	grant          cp.CodeGrant
	base, username string
	appID          string
	installation   int64
	repos          map[string]int64 // ver cp.Connection.RepoIDs
}

// credential é o que guardar na conta.
func (a *authorized) credential() credential {
	if a.installation != 0 {
		return credential{installation: a.installation}
	}
	return credential{grant: &a.grant}
}

// fill faz a conta agir com o que foi autorizado.
func (a *authorized) fill(c *cp.Connection) {
	c.Username, c.Auth, c.AppID, c.InstallationID, c.RepoIDs, c.Reconnect = a.username, cp.AuthOAuth, a.appID, a.installation, a.repos, ""
	if a.installation != 0 {
		c.Auth = cp.AuthInstallation
	}
}

// flow é uma autorização em andamento. O estado que vai ao servidor só fica como hash.
type flow struct {
	id, userID     string
	session, state [32]byte
	verifier       string
	expires        time.Time
	req            AuthorizeRequest
	app            cp.CodeApp
	given          *authorized // espera confirmação
	result         Authorization
}

// Authorize confere o pedido e devolve a página do servidor de código. session é
// a sessão web da pessoa: só ela termina a autorização.
func (s *Service) Authorize(ctx context.Context, user cp.User, session string, req AuthorizeRequest) (Started, error) {
	if err := cp.CheckOperator(user); err != nil {
		return Started{}, err
	}
	same := func(a cp.CodeApp) bool { return a.ID == req.AppID }
	if req.ConnectionID != "" {
		c, err := s.get(ctx, user, cp.EditConnection, req.ConnectionID)
		if err != nil {
			return Started{}, err
		}
		same = func(a cp.CodeApp) bool { return a.Provider == c.Provider && a.BaseURL == c.BaseURL }
	}
	apps, err := s.store.CodeApps(ctx)
	if err != nil {
		return Started{}, err
	}
	i := slices.IndexFunc(apps, same)
	if i < 0 {
		return Started{}, fmt.Errorf("%w: este servidor não tem uma aplicação cadastrada; peça a quem administra", cp.ErrInvalidInput)
	}
	f := &flow{
		id: ids.New("aut-"), userID: user.ID, session: sha256.Sum256([]byte(session)), verifier: ids.Hex(32),
		expires: s.oauth.Now().Add(flowTTL), req: req, app: apps[i], result: Authorization{State: AuthorizationWaiting},
	}
	if req.ConnectionID == "" { // o que está errado aparece antes de sair da plataforma
		c, limit, err := s.draft(ctx, user, f.request())
		if err == nil {
			_, err = s.name(ctx, c, req.Name)
		}
		if err == nil {
			err = s.room(ctx, user, c, limit)
		}
		if err != nil {
			return Started{}, err
		}
	}
	p, app, err := s.flowApp(ctx, f)
	if err != nil {
		return Started{}, err
	}
	state := ids.Hex(32)
	f.state = sha256.Sum256([]byte(state))
	s.open(f)
	return Started{URL: p.OAuth.AuthorizeURL(app, state, scm.Challenge(f.verifier))}, nil
}

// room recusa a conta que passaria do limite. A gravação confere de novo.
func (s *Service) room(ctx context.Context, user cp.User, c cp.Connection, limit int) error {
	list, err := s.store.ListConnections(ctx, user.ID)
	if err == nil && len(list) >= limit {
		err = cp.ConnectionLimitError(c, limit)
	}
	return err
}

// flowApp é a aplicação da autorização, que pode ter sido apagada enquanto isso.
func (s *Service) flowApp(ctx context.Context, f *flow) (scm.Provider, scm.App, error) {
	p, app, err := s.credentials(ctx, f.app.ID)
	switch {
	case errors.Is(err, cp.ErrNotFound):
		err = fmt.Errorf("%w: a aplicação deste servidor foi apagada enquanto você autorizava; peça a quem administra para cadastrar outra", cp.ErrConflict)
	case err != nil:
		err = cp.TokenError(err)
	}
	return p, app, err
}

// request é a conta nova que a autorização descreve.
func (f *flow) request() Request {
	return Request{Provider: f.app.Provider, BaseURL: f.app.BaseURL, Name: f.req.Name, Scopes: f.req.Scopes, Default: f.req.Default, Repositories: f.req.Repositories}
}

// open guarda a autorização até ela terminar ou vencer.
func (s *Service) open(f *flow) {
	s.oauth.mu.Lock()
	var mine []*flow
	for _, o := range s.oauth.flows {
		if o.userID == f.userID {
			mine = append(mine, o)
		}
	}
	s.oauth.flows[f.id] = f
	s.oauth.mu.Unlock()
	slices.SortFunc(mine, func(a, b *flow) int { return a.expires.Compare(b.expires) })
	for len(mine) >= maxFlows {
		s.discard(mine[0].id)
		mine = mine[1:]
	}
	time.AfterFunc(flowTTL, func() { s.discard(f.id) })
}

// discard esquece a autorização e revoga o que ela recebeu e ninguém confirmou.
func (s *Service) discard(id string) {
	s.oauth.mu.Lock()
	f := s.oauth.flows[id]
	delete(s.oauth.flows, id)
	var given *authorized
	if f != nil {
		given, f.given = f.given, nil
	}
	s.oauth.mu.Unlock()
	if given != nil {
		s.revokeLater(context.Background(), cp.Connection{Username: given.username}, given.grant)
	}
}

// claim acha a autorização pelo estado e o gasta: uma segunda volta com o mesmo
// não acha nada, nem se a primeira ainda está em andamento.
func (s *Service) claim(state string) *flow {
	s.oauth.mu.Lock()
	defer s.oauth.mu.Unlock()
	sum := sha256.Sum256([]byte(state))
	for _, f := range s.oauth.flows {
		if f.state != [32]byte{} && subtle.ConstantTimeCompare(f.state[:], sum[:]) == 1 {
			f.state = [32]byte{}
			if s.oauth.Now().After(f.expires) {
				return nil
			}
			return f
		}
	}
	return nil
}

func (f *flow) belongs(user cp.User, session string) bool {
	sum := sha256.Sum256([]byte(session))
	return f.userID == user.ID && subtle.ConstantTimeCompare(f.session[:], sum[:]) == 1
}

// Answer é o que o servidor de código mandou na volta. Tudo aqui vem da URL.
type Answer struct {
	State, Code string
	// Error é o código do erro (RFC 6749, 4.1.2.1); a descrição não interessa, porque
	// qualquer um a escreve.
	Error string
}

// refusals são os códigos de erro da volta e o que houve em cada um. Só estes vão
// para o registro.
var refusals = map[string]string{
	"access_denied":             "Você não autorizou o acesso, e nada mudou.",
	"invalid_request":           appWrong,
	"invalid_scope":             appWrong,
	"unauthorized_client":       appWrong,
	"unsupported_response_type": appWrong,
	"invalid_client":            appWrong,
	"invalid_redirect_uri":      appWrong,
	"redirect_uri_mismatch":     appWrong,
	"application_suspended":     "A aplicação está suspensa no servidor de código. Peça a quem administra para reativá-la.",
	"unconfirmed_email":         unconfirmed,
	"unverified_user_email":     unconfirmed,
	"server_error":              serverWrong,
	"temporarily_unavailable":   serverWrong,
}

const (
	appWrong    = "O servidor de código recusou a aplicação cadastrada aqui, e não você. Peça a quem administra para conferir nele o endereço de retorno e as permissões dela."
	serverWrong = "O servidor de código falhou e não concluiu a autorização. Tente de novo daqui a pouco."
	unconfirmed = "O servidor de código pede que você confirme o seu e-mail nele antes de autorizar."
	noCode      = "O servidor de código não concluiu a autorização, e nada mudou. Tente de novo; se continuar, fale com quem administra."
)

// refusal explica a volta sem código.
func (s *Service) refusal(f *flow, code string) Authorization {
	message, known := refusals[code]
	if !known {
		code, message = "desconhecido", noCode
	}
	s.log.Warn("o servidor de código não concluiu uma autorização", "aplicacao", f.app.ID, "codigo", code)
	return Authorization{State: AuthorizationFailed, Message: message}
}

// Return termina a autorização com o que o servidor mandou na volta e devolve o
// id dela, com que a tela lê o resultado.
func (s *Service) Return(ctx context.Context, user cp.User, session string, answer Answer) (string, error) {
	f := s.claim(answer.State)
	if f == nil {
		return "", ErrAuthorizationExpired
	}
	if !f.belongs(user, session) {
		s.discard(f.id)
		return "", ErrAuthorizationOther
	}
	if answer.Code == "" {
		s.settle(f, nil, s.refusal(f, answer.Error))
		return f.id, nil
	}
	s.finishing(ctx, func(ctx context.Context) {
		given, err := s.exchange(ctx, f, answer.Code)
		if err != nil {
			s.log.WarnContext(ctx, "autorização de conta de código não concluída", "aplicacao", f.app.ID, "erro", err)
			s.settle(f, nil, Authorization{State: AuthorizationFailed, Message: err.Error()})
			return
		}
		s.complete(ctx, user, f, given, false)
	})
	return f.id, nil
}

// finishing faz e espera o que não pode parar no meio, nem se a página se fechar
// ou a plataforma parar de atender (ver Close).
func (s *Service) finishing(ctx context.Context, do func(context.Context)) {
	done := make(chan struct{})
	s.oauth.work.Go(func() {
		defer close(done)
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), exchangeLimit)
		defer cancel()
		do(ctx)
	})
	<-done
}

// exchange troca o código e confere de quem é a conta.
func (s *Service) exchange(ctx context.Context, f *flow, code string) (*authorized, error) {
	p, app, err := s.flowApp(ctx, f)
	if err != nil {
		return nil, err
	}
	got, err := p.OAuth.Exchange(ctx, app, code, f.verifier)
	grant := s.granted(f.app.ID, got)
	if err != nil {
		s.revokeLater(ctx, cp.Connection{}, grant) // só há o que revogar se os tokens não vencem
		return nil, fmt.Errorf("o %s não concluiu a autorização: %w", p.Name, err)
	}
	username, err := p.Client.CurrentUser(ctx, app.BaseURL, got.Access)
	if err != nil {
		s.revokeLater(ctx, cp.Connection{}, grant)
		return nil, rejected(p, err)
	}
	return &authorized{grant: grant, base: app.BaseURL, username: username, appID: grant.AppID}, nil
}

// complete grava a conta. Se ela passaria a ser de outro usuário, a autorização
// espera a confirmação; se não deu certo, é revogada.
func (s *Service) complete(ctx context.Context, user cp.User, f *flow, given *authorized, confirm bool) {
	c, err := s.apply(ctx, user, f, given, confirm)
	switch {
	case errors.Is(err, ErrIdentityChange):
		s.settle(f, given, Authorization{State: AuthorizationConfirm, Message: err.Error()})
	case err != nil:
		s.revokeLater(ctx, cp.Connection{Username: given.username}, given.grant)
		s.settle(f, nil, Authorization{State: AuthorizationFailed, Message: err.Error()})
	default:
		s.settle(f, nil, Authorization{State: AuthorizationConnected, Connection: &c})
	}
}

func (s *Service) apply(ctx context.Context, user cp.User, f *flow, given *authorized, confirm bool) (cp.Connection, error) {
	if f.req.ConnectionID != "" {
		return s.update(ctx, user, f.req.ConnectionID, Patch{Confirm: confirm}, given)
	}
	c, limit, err := s.draft(ctx, user, f.request())
	if err != nil {
		return cp.Connection{}, err
	}
	given.fill(&c)
	return s.create(ctx, user, c, limit, given.credential(), f.request())
}

// settle guarda o resultado. Se a autorização foi descartada enquanto isso, o que
// esperava confirmação é revogado.
func (s *Service) settle(f *flow, given *authorized, result Authorization) {
	s.oauth.mu.Lock()
	_, open := s.oauth.flows[f.id]
	f.given, f.result = given, result
	s.oauth.mu.Unlock()
	if !open && given != nil {
		s.revokeLater(context.Background(), cp.Connection{Username: given.username}, given.grant)
	}
}

// own acha a autorização da pessoa nesta sessão.
func (s *Service) own(user cp.User, session, id string) (*flow, Authorization, error) {
	s.oauth.mu.Lock()
	defer s.oauth.mu.Unlock()
	f := s.oauth.flows[id]
	if f == nil || !f.belongs(user, session) || s.oauth.Now().After(f.expires) {
		return nil, Authorization{}, ErrAuthorizationExpired
	}
	return f, f.result, nil
}

// Authorization diz como a autorização terminou.
func (s *Service) Authorization(user cp.User, session, id string) (Authorization, error) {
	_, result, err := s.own(user, session, id)
	return result, err
}

// ConfirmAuthorization aceita que a conta passe a ser do usuário que autorizou.
func (s *Service) ConfirmAuthorization(ctx context.Context, user cp.User, session, id string) (Authorization, error) {
	f, _, err := s.own(user, session, id)
	if err != nil {
		return Authorization{}, err
	}
	s.oauth.mu.Lock()
	given := f.given
	f.given = nil // duas confirmações ao mesmo tempo: só a primeira grava
	s.oauth.mu.Unlock()
	if given == nil {
		return Authorization{}, fmt.Errorf("%w: esta autorização não espera confirmação", cp.ErrConflict)
	}
	s.finishing(ctx, func(ctx context.Context) { s.complete(ctx, user, f, given, true) })
	return s.Authorization(user, session, id)
}

// CancelAuthorization desiste da autorização e a revoga no servidor.
func (s *Service) CancelAuthorization(user cp.User, session, id string) error {
	if _, _, err := s.own(user, session, id); err != nil {
		return err
	}
	s.discard(id)
	return nil
}
