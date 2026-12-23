package connections

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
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
	// forceGap é quanto se espera para renovar de novo uma conta por causa de um 401:
	// o servidor que recusa até o acesso novo não é por falta de renovar.
	forceGap = 10 * time.Minute
	// holdFor é por quanto tempo se sabe de que conta era um acesso já lido: o que
	// dura o trabalho mais longo que o leu.
	holdFor = 24 * time.Hour
	// saveGap é o intervalo entre as tentativas de gravar um acesso já renovado.
	saveGap = 5 * time.Second
)

// OAuthDeps é o que a plataforma empresta às contas conectadas por aplicação.
type OAuthDeps struct {
	// Callback é o endereço fixo para onde os servidores devolvem a pessoa.
	Callback string
	// Rotations pergunta às contas pelo token que o servidor recusou.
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
	unsaved map[string]unsaved
	paused  map[string]pause
	// forced é quando um 401 fez renovar cada conta pela última vez.
	forced map[string]time.Time
	// held diz de que conta é cada acesso lido, pelo hash dele.
	held      map[[32]byte]holding
	work      work
	closing   chan struct{}
	closeOnce sync.Once
}

// work é o que está em andamento. Ao contrário de um sync.WaitGroup, algo pode
// começar enquanto se espera: a automação ainda renova contas quando a plataforma para.
type work struct {
	mu      sync.Mutex
	running int
	idle    chan struct{}
}

func (w *work) Go(do func()) {
	w.mu.Lock()
	if w.running == 0 {
		w.idle = make(chan struct{})
	}
	w.running++
	w.mu.Unlock()
	go func() {
		defer func() {
			w.mu.Lock()
			defer w.mu.Unlock()
			if w.running--; w.running == 0 {
				close(w.idle)
			}
		}()
		do()
	}()
}

// Wait espera até um momento sem nada em andamento.
func (w *work) Wait() {
	w.mu.Lock()
	idle := w.idle
	w.mu.Unlock()
	if idle != nil {
		<-idle
	}
}

// identity é a quem um acesso pertence: ele só serve a este usuário neste servidor.
type identity struct{ base, username string }

func identityOf(c cp.Connection) identity { return identity{c.BaseURL, strings.ToLower(c.Username)} }

type unsaved struct {
	cp.CodeGrant
	of identity
}

type holding struct {
	id    string
	of    identity
	until time.Time
	// use é para que era o token de uma conta por App instalado; nil nas outras.
	use *tokenUse
}

type pause struct {
	until time.Time
	err   error
}

func newOAuth() *oauth {
	return &oauth{
		OAuthDeps: OAuthDeps{Rotations: scm.NewRotations(), Notify: func(string, string) {}, Now: time.Now},
		flows:     map[string]*flow{}, unsaved: map[string]unsaved{}, paused: map[string]pause{},
		forced: map[string]time.Time{}, held: map[[32]byte]holding{}, closing: make(chan struct{}),
	}
}

// UseOAuth liga as aplicações dos servidores de código, antes de a plataforma atender.
func (s *Service) UseOAuth(deps OAuthDeps) {
	s.oauth.OAuthDeps = deps
	deps.Rotations.Use(s.afterRefusal)
}

// CallbackURL é o endereço de retorno a cadastrar na aplicação.
func (s *Service) CallbackURL() string { return s.oauth.Callback }

// Close espera as autorizações e renovações em andamento e tenta pela última vez
// gravar o que o cofre não aceitou. Só depois de a plataforma parar de atender.
// Pode ser chamado de novo, para o que começou depois.
func (s *Service) Close() {
	s.oauth.closeOnce.Do(func() { close(s.oauth.closing) })
	s.oauth.work.Wait()
}

// credential é o que dá acesso à conta: um token pessoal, uma autorização ou a
// instalação de um App, que não tem segredo a guardar.
type credential struct {
	token        string
	grant        *cp.CodeGrant
	installation int64
}

func (c credential) empty() bool { return c.token == "" && c.grant == nil && c.installation == 0 }

// how diz, na auditoria, de onde veio a credencial.
func (c credential) how() string {
	if c.grant != nil {
		return ", pela aplicação do servidor"
	}
	if c.installation != 0 {
		return fmt.Sprintf(", pela instalação %d do App", c.installation)
	}
	return ""
}

// keep grava a credencial no cofre.
func (s *Service) keep(ctx context.Context, c cp.Connection, cred credential) error {
	if cred.grant != nil {
		return s.vault.SetConnectionGrant(ctx, c, *cred.grant)
	}
	if cred.installation != 0 { // o token que ela usava antes não fica para trás
		return s.vault.DeleteConnectionToken(ctx, c.ID)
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
	delete(s.oauth.forced, id)
}

// grant são os tokens da conta: os da memória, se o cofre ainda não os tem.
func (s *Service) grant(ctx context.Context, c cp.Connection) (cp.CodeGrant, error) {
	s.oauth.mu.Lock()
	g, ok := s.oauth.unsaved[c.ID]
	s.oauth.mu.Unlock()
	if ok && g.AppID == c.AppID && g.of == identityOf(c) {
		return g.CodeGrant, nil
	}
	return s.vault.ConnectionGrant(ctx, c)
}

// ConnectionToken é o token da conta, renovado antes se está para vencer. É por
// aqui que tudo que usa uma conta passa (ver cp.ConnectionTokens).
func (s *Service) ConnectionToken(ctx context.Context, c cp.Connection) (string, error) {
	switch c.Auth {
	case cp.AuthInstallation:
		return s.reference(c)
	case cp.AuthOAuth:
	default:
		return s.vault.ConnectionToken(ctx, c)
	}
	if c.Reconnect != "" {
		return "", cp.ReconnectNeeded(c)
	}
	g, err := s.grant(ctx, c)
	if err != nil || g.Access == "" {
		return "", err
	}
	s.hold(c, g.Access, nil)
	if s.oauth.Now().Before(g.RenewAt) {
		return g.Access, nil
	}
	return detached(ctx, s, func(ctx context.Context) (string, error) { return s.renew(ctx, holding{id: c.ID}, "") })
}

// hold lembra de que conta é o acesso que alguém vai usar.
func (s *Service) hold(c cp.Connection, access string, use *tokenUse) {
	now := s.oauth.Now()
	s.oauth.mu.Lock()
	defer s.oauth.mu.Unlock()
	maps.DeleteFunc(s.oauth.held, func(_ [32]byte, h holding) bool { return now.After(h.until) })
	s.oauth.held[sha256.Sum256([]byte(access))] = holding{c.ID, identityOf(c), now.Add(holdFor), use}
}

// detached faz o que vai até o fim mesmo que quem pediu desista: o token gasto numa
// renovação precisa ser gravado, e a desistência de um não é uma falha da conta.
func detached[T any](ctx context.Context, s *Service, do func(context.Context) (T, error)) (T, error) {
	type result struct {
		value T
		err   error
	}
	done := make(chan result, 1)
	s.oauth.work.Go(func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), renewLimit)
		defer cancel()
		value, err := do(ctx)
		done <- result{value, err}
	})
	select {
	case r := <-done:
		return r.value, r.err
	case <-ctx.Done():
		var none T
		return none, ctx.Err()
	}
}

// afterRefusal é o scm.Renewer: acha a conta do acesso que o servidor recusou e o
// que vale agora no lugar dele. Se ele ainda era o da conta, renova. Uma falha que
// passa não diz nada: quem pediu fica com o 401.
func (s *Service) afterRefusal(ctx context.Context, refused string) (string, error) {
	s.oauth.mu.Lock()
	h, ok := s.oauth.held[sha256.Sum256([]byte(refused))]
	s.oauth.mu.Unlock()
	if !ok {
		return "", nil
	}
	token, err := detached(ctx, s, func(ctx context.Context) (string, error) {
		if h.use != nil {
			return s.mintAgain(ctx, h, refused)
		}
		return s.renew(ctx, h, refused)
	})
	var missing *cp.AccountMissingError
	switch {
	case errors.As(err, &missing):
		return "", err
	case err != nil || token == refused:
		return "", nil //nolint:nilerr // passageira, e já está no registro
	}
	return token, nil
}

// forcedNow marca que um 401 vai fazer renovar a conta, e diz se pode: uma vez a cada forceGap.
func (s *Service) forcedNow(id string) bool {
	now := s.oauth.Now()
	s.oauth.mu.Lock()
	defer s.oauth.mu.Unlock()
	if last, ok := s.oauth.forced[id]; ok && now.Before(last.Add(forceGap)) {
		return false
	}
	s.oauth.forced[id] = now
	return true
}

// renew troca os tokens da conta. Uma renovação por conta de cada vez: a segunda
// espera e encontra o acesso novo. Com refused, o acesso que o servidor recusou,
// renova antes da hora se ele ainda é o da conta, e só devolve o do mesmo usuário.
func (s *Service) renew(ctx context.Context, h holding, refused string) (string, error) {
	id := h.id
	defer s.lockGrant(id)()
	c, err := s.store.GetConnection(ctx, id)
	if err != nil {
		return "", err
	}
	if refused != "" && (c.Auth != cp.AuthOAuth || h.of != identityOf(c)) {
		return "", nil
	}
	if c.Auth != cp.AuthOAuth {
		return s.vault.ConnectionToken(ctx, c)
	}
	if c.Reconnect != "" {
		return "", cp.ReconnectNeeded(c)
	}
	g, err := s.grant(ctx, c)
	if err != nil || g.Access == "" {
		return "", err
	}
	if g.Access != refused && s.oauth.Now().Before(g.RenewAt) {
		s.hold(c, g.Access, nil)
		return g.Access, nil
	}
	if err := s.pausedBy(id); err != nil {
		return s.meanwhile(g, err)
	}
	if g.Access == refused && !s.forcedNow(id) {
		return "", nil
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
	s.hold(c, next.Access, nil)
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
	delete(s.oauth.forced, id) // esta não chegou a renovar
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
	s.oauth.unsaved[c.ID] = unsaved{g, identityOf(c)}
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
	if !ok || now.CodeGrant != g {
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
		s.dropTokens(ctx, c)
		s.tellReconnect(ctx, c)
	}
	return cp.ReconnectNeeded(c)
}

// tellReconnect avisa quem pode pôr a conta para funcionar: o dono ou, na de um time, quem
// o mantém.
func (s *Service) tellReconnect(ctx context.Context, c cp.Connection) {
	if c.TeamID != "" {
		members, err := s.store.ListMembers(ctx, c.TeamID)
		if err != nil {
			s.log.ErrorContext(ctx, "quem mantém o time não foi avisado da conta parada", "conexao", c.ID, "erro", err)
		}
		for _, m := range members {
			if m.Role == cp.TeamMaintainer {
				s.oauth.Notify(m.UserID, "A conta do time em "+scm.Host(c.BaseURL)+" parou: "+cp.StoppedInstallation(c.Reconnect)+". Até alguém a retomar, as sandboxes e os gatilhos que a usam não alcançam o git. Abra Configurações → Times.")
			}
		}
		return
	}
	s.oauth.Notify(c.OwnerID, "A sua conta de código em "+scm.Host(c.BaseURL)+" precisa ser conectada de novo. Até lá, as sandboxes e os gatilhos que a usam não alcançam o git. Abra Configurações → Contas de código.")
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
