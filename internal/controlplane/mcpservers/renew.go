package mcpservers

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/mcpauth"
)

const (
	// renewMargin é a folga antes de o acesso vencer; num acesso curto, um quarto dele.
	renewMargin = 5 * time.Minute
	// renewLimit é quanto uma renovação dura, com as gravações no cofre.
	renewLimit = 25 * time.Second
	// saveLimit é a última tentativa de gravar, ao parar.
	saveLimit = 10 * time.Second
	// renewPause é quanto se espera depois de uma falha passageira.
	renewPause = 15 * time.Second
	// clientPause é a mesma espera quando só quem cuida do servidor resolve.
	clientPause = 5 * time.Minute
	// revokeWait é quanto parar a plataforma espera as revogações em andamento.
	revokeWait = 10 * time.Second
	// forceGap é quanto se espera para renovar de novo por causa de um 401: quem recusa até o
	// acesso novo não é por falta de renovar.
	forceGap = 10 * time.Minute
)

type unsaved struct {
	login cp.MCPLogin
	grant cp.MCPGrant
}

// clear esquece o que a memória tem de uma conexão trocada ou desfeita.
func (l *logins) clear(id string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.unsaved, id)
	delete(l.paused, id)
	delete(l.forced, id)
}

// granted põe as horas no que o servidor deu.
func (s *Service) granted(t mcpauth.Tokens) cp.MCPGrant {
	g := cp.MCPGrant{Access: t.Access, Refresh: t.Refresh}
	if t.Life > 0 {
		g.ExpiresAt = s.logins.Now().Add(t.Life).UTC()
		g.RenewAt = g.ExpiresAt.Add(-min(renewMargin, t.Life/4))
	}
	return g
}

// endOf é quando o acesso acaba para a pessoa: só se não há como renová-lo.
func endOf(g cp.MCPGrant) *time.Time {
	if g.Refresh != "" || g.ExpiresAt.IsZero() {
		return nil
	}
	return &g.ExpiresAt
}

// loginFor diz com que login a sandbox usa o servidor ou, em held, por que com nenhum. Ele é
// sempre o do dono dela.
func (s *Service) loginFor(ctx context.Context, sb cp.Sandbox, session string, srv cp.MCPServer) (l cp.MCPLogin, held, err error) {
	if s.sandboxes.Lent(ctx, sb) {
		return l, holdLent, nil
	}
	l, err = s.store.GetMCPLogin(ctx, srv.ID, sb.OwnerID)
	if errors.Is(err, cp.ErrNotFound) || err == nil && !l.Serves(srv) {
		return l, holdNone, nil
	}
	if err != nil {
		return l, nil, err
	}
	if s.sandboxes.Unattended(ctx, sb, session) {
		// A mesma regra das variáveis da pessoa (ADR 0049).
		policy, err := s.sandboxes.PolicyFor(ctx, sb.TeamID)
		if err != nil {
			return l, nil, err
		}
		if !l.Unattended || !policy.Sandbox.TaskVariables.Value {
			return l, holdTasks, nil
		}
	}
	if l.Reconnect != "" {
		return l, holdAgain, nil
	}
	return l, nil, nil // se só venceu, access descobre e avisa a pessoa
}

// ownToken é o token da pessoa para o teste dela; vazio se ela não está conectada.
func (s *Service) ownToken(ctx context.Context, user cp.User, srv cp.MCPServer) (cp.MCPLogin, string, error) {
	l, err := s.store.GetMCPLogin(ctx, srv.ID, user.ID)
	if errors.Is(err, cp.ErrNotFound) || err == nil && (!l.Serves(srv) || s.viewOf(l).State != LoginConnected) {
		return l, "", nil
	}
	if err != nil {
		return l, "", err
	}
	token, err := s.access(ctx, srv, l, "")
	var held hold
	if errors.As(err, &held) {
		return l, "", nil
	}
	return l, token, err
}

// grant são os tokens da conexão: os da memória, se o cofre ainda não os tem.
func (s *Service) grant(ctx context.Context, l cp.MCPLogin) (cp.MCPGrant, error) {
	s.logins.mu.Lock()
	u, ok := s.logins.unsaved[l.ID]
	s.logins.mu.Unlock()
	if ok {
		return u.grant, nil
	}
	return s.vault.MCPGrant(ctx, l)
}

func (s *Service) fresh(g cp.MCPGrant, refused string) bool {
	return g.Access != "" && g.Access != refused && (g.RenewAt.IsZero() || s.logins.Now().Before(g.RenewAt))
}

// access é o acesso da pessoa, renovado antes se está para vencer. Com refused, o que o servidor
// MCP não aceitou, renova se ele ainda é o da conexão. A renovação vai até o fim mesmo que quem
// pediu desista: o token de renovação costuma valer uma vez, e o novo precisa ser gravado.
func (s *Service) access(ctx context.Context, srv cp.MCPServer, l cp.MCPLogin, refused string) (string, error) {
	g, err := s.grant(ctx, l)
	if err != nil {
		return "", s.vaultDown(ctx, srv, err)
	}
	if s.fresh(g, refused) {
		return g.Access, nil
	}
	type result struct {
		token string
		err   error
	}
	done := make(chan result, 1)
	s.logins.work.GoFrom(ctx, renewLimit, func(ctx context.Context) {
		token, err := s.renew(ctx, srv, l.UserID, refused)
		done <- result{token, err}
	})
	select {
	case r := <-done:
		return r.token, r.err
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

// renew troca os tokens. Uma renovação por conexão de cada vez: a segunda espera e encontra o
// acesso novo.
func (s *Service) renew(ctx context.Context, srv cp.MCPServer, userID, refused string) (string, error) {
	defer s.lock(loginKey(srv.ID, userID))()
	l, err := s.store.GetMCPLogin(ctx, srv.ID, userID)
	if errors.Is(err, cp.ErrNotFound) || err == nil && !l.Serves(srv) {
		return "", holdNone
	}
	if err != nil {
		return "", err
	}
	if l.Reconnect != "" {
		return "", holdAgain
	}
	g, err := s.grant(ctx, l)
	if err != nil {
		return "", s.vaultDown(ctx, srv, err)
	}
	if s.fresh(g, refused) {
		return g.Access, nil
	}
	now := s.logins.Now()
	if g.Refresh == "" {
		if g.Access != "" && g.Access != refused && now.Before(g.ExpiresAt) {
			return g.Access, nil // vale até o fim, sem folga
		}
		return "", s.stop(ctx, srv, l, cp.MCPLoginExpired)
	}
	if wait := s.logins.wait(l.ID, refused != "" && g.Access == refused, now); wait {
		return meanwhile(srv, g, refused, now)
	}
	app, err := s.vault.MCPApp(ctx, srv)
	if err != nil {
		return s.later(ctx, srv, l, g, refused, err)
	}
	if app.ID != g.ClientID || app.Issuer != l.Issuer {
		return "", s.stop(ctx, srv, l, cp.MCPLoginClient)
	}
	// Antes de gastar o token, a prova de que o cofre grava.
	if err := s.vault.SetMCPGrant(ctx, l, g); err != nil {
		return s.later(ctx, srv, l, g, refused, err)
	}
	got, err := s.client.auth.Renew(ctx, app, g)
	switch {
	case errors.Is(err, mcpauth.ErrRefused):
		return "", s.stop(ctx, srv, l, cp.MCPLoginRefused)
	case errors.Is(err, mcpauth.ErrApp) && srv.ClientID == "":
		s.staleApp(ctx, srv, app)
		return "", s.stop(ctx, srv, l, cp.MCPLoginClient)
	case errors.Is(err, mcpauth.ErrApp): // o client informado: quem cuida do servidor troca o segredo
		s.clientRefused(ctx, srv)
		srv.LoginProblem = cp.MCPProblemClient
		return s.later(ctx, srv, l, g, refused, err)
	case err != nil:
		return s.later(ctx, srv, l, g, refused, err)
	}
	s.clientAccepted(ctx, srv)
	next := s.granted(got)
	next.Refresh = cmp.Or(next.Refresh, g.Refresh)
	next.ClientID, next.Resource, next.TokenURL, next.RevokeURL = g.ClientID, g.Resource, g.TokenURL, g.RevokeURL
	s.logins.mu.Lock()
	s.logins.unsaved[l.ID] = unsaved{l, next}
	delete(s.logins.paused, l.ID)
	s.logins.mu.Unlock()
	s.save(ctx, srv, l, next)
	return next.Access, nil
}

// wait diz se é cedo para renovar: a última tentativa falhou agora há pouco, ou um 401 já fez
// renovar. Senão, marca a que um 401 vai fazer.
func (l *logins) wait(id string, forced bool, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if now.Before(l.paused[id]) {
		return true
	}
	if !forced {
		return false
	}
	if last, ok := l.forced[id]; ok && now.Before(last.Add(forceGap)) {
		return true
	}
	l.forced[id] = now
	return false
}

// meanwhile segue com o acesso atual enquanto ele vale. O recusado volta também: quem o usou
// fica com a recusa.
func meanwhile(srv cp.MCPServer, g cp.MCPGrant, refused string, now time.Time) (string, error) {
	if g.Access != "" && (g.Access == refused || g.ExpiresAt.IsZero() || now.Before(g.ExpiresAt)) {
		return g.Access, nil
	}
	if srv.LoginProblem != "" {
		return "", holdClient
	}
	return "", holdRenewal
}

// clientRefused guarda que o servidor de login recusa o client informado, e avisa quem cuida do
// servidor, uma vez até ele voltar a ser aceito: a pessoa não tem o que refazer.
func (s *Service) clientRefused(ctx context.Context, srv cp.MCPServer) {
	first, err := s.store.SetMCPLoginProblem(ctx, srv.ID, cp.MCPProblemClient)
	s.warn(ctx, srv, err)
	if !first {
		return
	}
	s.record(ctx, cp.Platform, "login_failed", srv, "o servidor de login recusou o client informado")
	for _, u := range s.keepers(ctx, srv) {
		s.sandboxes.Notify(u.ID, "O servidor de login do servidor MCP "+srv.Name+" recusou o client informado, e os logins das pessoas não se renovam. Confira o segredo dele lá e informe o novo em Configurações → Perfis e skills → Servidores MCP → Editar.")
	}
}

// clientAccepted é o client informado que voltou a servir.
func (s *Service) clientAccepted(ctx context.Context, srv cp.MCPServer) {
	if srv.ClientID != "" {
		_, err := s.store.SetMCPLoginProblem(ctx, srv.ID, "")
		s.warn(ctx, srv, err)
	}
}

// later adia a renovação que falhou sem culpa da pessoa.
func (s *Service) later(ctx context.Context, srv cp.MCPServer, l cp.MCPLogin, g cp.MCPGrant, refused string, err error) (string, error) {
	s.warn(ctx, srv, err)
	now, pause := s.logins.Now(), renewPause
	if srv.LoginProblem != "" {
		pause = clientPause
	}
	s.logins.mu.Lock()
	s.logins.paused[l.ID] = now.Add(pause)
	delete(s.logins.forced, l.ID) // esta não chegou a renovar
	s.logins.mu.Unlock()
	return meanwhile(srv, g, refused, now)
}

// save grava os tokens novos e os tira da memória. Se o cofre falha, eles ficam nela, e a
// gravação é tentada de novo a cada minuto e ao parar (Watch e Close).
func (s *Service) save(ctx context.Context, srv cp.MCPServer, l cp.MCPLogin, g cp.MCPGrant) {
	if err := s.vault.SetMCPGrant(ctx, l, g); err != nil {
		s.log.ErrorContext(ctx, "o cofre não gravou o acesso renovado a um servidor MCP; tentando de novo", "servidor", srv.ID, "erro", err)
		return
	}
	s.logins.mu.Lock()
	defer s.logins.mu.Unlock()
	delete(s.logins.unsaved, l.ID)
}

// SaveLogins grava o que o cofre ainda não aceitou.
func (s *Service) SaveLogins(ctx context.Context) {
	s.logins.mu.Lock()
	var list []cp.MCPLogin
	for _, u := range s.logins.unsaved {
		list = append(list, u.login)
	}
	s.logins.mu.Unlock()
	for _, l := range list {
		func() {
			defer s.lock(loginKey(l.ServerID, l.UserID))()
			s.logins.mu.Lock()
			u, ok := s.logins.unsaved[l.ID]
			s.logins.mu.Unlock()
			if ok {
				s.save(ctx, cp.MCPServer{ID: l.ServerID}, u.login, u.grant)
			}
		}()
	}
}

// WatchLogins repete SaveLogins até ctx terminar.
func (s *Service) WatchLogins(ctx context.Context, every time.Duration) {
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			s.SaveLogins(ctx)
		}
	}
}

// Close espera as autorizações e renovações em andamento e tenta pela última vez gravar o que
// falta. As revogações têm um prazo curto, e as que ficam por fazer são registradas: os tokens
// delas já saíram do cofre. Só depois de a plataforma parar de atender.
func (s *Service) Close() {
	s.logins.work.Wait()
	ctx, cancel := context.WithTimeout(context.Background(), saveLimit)
	defer cancel()
	s.SaveLogins(ctx)
	done := make(chan struct{})
	go func() { defer close(done); s.logins.revoking.Wait() }()
	select {
	case <-done:
	case <-time.After(s.logins.revokeWait):
		s.log.Warn("a plataforma parou sem confirmar todas as revogações nos servidores de login; os tokens valem até vencerem ou até a pessoa os revogar lá", "faltam", s.logins.revokes.Load())
	}
}

// stop marca a conexão que só a pessoa refaz, apaga os tokens, que não valem mais, e a avisa
// uma vez. Quem chama tem a trava dela.
func (s *Service) stop(ctx context.Context, srv cp.MCPServer, l cp.MCPLogin, reason string) error {
	l.Reconnect = reason
	if err := s.store.PutMCPLogin(ctx, l); err != nil {
		s.warn(ctx, srv, err)
		return holdAgain // sem o registro, o aviso se repetiria a cada pedido
	}
	s.warn(ctx, srv, s.vault.DeleteMCPGrant(ctx, l.ID))
	s.logins.clear(l.ID)
	who, err := s.store.GetUser(ctx, l.UserID)
	s.warn(ctx, srv, err)
	s.record(ctx, cp.Platform, "login_failed", srv, "o login de "+who.Name+" parou: "+reason)
	s.sandboxes.Notify(l.UserID, "O seu login no servidor MCP "+srv.Name+" precisa ser autorizado de novo. Até lá, os agentes não o usam. Abra "+whereToConnect+".")
	return holdAgain
}

// staleApp esquece o cadastro automático que o servidor de login não reconhece: a próxima
// pessoa que se conectar faz outro.
func (s *Service) staleApp(ctx context.Context, srv cp.MCPServer, app cp.MCPApp) {
	if srv.ClientID != "" {
		return
	}
	kept, err := s.vault.MCPApp(ctx, srv)
	if err == nil && kept.ID == app.ID {
		err = s.vault.DeleteMCPApp(ctx, srv.ID)
	}
	s.warn(ctx, srv, err)
}

// want guarda as permissões que faltaram, para a próxima autorização pedi-las. Se quem cuida do
// servidor escolheu quais pedir, valem as dele.
func (s *Service) want(ctx context.Context, srv cp.MCPServer, l cp.MCPLogin, scopes []string) {
	if len(srv.Scopes) > 0 {
		return
	}
	ctx = context.WithoutCancel(ctx)
	defer s.lock(loginKey(srv.ID, l.UserID))()
	now, err := s.store.GetMCPLogin(ctx, srv.ID, l.UserID)
	if err != nil {
		return
	}
	wanted := cp.CleanMCPScopes(slices.Concat(now.Scopes, now.Wanted, scopes))
	if len(now.Wanted) > 0 && slices.Equal(wanted, now.Wanted) {
		return
	}
	now.Wanted = wanted
	s.warn(ctx, srv, s.store.PutMCPLogin(ctx, now))
}
