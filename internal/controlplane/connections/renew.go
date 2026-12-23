package connections

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/scm"
)

const (
	// renewMargin é a folga antes de o acesso vencer; num acesso curto, um quarto dele.
	renewMargin = 10 * time.Minute
	// renewLimit é quanto uma renovação dura, com as gravações no cofre.
	renewLimit = 45 * time.Second
	// renewPause é quanto se espera depois de uma falha passageira: um clone faz
	// vários pedidos, e nenhum deve esperar de novo por um servidor fora do ar.
	renewPause = 15 * time.Second
	// saveGap é o intervalo entre as tentativas de gravar um acesso já renovado.
	saveGap = 5 * time.Second
)

// OAuthDeps é o que a plataforma empresta às contas conectadas por aplicação.
type OAuthDeps struct {
	// Callback é o endereço fixo para onde os servidores devolvem a pessoa.
	Callback string
	// Rotations leva o token recém-trocado a quem ainda usa o anterior.
	Rotations *scm.Rotations
	// Notify avisa a pessoa fora da plataforma.
	Notify func(userID, text string)
	Now    func() time.Time
}

// oauth é o estado das autorizações, todo em memória: o control plane roda com
// uma réplica só. O que não pode se perder vai para o cofre.
type oauth struct {
	OAuthDeps
	mu    sync.Mutex
	flows map[string]*flow
	// unsaved são os acessos renovados que o cofre ainda não aceitou. O anterior já
	// não vale: eles são a única cópia.
	unsaved map[string]cp.CodeGrant
	paused  map[string]pause
	work    sync.WaitGroup
	closing chan struct{}
}

type pause struct {
	until time.Time
	err   error
}

func newOAuth() *oauth {
	return &oauth{
		OAuthDeps: OAuthDeps{Rotations: scm.NewRotations(), Notify: func(string, string) {}, Now: time.Now},
		flows:     map[string]*flow{}, unsaved: map[string]cp.CodeGrant{}, paused: map[string]pause{}, closing: make(chan struct{}),
	}
}

// UseOAuth liga as aplicações dos servidores de código, antes de a plataforma atender.
func (s *Service) UseOAuth(deps OAuthDeps) { s.oauth.OAuthDeps = deps }

// CallbackURL é o endereço de retorno a cadastrar na aplicação.
func (s *Service) CallbackURL() string { return s.oauth.Callback }

// Close espera as renovações em andamento e tenta pela última vez gravar o que o
// cofre não aceitou. Só depois de a plataforma parar de atender.
func (s *Service) Close() {
	close(s.oauth.closing)
	s.oauth.work.Wait()
}

// credential é o que dá acesso à conta: um token pessoal ou uma autorização.
type credential struct {
	token string
	grant *cp.CodeGrant
}

func (c credential) empty() bool { return c.token == "" && c.grant == nil }

// how diz, na auditoria, de onde veio a credencial.
func (c credential) how() string {
	if c.grant != nil {
		return ", pela aplicação do servidor"
	}
	return ""
}

// keep grava a credencial no cofre.
func (s *Service) keep(ctx context.Context, c cp.Connection, cred credential) error {
	if cred.grant != nil {
		return s.vault.SetConnectionGrant(ctx, c, *cred.grant)
	}
	return s.vault.SetConnectionToken(ctx, c, cred.token)
}

// lockGrant deixa uma operação por vez mexer na credencial da conta. Quem também
// precisa da trava do titular a pega antes.
func (s *Service) lockGrant(id string) (unlock func()) { return s.lock("credencial:" + id) }

// forget esquece o que a memória tem da credencial, que foi trocada ou apagada.
// Quem chama tem a trava dela.
func (s *Service) forget(id string) {
	s.oauth.mu.Lock()
	defer s.oauth.mu.Unlock()
	delete(s.oauth.unsaved, id)
	delete(s.oauth.paused, id)
}

// grant são os tokens da conta: os da memória, se o cofre ainda não os tem.
func (s *Service) grant(ctx context.Context, c cp.Connection) (cp.CodeGrant, error) {
	s.oauth.mu.Lock()
	g, ok := s.oauth.unsaved[c.ID]
	s.oauth.mu.Unlock()
	if ok && g.AppID == c.AppID {
		return g, nil
	}
	return s.vault.ConnectionGrant(ctx, c)
}

// ConnectionToken é o token da conta, renovado antes se está para vencer. É por
// aqui que tudo que usa uma conta passa (ver cp.ConnectionTokens).
func (s *Service) ConnectionToken(ctx context.Context, c cp.Connection) (string, error) {
	if c.Auth != cp.AuthOAuth {
		return s.vault.ConnectionToken(ctx, c)
	}
	if c.Reconnect != "" {
		return "", cp.ReconnectNeeded(c)
	}
	g, err := s.grant(ctx, c)
	if err != nil || g.Access == "" || s.oauth.Now().Before(g.RenewAt) {
		return g.Access, err
	}
	type result struct {
		token string
		err   error
	}
	done := make(chan result, 1)
	// Quem pediu pode desistir; a renovação, não: o token gasto precisa ser gravado.
	s.oauth.work.Go(func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), renewLimit)
		defer cancel()
		token, err := s.renew(ctx, c.ID)
		done <- result{token, err}
	})
	select {
	case r := <-done:
		return r.token, r.err
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

// renew troca os tokens da conta. Uma renovação por conta de cada vez: a segunda
// espera e encontra o acesso novo.
func (s *Service) renew(ctx context.Context, id string) (string, error) {
	defer s.lockGrant(id)()
	c, err := s.store.GetConnection(ctx, id)
	if err != nil {
		return "", err
	}
	if c.Auth != cp.AuthOAuth {
		return s.vault.ConnectionToken(ctx, c)
	}
	if c.Reconnect != "" {
		return "", cp.ReconnectNeeded(c)
	}
	g, err := s.grant(ctx, c)
	if err != nil || g.Access == "" || s.oauth.Now().Before(g.RenewAt) {
		return g.Access, err
	}
	if err := s.pausedBy(id); err != nil {
		return s.meanwhile(g, err)
	}
	p, app, err := s.credentials(ctx, c.AppID)
	if errors.Is(err, cp.ErrNotFound) {
		return "", s.disconnected(ctx, c, cp.ReconnectAppGone)
	}
	if err != nil {
		return s.later(id, g, err)
	}
	// Antes de gastar o token, a prova de que o cofre grava: é o que mais reduz a
	// chance de receber os novos e não ter onde guardá-los.
	if err := s.vault.SetConnectionGrant(ctx, c, g); err != nil {
		return s.later(id, g, err)
	}
	got, err := p.OAuth.Renew(ctx, app, g.Refresh)
	switch {
	case errors.Is(err, scm.ErrGrantRefused):
		return "", s.disconnected(ctx, c, cp.ReconnectRefused)
	case errors.Is(err, scm.ErrNoExpiry):
		// A aplicação mudou, e o acesso que voltou não venceria nunca.
		s.revokeLater(ctx, c, s.granted(c.AppID, got))
		return "", s.disconnected(ctx, c, cp.ReconnectRefused)
	case err != nil:
		return s.later(id, g, &cp.RenewError{Server: p.Name, Err: err})
	}
	next := s.granted(c.AppID, got)
	s.oauth.Rotations.Replaced(g.Access, next.Access)
	s.adopt(ctx, c, next)
	return next.Access, nil
}

// granted traduz a resposta do servidor, com a hora de renovar.
func (s *Service) granted(appID string, g scm.Grant) cp.CodeGrant {
	expires := s.oauth.Now().Add(g.ExpiresIn)
	return cp.CodeGrant{AppID: appID, Access: g.Access, Refresh: g.Refresh, ExpiresAt: expires, RenewAt: expires.Add(-min(renewMargin, g.ExpiresIn/4))}
}

func (s *Service) pausedBy(id string) error {
	s.oauth.mu.Lock()
	defer s.oauth.mu.Unlock()
	if p := s.oauth.paused[id]; s.oauth.Now().Before(p.until) {
		return p.err
	}
	return nil
}

// later adia a renovação que falhou sem culpa da conta.
func (s *Service) later(id string, g cp.CodeGrant, err error) (string, error) {
	s.log.Warn("acesso da conta de código não renovado; a próxima chamada tenta de novo", "conexao", id, "erro", err)
	s.oauth.mu.Lock()
	s.oauth.paused[id] = pause{s.oauth.Now().Add(renewPause), err}
	s.oauth.mu.Unlock()
	return s.meanwhile(g, err)
}

// meanwhile segue com o acesso atual enquanto ele vale.
func (s *Service) meanwhile(g cp.CodeGrant, err error) (string, error) {
	if s.oauth.Now().Before(g.ExpiresAt) {
		return g.Access, nil
	}
	return "", err
}

// adopt grava os tokens novos. Se o cofre não aceitar, eles ficam na memória, de
// onde a conta segue, e a gravação é tentada até dar certo.
func (s *Service) adopt(ctx context.Context, c cp.Connection, g cp.CodeGrant) {
	s.oauth.mu.Lock()
	s.oauth.unsaved[c.ID] = g
	delete(s.oauth.paused, c.ID)
	s.oauth.mu.Unlock()
	if s.saved(ctx, c, g) {
		return
	}
	s.oauth.work.Go(func() {
		for {
			last := false
			select {
			case <-time.After(saveGap):
			case <-s.oauth.closing:
				last = true
			}
			if s.saveAgain(c, g) {
				return
			}
			if last {
				s.log.Error("a plataforma parou sem gravar o acesso renovado; a conta vai pedir para conectar de novo", "conexao", c.ID)
				return
			}
		}
	})
}

// saved grava e tira da memória.
func (s *Service) saved(ctx context.Context, c cp.Connection, g cp.CodeGrant) bool {
	if err := s.vault.SetConnectionGrant(ctx, c, g); err != nil {
		s.log.ErrorContext(ctx, "o cofre não gravou o acesso renovado; tentando de novo", "conexao", c.ID, "erro", err)
		return false
	}
	s.oauth.mu.Lock()
	defer s.oauth.mu.Unlock()
	delete(s.oauth.unsaved, c.ID)
	return true
}

// saveAgain diz se não há mais o que gravar: deu certo, ou a credencial é outra.
func (s *Service) saveAgain(c cp.Connection, g cp.CodeGrant) bool {
	defer s.lockGrant(c.ID)()
	s.oauth.mu.Lock()
	now, ok := s.oauth.unsaved[c.ID]
	s.oauth.mu.Unlock()
	if !ok || now != g {
		return true
	}
	ctx, cancel := context.WithTimeout(context.Background(), saveGap)
	defer cancel()
	return s.saved(ctx, c, g)
}

// disconnected marca a conta que não volta sozinha e avisa o dono, uma vez.
func (s *Service) disconnected(ctx context.Context, c cp.Connection, reason string) error {
	c.Reconnect = reason
	changed, err := s.store.SetReconnect(ctx, c.ID, c.AppID, reason)
	if err != nil {
		s.log.ErrorContext(ctx, "a conta que precisa ser conectada de novo não foi marcada", "conexao", c.ID, "erro", err)
	}
	if changed {
		s.log.WarnContext(ctx, "conta de código precisa ser conectada de novo", "conexao", c.ID, "motivo", reason)
		s.tellReconnect(c.OwnerID, c.BaseURL)
	}
	return cp.ReconnectNeeded(c)
}

func (s *Service) tellReconnect(ownerID, base string) {
	s.oauth.Notify(ownerID, "A sua conta de código em "+scm.Host(base)+" precisa ser conectada de novo. Até lá, as sandboxes e os gatilhos que a usam não alcançam o git. Abra Configurações → Contas de código.")
}

// credentials são o servidor e o segredo de uma aplicação; ErrNotFound se ela
// não existe mais.
func (s *Service) credentials(ctx context.Context, appID string) (scm.Provider, scm.App, error) {
	apps, err := s.store.CodeApps(ctx)
	if err != nil {
		return scm.Provider{}, scm.App{}, err
	}
	i := slices.IndexFunc(apps, func(a cp.CodeApp) bool { return a.ID == appID })
	if i < 0 {
		return scm.Provider{}, scm.App{}, cp.ErrNotFound
	}
	a := apps[i]
	p, ok := s.scm.ByID(a.Provider)
	if !ok || p.OAuth == nil {
		return scm.Provider{}, scm.App{}, errors.New("a instalação não conhece mais o servidor " + a.Provider)
	}
	secret, err := s.vault.CodeAppSecret(ctx, appID)
	if err == nil && secret == "" {
		err = &cp.RenewError{Server: p.Name, Err: scm.ErrAppRefused}
	}
	return p, scm.App{BaseURL: a.BaseURL, ClientID: a.ClientID, Secret: secret, Callback: s.oauth.Callback}, err
}
