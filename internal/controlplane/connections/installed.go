package connections

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/scm"
)

// Este arquivo dá os tokens das contas por App instalado. Quem usa uma delas recebe uma
// referência (scm.NewRef); o conector a troca, a cada operação, por um token só do
// repositório e das permissões dela. Tudo fica na memória: um token vale uma hora, e
// pedir outro não gasta nada.

const (
	// mintLimit é quanto dura um pedido de token, com a conferência da instalação,
	// depois de chegar a vez dele.
	mintLimit = 30 * time.Second
	// recheckGap é quanto se espera para conferir de novo a instalação por causa de uma
	// operação negada: uma issue que não existe também responde 404.
	recheckGap = time.Minute
	// maxReported é quantos repositórios um relatório confere.
	maxReported = 10
)

// installs é o que a memória tem das contas por App instalado.
type installs struct {
	mu sync.Mutex
	// refs diz de que conta é cada referência, e byConn é o contrário.
	refs, byConn map[string]string
	tokens       map[tokenKey]scm.RepoToken
	// checked é quando cada operação negada fez conferir a instalação.
	checked map[tokenKey]time.Time
	// searched é o que as buscas leram de cada instalação.
	searched map[searchKey]searched
}

func newInstalls() *installs {
	return &installs{refs: map[string]string{}, byConn: map[string]string{}, tokens: map[tokenKey]scm.RepoToken{}, checked: map[tokenKey]time.Time{}, searched: map[searchKey]searched{}}
}

// tokenKey é a que um token serve.
type tokenKey struct {
	conn, app       string
	installation    int64
	project, access string
}

func keyOf(c cp.Connection, project string, access scm.RepoAccess) tokenKey {
	raw, _ := json.Marshal(access) // mapas saem em ordem
	return tokenKey{c.ID, c.AppID, c.InstallationID, strings.ToLower(project), string(raw)}
}

// tokenUse é para que alguém pediu um token, para pedir outro igual.
type tokenUse struct {
	project string
	access  scm.RepoAccess
}

// UseReferences liga as contas por App instalado aos conectores, antes de a plataforma atender.
func (s *Service) UseReferences(refs *scm.References) { refs.Use(s) }

var _ scm.Resolver = (*Service)(nil)

// reference é o que ocupa o lugar do token da conta em quem a usa.
func (s *Service) reference(c cp.Connection) (string, error) {
	if c.Reconnect != "" {
		return "", cp.ReconnectNeeded(c)
	}
	s.installs.mu.Lock()
	defer s.installs.mu.Unlock()
	ref, ok := s.installs.byConn[c.ID]
	if !ok {
		ref = scm.NewRef(rand.Text())
		s.installs.byConn[c.ID], s.installs.refs[ref] = ref, c.ID
	}
	return ref, nil
}

// referred é a conta da referência como está agora, se ela pode trabalhar no projeto.
func (s *Service) referred(ctx context.Context, ref, project string) (cp.Connection, error) {
	s.installs.mu.Lock()
	id, ok := s.installs.refs[ref]
	s.installs.mu.Unlock()
	changed := fmt.Errorf("%w: a conta de código do time mudou no meio do pedido; repita", cp.ErrConflict)
	if !ok {
		return cp.Connection{}, changed
	}
	c, err := s.store.GetConnection(ctx, id)
	switch {
	case errors.Is(err, cp.ErrNotFound) || err == nil && c.Auth != cp.AuthInstallation:
		return cp.Connection{}, changed
	case err != nil:
		return cp.Connection{}, err
	case c.Reconnect != "":
		return cp.Connection{}, cp.ReconnectNeeded(c)
	}
	return c, listed(c, project)
}

// listed recusa o repositório que não está na lista da conta.
func listed(c cp.Connection, project string) error {
	if url := c.BaseURL + "/" + project; !c.Repositories.Allows(url) {
		return &cp.RepoDeniedError{Level: cp.RepoLevelTeamConnection, Repo: cp.RepoName(url)}
	}
	return nil
}

// Resolve é o token do repositório com as permissões da operação. A conta é relida: a
// lista dela, ou a própria conta, pode ter mudado desde que alguém a pegou.
func (s *Service) Resolve(ctx context.Context, ref, project string, access scm.RepoAccess) (string, error) {
	c, err := s.referred(ctx, ref, project)
	if err != nil {
		return "", err
	}
	if token := s.minted(keyOf(c, project, access)); token != "" {
		return token, nil
	}
	return s.mint(ctx, c, tokenUse{project, access}, "")
}

// minted é o token que ainda serve; vazio, é preciso pedir outro.
func (s *Service) minted(key tokenKey) string {
	s.installs.mu.Lock()
	defer s.installs.mu.Unlock()
	if t, ok := s.installs.tokens[key]; ok && s.oauth.Now().Before(t.ExpiresAt.Add(-renewMargin)) {
		return t.Value
	}
	return ""
}

// mint pede um token ao servidor, um de cada vez por conta: quem espera encontra o que
// saiu. Com refused, o token que o servidor recusou, ele não serve. O pedido não é de quem
// chama: outros esperam por ele, e uma desistência não pode pausar a conta do time.
func (s *Service) mint(ctx context.Context, seen cp.Connection, use tokenUse, refused string) (string, error) {
	return detached(ctx, s, func(ctx context.Context) (string, error) { return s.mintNow(ctx, seen, use, refused) })
}

func (s *Service) mintNow(ctx context.Context, seen cp.Connection, use tokenUse, refused string) (string, error) {
	defer s.lockGrant(seen.ID)()
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), mintLimit)
	defer cancel()
	c, err := s.store.GetConnection(ctx, seen.ID) // o que vale depois de esperar a vez
	if err != nil {
		return "", err
	}
	if c.Auth != cp.AuthInstallation || c.AppID != seen.AppID || c.InstallationID != seen.InstallationID {
		return "", fmt.Errorf("%w: a conta de código do time mudou no meio do pedido; repita", cp.ErrConflict)
	}
	if c.Reconnect != "" {
		return "", cp.ReconnectNeeded(c)
	}
	if err := listed(c, use.project); err != nil { // a lista pode ter mudado durante a espera
		return "", err
	}
	repo := c.RepoIDs[strings.ToLower(use.project)]
	if repo == 0 {
		return "", cp.RepoReplaced(c, c.BaseURL+"/"+use.project)
	}
	key := keyOf(c, use.project, use.access)
	if token := s.minted(key); token != "" && token != refused {
		return token, nil
	}
	p, app, in, err := s.inspect(ctx, c)
	if err != nil {
		return "", err
	}
	ask, missing := use.access.Grantable(in.Permissions)
	if len(missing) > 0 {
		slices.Sort(missing)
		return "", &scm.HTTPError{Server: p.Name, Status: http.StatusForbidden, Message: "falta ao App a permissão " + strings.Join(missing, ", ")}
	}
	token, err := p.Installations.RepoToken(ctx, app, c.InstallationID, repo, use.project, ask)
	if errors.Is(err, scm.ErrOutside) {
		return "", cp.RepoNotInstalled(c, c.BaseURL+"/"+use.project)
	}
	if errors.Is(err, scm.ErrReplaced) {
		return "", cp.RepoReplaced(c, c.BaseURL+"/"+use.project)
	}
	if err != nil {
		return "", s.appFailed(c.ID, p, err)
	}
	now := s.oauth.Now()
	s.installs.mu.Lock()
	maps.DeleteFunc(s.installs.tokens, func(_ tokenKey, t scm.RepoToken) bool { return now.After(t.ExpiresAt) })
	s.installs.tokens[key] = token
	s.installs.mu.Unlock()
	s.hold(c, token.Value, &use)
	return token.Value, nil
}

// inspect lê a instalação da conta e a para, se ela não serve mais. Quem chama tem a
// trava da credencial.
func (s *Service) inspect(ctx context.Context, c cp.Connection) (scm.Provider, scm.AppKey, scm.Installation, error) {
	stop := func(err error) (scm.Provider, scm.AppKey, scm.Installation, error) {
		return scm.Provider{}, scm.AppKey{}, scm.Installation{}, err
	}
	if err := s.pausedBy(c.ID); err != nil {
		return stop(err)
	}
	p, _, key, err := s.appKey(ctx, c.AppID)
	if errors.Is(err, cp.ErrNotFound) {
		return stop(s.disconnected(ctx, c, cp.ReconnectAppGone))
	}
	if err != nil {
		return stop(err)
	}
	in, err := p.Installations.Installation(ctx, key, c.InstallationID)
	switch {
	case scm.StatusOf(err) == http.StatusNotFound:
		return stop(s.disconnected(ctx, c, cp.ReconnectRemoved))
	case err != nil:
		return stop(s.appFailed(c.ID, p, err))
	case in.Suspended:
		return stop(s.disconnected(ctx, c, cp.ReconnectSuspended))
	case !strings.EqualFold(in.Login(), c.Username):
		return stop(s.disconnected(ctx, c, cp.ReconnectRenamed))
	}
	return p, key, in, nil
}

// appKey são o servidor e a chave de uma aplicação; ErrNotFound se ela não existe mais.
func (s *Service) appKey(ctx context.Context, appID string) (scm.Provider, cp.CodeApp, scm.AppKey, error) {
	apps, err := s.store.CodeApps(ctx)
	if err != nil {
		return scm.Provider{}, cp.CodeApp{}, scm.AppKey{}, err
	}
	i := slices.IndexFunc(apps, func(a cp.CodeApp) bool { return a.ID == appID })
	if i < 0 {
		return scm.Provider{}, cp.CodeApp{}, scm.AppKey{}, cp.ErrNotFound
	}
	a := apps[i]
	p, ok := s.scm.ByID(a.Provider)
	if !ok || p.Installations == nil || !a.HasKey {
		return scm.Provider{}, cp.CodeApp{}, scm.AppKey{}, fmt.Errorf("%w: a aplicação de %s não tem uma chave privada; quem administra a cadastra em Acesso", cp.ErrConflict, scm.Host(a.BaseURL))
	}
	key, err := s.vault.CodeAppKey(ctx, a.ID)
	if err == nil && key == "" {
		err = errors.New("ele não tem a chave privada da aplicação")
	}
	if err != nil {
		return scm.Provider{}, cp.CodeApp{}, scm.AppKey{}, fmt.Errorf("%w: %w", cp.ErrSecretsUnavailable, err)
	}
	return p, a, scm.AppKey{BaseURL: a.BaseURL, ClientID: a.ClientID, PEM: key}, nil
}

// appFailed adia o próximo pedido em nome do App: a falha não é da conta. O texto não leva
// o erro do servidor adiante como tal, para um 401 da chave não parecer um token recusado.
func (s *Service) appFailed(id string, p scm.Provider, err error) error {
	why := errors.New(err.Error())
	if scm.StatusOf(err) == http.StatusUnauthorized || errors.Is(err, scm.ErrBadKey) {
		why = errors.New("ele recusou a chave privada do App; quem administra pode trocá-la em Acesso")
	}
	failed := &cp.RenewError{Server: p.Name, Err: why}
	s.log.Warn("o App não conseguiu um token; a próxima chamada tenta de novo", "conexao", id, "erro", err)
	s.oauth.mu.Lock()
	defer s.oauth.mu.Unlock()
	s.oauth.paused[id] = pause{s.oauth.Now().Add(renewPause), failed}
	return failed
}

// onceIn diz se já passou gap desde a última vez com esta chave, e marca esta.
func (s *Service) onceIn(gap time.Duration, key tokenKey) bool {
	now := s.oauth.Now()
	s.installs.mu.Lock()
	defer s.installs.mu.Unlock()
	maps.DeleteFunc(s.installs.checked, func(_ tokenKey, at time.Time) bool { return now.After(at.Add(forceGap)) })
	if last, ok := s.installs.checked[key]; ok && now.Before(last.Add(gap)) {
		return false
	}
	s.installs.checked[key] = now
	return true
}

// Refused confere a instalação depois de o servidor negar uma operação, pedindo outro
// token: é o que diz se o App foi suspenso ou perdeu o repositório ou a permissão.
func (s *Service) Refused(ctx context.Context, ref, project string, access scm.RepoAccess) error {
	c, err := s.referred(ctx, ref, project)
	if err != nil {
		return err
	}
	key := keyOf(c, project, access)
	if !s.onceIn(recheckGap, key) {
		return nil
	}
	_, err = s.mint(ctx, c, tokenUse{project, access}, s.minted(key))
	var missing *cp.AccountMissingError
	if errors.As(err, &missing) || errors.Is(err, scm.ErrUnauthorized) {
		return err
	}
	return nil // passageira, e já está no registro: vale a resposta que o servidor deu
}

// mintAgain responde a um 401: outro token no lugar do que o servidor recusou.
func (s *Service) mintAgain(ctx context.Context, h holding, refused string) (string, error) {
	c, err := s.store.GetConnection(ctx, h.id)
	if err != nil || c.Auth != cp.AuthInstallation || h.of != identityOf(c) {
		return "", err
	}
	key := keyOf(c, h.use.project, h.use.access)
	if token := s.minted(key); token != "" && token != refused {
		return token, nil
	}
	key.access += " 401"
	if !s.onceIn(forceGap, key) {
		return "", nil
	}
	return s.mint(ctx, c, *h.use, refused)
}

// dropTokens esquece os tokens da conta e os encerra no servidor, em segundo plano.
func (s *Service) dropTokens(ctx context.Context, c cp.Connection) {
	if c.Auth != cp.AuthInstallation {
		return
	}
	var values []string
	s.installs.mu.Lock()
	maps.DeleteFunc(s.installs.tokens, func(key tokenKey, t scm.RepoToken) bool {
		if key.conn == c.ID {
			values = append(values, t.Value)
		}
		return key.conn == c.ID
	})
	maps.DeleteFunc(s.installs.checked, func(key tokenKey, _ time.Time) bool { return key.conn == c.ID })
	s.installs.mu.Unlock()
	p, ok := s.scm.ByID(c.Provider)
	if !ok || p.Installations == nil || len(values) == 0 {
		return
	}
	s.oauth.work.Go(func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), revokeLimit)
		defer cancel()
		for _, token := range values {
			if err := p.Installations.RevokeRepoToken(ctx, c.BaseURL, token); err != nil {
				s.log.WarnContext(ctx, "um token da instalação só deixa de valer quando vencer", "conexao", c.ID, "erro", err)
			}
		}
	})
}

// forgetRef esquece a referência da conta apagada.
func (s *Service) forgetRef(id string) {
	s.installs.mu.Lock()
	defer s.installs.mu.Unlock()
	delete(s.installs.refs, s.installs.byConn[id])
	delete(s.installs.byConn, id)
}

// Report diz o que a instalação permite e quais dos repositórios ela não alcança.
func (s *Service) Report(ctx context.Context, ref string, repos []string) (scm.TokenReport, error) {
	s.installs.mu.Lock()
	id := s.installs.refs[ref]
	s.installs.mu.Unlock()
	seen, err := detached(ctx, s, func(ctx context.Context) (inspection, error) { return s.inspected(ctx, id) })
	if err != nil {
		return scm.TokenReport{}, err
	}
	access := scm.RepoAccess{Need: scm.Permissions{"metadata": "read"}}
	var outside []string
	for _, project := range repos[:min(len(repos), maxReported)] {
		c, err := s.referred(ctx, ref, project)
		if err == nil { // um token que já existe não diz se a instalação ainda alcança o repositório
			_, err = s.mint(ctx, c, tokenUse{project, access}, s.minted(keyOf(c, project, access)))
		}
		var missing *cp.AccountMissingError
		if errors.As(err, &missing) && missing.Reason == cp.AccountOutside {
			outside = append(outside, project)
		} else if err != nil {
			return scm.TokenReport{}, err
		}
	}
	report := seen.p.Installations.InstallationReport(seen.in, outside)
	report.Unchecked = max(0, len(repos)-maxReported)
	return report, nil
}

// inspection é uma instalação, com o servidor dela.
type inspection struct {
	p  scm.Provider
	in scm.Installation
}

func (s *Service) inspected(ctx context.Context, id string) (inspection, error) {
	defer s.lockGrant(id)()
	c, err := s.store.GetConnection(ctx, id)
	if err != nil {
		return inspection{}, err
	}
	p, _, in, err := s.inspect(ctx, c)
	return inspection{p, in}, err
}
