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

// authorized é o que o servidor devolveu depois de a pessoa autorizar.
type authorized struct {
	grant          cp.CodeGrant
	base, username string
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
		c, _, err := s.draft(ctx, user, f.request())
		if err == nil {
			_, err = s.name(ctx, c, req.Name)
		}
		if err != nil {
			return Started{}, err
		}
	}
	p, app, err := s.credentials(ctx, f.app.ID)
	if err != nil {
		return Started{}, cp.TokenError(err)
	}
	state := ids.Hex(32)
	f.state = sha256.Sum256([]byte(state))
	s.open(f)
	return Started{URL: p.OAuth.AuthorizeURL(app, state, scm.Challenge(f.verifier))}, nil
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

// Return termina a autorização com o que o servidor mandou na volta e devolve o
// id dela, com que a tela lê o resultado. code vazio é a recusa da pessoa.
func (s *Service) Return(ctx context.Context, user cp.User, session, state, code string) (string, error) {
	f := s.claim(state)
	if f == nil {
		return "", ErrAuthorizationExpired
	}
	if !f.belongs(user, session) {
		s.discard(f.id)
		return "", ErrAuthorizationOther
	}
	if code == "" {
		s.settle(f, nil, Authorization{State: AuthorizationFailed, Message: "Você não autorizou o acesso, e nada mudou."})
		return f.id, nil
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), exchangeLimit)
	defer cancel()
	given, err := s.exchange(ctx, f, code)
	if err != nil {
		s.log.WarnContext(ctx, "autorização de conta de código não concluída", "aplicacao", f.app.ID, "erro", err)
		s.settle(f, nil, Authorization{State: AuthorizationFailed, Message: err.Error()})
		return f.id, nil
	}
	s.complete(ctx, user, f, given, false)
	return f.id, nil
}

// exchange troca o código e confere de quem é a conta.
func (s *Service) exchange(ctx context.Context, f *flow, code string) (*authorized, error) {
	p, app, err := s.credentials(ctx, f.app.ID)
	if err != nil {
		return nil, cp.TokenError(err)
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
		return nil, &RejectedError{p, err}
	}
	return &authorized{grant, app.BaseURL, username}, nil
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
	c.Username, c.Auth, c.AppID = given.username, cp.AuthOAuth, given.grant.AppID
	return s.create(ctx, user, c, limit, credential{grant: &given.grant}, f.request())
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
	s.complete(context.WithoutCancel(ctx), user, f, given, true)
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
