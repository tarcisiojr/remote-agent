// Package connections cuida das contas de código das pessoas e dos times:
// conectar, por token ou pela aplicação do servidor, renovar o acesso, trocar a
// credencial, apagar, dizer onde cada uma é usada e importar as do formato antigo.
// Qual conta um repositório usa é decidido por cp.PickConnection.
package connections

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/scm"
	"remote-agents/internal/ids"
)

// Store é o que as contas guardam e consultam.
type Store interface {
	cp.ConnectionStore
	cp.CodeAppStore
	cp.AccountStore
	Organization(ctx context.Context) (cp.Organization, error)
	GetTeam(ctx context.Context, id string) (cp.Team, error)
	ListMembers(ctx context.Context, teamID string) ([]cp.Member, error)
	ListSandboxes(ctx context.Context, reach cp.Reach) ([]cp.Sandbox, error)
	ListTriggers(ctx context.Context, reach cp.Reach) ([]cp.Trigger, error)
}

// Vault guarda os tokens.
type Vault interface {
	cp.ConnectionTokens
	// Reachable diz se o cofre responde a uma leitura.
	Reachable(ctx context.Context) error
	SetConnectionToken(ctx context.Context, c cp.Connection, token string) error
	DeleteConnectionToken(ctx context.Context, id string) error
	ConnectionGrant(ctx context.Context, c cp.Connection) (cp.CodeGrant, error)
	SetConnectionGrant(ctx context.Context, c cp.Connection, g cp.CodeGrant) error
	CodeAppSecret(ctx context.Context, id string) (string, error)
	SetCodeAppSecret(ctx context.Context, id, secret string) error
	DeleteCodeAppSecret(ctx context.Context, id string) error
	CodeAppKey(ctx context.Context, id string) (string, error)
	SetCodeAppKey(ctx context.Context, id, key string) error
	DeleteCodeAppKey(ctx context.Context, id string) error
	// LegacyAccount e DeleteLegacyAccount são da conta única que cada pessoa
	// tinha por servidor; ver Import.
	LegacyAccount(ctx context.Context, userID, provider string) (cp.GitAccount, error)
	DeleteLegacyAccount(ctx context.Context, userID, provider string) error
}

// ErrIdentityChange indica que a mudança faria a conta agir como outro usuário
// ou em outro servidor, o que a pessoa precisa confirmar.
var ErrIdentityChange = errors.New("a conta passaria a ser outra")

// RejectedError é a recusa de um token pelo servidor de código.
type RejectedError struct {
	Provider scm.Provider
	Err      error
}

// rejected é a falha de um pedido ao servidor. A conta que parou fala por si.
func rejected(p scm.Provider, err error) error {
	var missing *cp.AccountMissingError
	if errors.As(err, &missing) {
		return err
	}
	return &RejectedError{p, err}
}

func (e *RejectedError) Error() string {
	if e.BadToken() {
		return "o " + e.Provider.Name + " recusou o token: " + e.Err.Error()
	}
	return "o " + e.Provider.Name + " não respondeu: " + e.Err.Error()
}

func (e *RejectedError) Unwrap() error { return e.Err }

// BadToken diz se o problema é o token, e não o servidor.
func (e *RejectedError) BadToken() bool { return errors.Is(e.Err, scm.ErrUnauthorized) }

// Service cuida das contas de código da pessoa que pede ou, com Team, das de um time.
type Service struct {
	store Store
	vault Vault
	scm   scm.Registry
	// accounts decide em quais repositórios cada conta trabalha.
	accounts *cp.Accounts
	audit    cp.Auditor
	log      *slog.Logger
	holders  *sync.Map // por titular: uma mudança de cada vez, no banco e no cofre
	teamID   string    // vazio, as contas são de quem pede
	oauth    *oauth
	installs *installs
}

// New cria o serviço.
func New(store Store, vault Vault, registry scm.Registry, audit cp.Auditor, log *slog.Logger) *Service {
	s := &Service{store: store, vault: vault, scm: registry, audit: audit, log: log, holders: &sync.Map{}, oauth: newOAuth(), installs: newInstalls()}
	s.accounts = cp.NewAccounts(store, s, registry)
	return s
}

func (s *Service) lock(holder string) (unlock func()) {
	v, _ := s.holders.LoadOrStore(holder, &sync.Mutex{})
	mu := v.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}

// Request conecta uma conta.
type Request struct {
	Provider string `json:"provider"`
	// Name vazio vira "usuário em servidor".
	Name string `json:"name"`
	// BaseURL vazio é o endereço sugerido do servidor.
	BaseURL string   `json:"baseUrl"`
	Token   string   `json:"token"`
	Scopes  []string `json:"scopes"`
	Default bool     `json:"default"`
	// Repositories são os repositórios em que a conta pode ser usada. É preciso
	// dizer: faltar não é o mesmo que todos.
	Repositories *cp.RepoRule `json:"repositories"`
	// Confirm aceita pôr no time uma conta que alguém usa como pessoal.
	Confirm bool `json:"confirm"`
}

// Patch traz só o que muda numa conta.
type Patch struct {
	Name *string `json:"name"`
	// BaseURL diferente exige Token: o atual nunca vai a outro endereço.
	BaseURL *string   `json:"baseUrl"`
	Token   *string   `json:"token"`
	Scopes  *[]string `json:"scopes"`
	Default *bool     `json:"default"`
	// Repositories troca a lista inteira; sem ele, ela fica como está.
	Repositories *cp.RepoRuleChange `json:"repositories"`
	// Confirm aceita que a conta passe a ser de outro usuário ou servidor e, no
	// time, que ela seja a pessoal de alguém.
	Confirm bool `json:"confirm"`
}

// Server é um servidor de código em que dá para conectar uma conta.
type Server struct {
	Provider string `json:"provider"`
	Name     string `json:"name"`
	// BaseURL é o endereço usado quando a pessoa não informa outro.
	BaseURL string `json:"baseUrl"`
}

// Servers são os servidores que a instalação conhece.
func (s *Service) Servers() []Server {
	out := make([]Server, 0, len(s.scm))
	for _, p := range s.scm {
		out = append(out, Server{Provider: p.ID, Name: p.Name, BaseURL: p.BaseURL})
	}
	return out
}

// List são as contas da pessoa ou do time, por nome.
func (s *Service) List(ctx context.Context, user cp.User) ([]cp.Connection, error) {
	if s.teamID != "" {
		if err := cp.Authorize(user, cp.ViewTeamAccounts, cp.Resource{TeamID: s.teamID}); err != nil {
			return nil, err
		}
		return s.store.TeamConnections(ctx, s.teamID)
	}
	return s.store.ListConnections(ctx, user.ID)
}

// blank é a conta nova de quem pede ou do time, e quantas ele pode ter.
func (s *Service) blank(ctx context.Context, user cp.User) (c cp.Connection, limit int, err error) {
	c = cp.Connection{ID: ids.New("con-"), OwnerID: user.ID}
	if s.teamID == "" {
		return c, cp.MaxConnections, cp.CheckOperator(user)
	}
	c.OwnerID, c.TeamID, c.CreatedBy = "", s.teamID, user.ID
	if err := cp.Authorize(user, cp.ManageTeamAccounts, c.Resource()); err != nil {
		return cp.Connection{}, 0, err
	}
	rules, err := s.rules(ctx)
	if err == nil && !rules.Enabled {
		err = cp.ErrTeamAccountsOff
	}
	return c, cp.MaxTeamConnections, err
}

// draft é a conta que o pedido descreve, ainda sem usuário nem credencial.
func (s *Service) draft(ctx context.Context, user cp.User, req Request) (cp.Connection, int, error) {
	c, limit, err := s.blank(ctx, user)
	if err != nil {
		return cp.Connection{}, 0, err
	}
	p, ok := s.scm.ByID(req.Provider)
	if !ok {
		return cp.Connection{}, 0, fmt.Errorf("%w: servidor de código desconhecido: %q", cp.ErrInvalidInput, req.Provider)
	}
	if req.BaseURL == "" {
		req.BaseURL = p.BaseURL
	}
	c.Provider = p.ID
	if c.BaseURL, err = cleanBase(req.BaseURL); err != nil {
		return cp.Connection{}, 0, err
	}
	if c.Scopes, err = cleanScopes(req.Scopes); err != nil {
		return cp.Connection{}, 0, err
	}
	if req.Repositories == nil {
		return cp.Connection{}, 0, fmt.Errorf("%w: diga em quais repositórios a conta pode ser usada", cp.ErrInvalidInput)
	}
	if c.Repositories, err = req.Repositories.Clean(c.BaseURL); err != nil {
		return cp.Connection{}, 0, err
	}
	return c, limit, s.checkRepos(ctx, c.Repositories)
}

// Create confere o token no servidor e conecta a conta.
func (s *Service) Create(ctx context.Context, user cp.User, req Request) (cp.Connection, error) {
	c, limit, err := s.draft(ctx, user, req)
	if err != nil {
		return cp.Connection{}, err
	}
	if err := s.checkTokensAllowed(ctx); err != nil {
		return cp.Connection{}, err
	}
	p, _ := s.scm.ByID(c.Provider)
	cred := credential{token: strings.TrimSpace(req.Token)}
	if c.Username, err = s.checkToken(ctx, p, c.BaseURL, cred.token); err != nil {
		return cp.Connection{}, err
	}
	if !req.Confirm {
		if err := s.checkShared(ctx, c); err != nil {
			return cp.Connection{}, err
		}
	}
	return s.create(ctx, user, c, limit, cred, req)
}

// create grava a conta já conferida no servidor.
func (s *Service) create(ctx context.Context, user cp.User, c cp.Connection, limit int, cred credential, req Request) (cp.Connection, error) {
	defer s.lock(c.Holder())()
	var err error
	if c.Name, err = s.name(ctx, c, req.Name); err != nil {
		return cp.Connection{}, err
	}
	if err := s.save(ctx, c, cred, limit); err != nil {
		return cp.Connection{}, err
	}
	created, err := s.finish(ctx, c.ID, req.Default)
	if err != nil {
		if undoErr := s.drop(context.WithoutCancel(ctx), c); undoErr != nil {
			s.log.ErrorContext(ctx, "a conta ficou pela metade; apague-a e conecte de novo", "conexao", c.ID, "erro", undoErr)
		}
		return cp.Connection{}, err
	}
	s.audit.Audit(ctx, user, s.auditName("create"), c.ID, describe(created)+cred.how()+", repositórios="+describeList(created))
	return created, nil
}

// finish devolve a conta criada e, se pedido, a torna a padrão. É só depois do
// token: uma conta sem ele não pode tomar esse lugar.
func (s *Service) finish(ctx context.Context, id string, asDefault bool) (cp.Connection, error) {
	c, err := s.store.GetConnection(ctx, id)
	if err != nil || c.Default || !asDefault {
		return c, err
	}
	old := c
	c.Default = true
	if err := s.store.UpdateConnection(ctx, old, c); err != nil {
		return cp.Connection{}, err
	}
	return s.store.GetConnection(ctx, id)
}

// save grava o registro e depois o token. Sem o token, o registro sai: a
// pessoa não vê uma conta que não funciona, nem sobra token sem registro.
func (s *Service) save(ctx context.Context, c cp.Connection, cred credential, limit int) error {
	if err := s.store.CreateConnection(ctx, c, limit); err != nil {
		return err
	}
	err := s.keep(ctx, c, cred)
	if err == nil {
		return nil
	}
	// A gravação pode ter chegado ao cofre antes da falha: apaga os dois.
	undo := context.WithoutCancel(ctx)
	if undoErr := s.drop(undo, c); undoErr != nil {
		s.log.ErrorContext(ctx, "a conta ficou sem token; apague-a e conecte de novo", "conexao", c.ID, "erro", undoErr)
	}
	return fmt.Errorf("%w: %w", cp.ErrSecretsUnavailable, err)
}

// drop apaga o registro mesmo que o cofre continue fora do ar.
func (s *Service) drop(ctx context.Context, c cp.Connection) error {
	if err := s.vault.DeleteConnectionToken(ctx, c.ID); err != nil {
		s.log.WarnContext(ctx, "o cofre não confirmou que o token da conta desfeita saiu", "conexao", c.ID, "erro", err)
	}
	return s.store.DeleteConnection(ctx, c.ID)
}

// get devolve a conta se a pessoa puder fazer a ação nela. A conta de um time só
// é achada por ele, e a pessoal, só fora de um: as regras são outras.
func (s *Service) get(ctx context.Context, user cp.User, action cp.Action, id string) (cp.Connection, error) {
	c, err := s.store.GetConnection(ctx, id)
	if err != nil {
		return cp.Connection{}, err
	}
	if c.TeamID != s.teamID {
		return cp.Connection{}, cp.ErrNotFound
	}
	if err := cp.Authorize(user, s.action(action), c.Resource()); err != nil {
		return cp.Connection{}, err
	}
	return c, nil
}

// Update muda a conta e, com Token, o troca. O id não muda: quem usa a conta
// segue com ela.
func (s *Service) Update(ctx context.Context, user cp.User, id string, p Patch) (cp.Connection, error) {
	return s.update(ctx, user, id, p, nil)
}

// update também recebe a autorização que a pessoa acabou de dar, no lugar do token.
func (s *Service) update(ctx context.Context, user cp.User, id string, p Patch, given *authorized) (cp.Connection, error) {
	seen, err := s.get(ctx, user, cp.EditConnection, id)
	if err != nil {
		return cp.Connection{}, err
	}
	defer s.lock(seen.Holder())()
	old, err := s.get(ctx, user, cp.EditConnection, id) // o que vale depois de esperar a vez
	if err != nil {
		return cp.Connection{}, err
	}
	c := old
	if p.BaseURL != nil {
		if c.BaseURL, err = cleanBase(*p.BaseURL); err != nil {
			return cp.Connection{}, err
		}
	}
	if p.Scopes != nil {
		if c.Scopes, err = cleanScopes(*p.Scopes); err != nil {
			return cp.Connection{}, err
		}
	}
	if p.Repositories != nil {
		if !p.Repositories.Previous.Equal(old.Repositories) {
			return cp.Connection{}, cp.ErrRepoRuleChanged
		}
		if c.Repositories, err = p.Repositories.Rule().Clean(c.BaseURL); err != nil {
			return cp.Connection{}, err
		}
		if err := s.checkRepos(ctx, c.Repositories); err != nil {
			return cp.Connection{}, err
		}
	} else if !c.Repositories.All && !scm.SameHost(c.BaseURL, old.BaseURL) {
		return cp.Connection{}, fmt.Errorf("%w: a lista de repositórios é do endereço antigo; mande a do novo", cp.ErrInvalidInput)
	}
	if p.Default != nil {
		c.Default = *p.Default
	}
	var cred credential
	switch {
	case given != nil:
		if c.BaseURL != given.base { // o token só vai ao servidor que o emitiu
			return cp.Connection{}, fmt.Errorf("%w: a conta mudou de servidor enquanto você autorizava; comece de novo", cp.ErrConflict)
		}
		cred = given.credential()
		given.fill(&c)
	case p.Token != nil:
		if err := s.checkTokensAllowed(ctx); err != nil {
			return cp.Connection{}, err
		}
		cred.token = strings.TrimSpace(*p.Token)
		server, ok := s.scm.ByID(c.Provider)
		if !ok {
			return cp.Connection{}, fmt.Errorf("%w: a instalação não conhece mais o servidor %s", cp.ErrConflict, c.Provider)
		}
		if c.Username, err = s.checkToken(ctx, server, c.BaseURL, cred.token); err != nil {
			return cp.Connection{}, err
		}
		c.Auth, c.AppID, c.InstallationID, c.RepoIDs, c.Reconnect = cp.AuthToken, "", 0, nil, ""
	case c.BaseURL != old.BaseURL:
		return cp.Connection{}, fmt.Errorf("%w: para mudar o endereço, informe também um token do servidor novo", cp.ErrInvalidInput)
	case c.Auth == cp.AuthInstallation && p.Repositories != nil:
		if c.RepoIDs, err = s.checkAdded(ctx, user, old, c); err != nil {
			return cp.Connection{}, err
		}
	}
	if !p.Confirm && (c.BaseURL != old.BaseURL || !strings.EqualFold(c.Username, old.Username)) {
		// Antes da troca: a mesma confirmação vale para as duas, e o aviso de que
		// a conta é de alguém não pode passar em silêncio.
		if err := s.checkShared(ctx, c); err != nil {
			return cp.Connection{}, err
		}
		return cp.Connection{}, fmt.Errorf("%w: ela era %s em %s e seria %s em %s; confirme para trocar",
			ErrIdentityChange, old.Username, scm.Host(old.BaseURL), c.Username, scm.Host(c.BaseURL))
	}
	if p.Name != nil {
		if c.Name, err = s.name(ctx, c, *p.Name); err != nil {
			return cp.Connection{}, err
		}
	}
	if err := s.replace(ctx, old, c, cred); err != nil {
		return cp.Connection{}, err
	}
	s.audit.Audit(ctx, user, s.auditName("update"), c.ID, describe(c)+changes(old, c, cred))
	return s.store.GetConnection(ctx, id)
}

// replace grava o registro e depois o token. Um token que não é do servidor e
// do usuário do registro não vale (ver cp.ConnectionTokens): se a volta também
// falhar, a conta para de funcionar, sem agir com a identidade errada.
func (s *Service) replace(ctx context.Context, old, c cp.Connection, cred credential) error {
	defer s.lockGrant(c.ID)()
	err := s.store.UpdateConnection(ctx, old, c)
	if errors.Is(err, cp.ErrConflict) {
		return fmt.Errorf("%w: a conta mudou enquanto você editava; abra de novo", cp.ErrConflict)
	}
	if err == nil && (!cred.empty() || !c.Repositories.Equal(old.Repositories)) {
		s.dropTokens(ctx, old)
	}
	if err != nil || cred.empty() {
		return err
	}
	before := s.grantOf(ctx, old)
	if err = s.keep(ctx, c, cred); err == nil {
		s.forget(c.ID)
		s.revokeLater(ctx, old, before)
		return nil
	}
	undo := context.WithoutCancel(ctx)
	now, undoErr := s.store.GetConnection(undo, c.ID)
	if undoErr == nil {
		undoErr = s.store.UpdateConnection(undo, now, old)
	}
	if undoErr != nil {
		s.log.ErrorContext(ctx, "a troca do token não foi desfeita; a conta precisa de um token novo", "conexao", c.ID, "erro", undoErr)
	}
	return fmt.Errorf("%w: %w", cp.ErrSecretsUnavailable, err)
}

// Delete apaga a credencial e depois o registro: se parar no meio, a conta ainda
// aparece e pode ser apagada de novo. Quem a usava passa a pedir outra. Por
// último, encerra a autorização no servidor de código, e diz se conseguiu.
func (s *Service) Delete(ctx context.Context, user cp.User, id string) (Disconnected, error) {
	c, err := s.get(ctx, user, cp.DeleteConnection, id)
	if err != nil {
		return Disconnected{}, err
	}
	defer s.lock(c.Holder())()
	defer s.lockGrant(id)()
	if c, err = s.get(ctx, user, cp.DeleteConnection, id); err != nil { // a credencial pode ter mudado na espera
		return Disconnected{}, err
	}
	if c.TeamID == "" && id == importedID(c.OwnerID, c.Provider) {
		if err := s.dropLegacy(ctx, c); err != nil {
			return Disconnected{}, err
		}
	}
	grant := s.grantOf(ctx, c)
	if err := s.vault.DeleteConnectionToken(ctx, id); err != nil {
		return Disconnected{}, fmt.Errorf("%w: %w", cp.ErrSecretsUnavailable, err)
	}
	s.forget(id)
	if err := s.store.DeleteConnection(ctx, id); err != nil {
		return Disconnected{}, err
	}
	s.dropTokens(ctx, c)
	s.forgetRef(id)
	out := Disconnected{Revocation: RevocationManual}
	if c.Auth == cp.AuthOAuth {
		out.Revocation = RevocationDone
		err := s.revoke(context.WithoutCancel(ctx), c, grant)
		if err != nil {
			s.log.WarnContext(ctx, "o servidor de código não confirmou a revogação da conta apagada", "conexao", id, "erro", err)
		}
		if err != nil || c.Reconnect != "" { // os tokens de uma conta parada podem não ser os últimos
			out.Revocation = RevocationFailed
		}
	}
	s.audit.Audit(ctx, user, s.auditName("delete"), id, describe(c))
	return out, nil
}

// Permissions confere ao vivo o que o token permite, nos repositórios dos
// gatilhos da pessoa, ou das sandboxes e gatilhos do time, que usam a conta e ainda podem
// trabalhar neles.
func (s *Service) Permissions(ctx context.Context, user cp.User, id string) (scm.TokenReport, error) {
	c, err := s.get(ctx, user, cp.ViewConnection, id)
	if err != nil {
		return scm.TokenReport{}, err
	}
	p, token, err := s.token(ctx, c)
	if err != nil {
		return scm.TokenReport{}, err
	}
	usage, err := s.usage(ctx, c)
	if err != nil {
		return scm.TokenReport{}, err
	}
	uses := []cp.RepoUse{}
	for _, t := range usage.Triggers {
		if t.provider == c.Provider {
			uses = append(uses, cp.RepoUse{OwnerID: c.OwnerID, TeamID: t.teamID, ConnectionID: c.ID, RepoURL: t.RepoURL})
		}
	}
	if c.TeamID != "" {
		for _, sb := range usage.Sandboxes {
			uses = append(uses, cp.RepoUse{RepoURL: sb.RepoURL})
		}
	}
	refusals, err := s.refusals(ctx, c, uses)
	if err != nil {
		return scm.TokenReport{}, err
	}
	repos := []string{}
	for i, use := range uses {
		if path := scm.RepoPath(use.RepoURL); refusals[i] == "" && !slices.Contains(repos, path) {
			repos = append(repos, path)
		}
	}
	if c.Auth == cp.AuthInstallation { // a lista dela é de repositórios: confere também os que ninguém usa ainda
		for _, entry := range c.Repositories.Only {
			if path := entryPath(entry); !slices.Contains(repos, path) {
				repos = append(repos, path)
			}
		}
	}
	report, err := p.Client.Permissions(ctx, c.BaseURL, token, repos)
	if err != nil {
		return scm.TokenReport{}, rejected(p, err)
	}
	return report, nil
}

// checkToken confere o token no servidor e devolve o usuário dono dele.
func (s *Service) checkToken(ctx context.Context, p scm.Provider, base, token string) (string, error) {
	if token == "" {
		return "", fmt.Errorf("%w: informe um token do %s", cp.ErrInvalidInput, p.Name)
	}
	username, err := p.Client.CurrentUser(ctx, base, token)
	if err != nil {
		return "", rejected(p, err)
	}
	return username, nil
}

func cleanBase(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if !scm.ValidBaseURL(raw) {
		return "", fmt.Errorf("%w: use só o endereço HTTPS do servidor (ex.: https://gitlab.example.com)", cp.ErrInvalidInput)
	}
	return scm.NormalizeBaseURL(raw), nil
}

const (
	maxName   = 60
	maxScopes = 20
)

// scopePattern é o caminho de um grupo ou organização, ou de um repositório.
var scopePattern = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]*(/[A-Za-z0-9_][A-Za-z0-9_.-]*)*$`)

func cleanScopes(scopes []string) ([]string, error) {
	out := []string{}
	for _, scope := range scopes {
		scope = strings.TrimSuffix(strings.Trim(strings.TrimSpace(scope), "/"), ".git") // de quem cola a URL de clone
		if !scopePattern.MatchString(scope) || len(scope) > 255 {
			return nil, fmt.Errorf("%w: %q não é um grupo ou organização (ex.: acme ou acme/plataforma)", cp.ErrInvalidInput, scope)
		}
		if !slices.ContainsFunc(out, func(o string) bool { return strings.EqualFold(o, scope) }) {
			out = append(out, scope)
		}
	}
	if len(out) > maxScopes {
		return nil, fmt.Errorf("%w: até %d grupos por conta", cp.ErrInvalidInput, maxScopes)
	}
	return out, nil
}

// name confere o nome que a pessoa deu à conta. Vazio, vira "usuário em
// servidor", com um número se já houver uma assim.
func (s *Service) name(ctx context.Context, c cp.Connection, name string) (string, error) {
	name = strings.Join(strings.Fields(name), " ")
	if utf8.RuneCountInString(name) > maxName || strings.ContainsFunc(name, cp.HiddenRune) {
		return "", fmt.Errorf("%w: o nome da conta aceita até %d caracteres", cp.ErrInvalidInput, maxName)
	}
	list, whose := s.store.ListConnections, "você já tem"
	if c.TeamID != "" {
		list, whose = s.store.TeamConnections, "o time já tem"
	}
	conns, err := list(ctx, c.Holder())
	if err != nil {
		return "", err
	}
	taken := func(name string) bool {
		return slices.ContainsFunc(conns, func(o cp.Connection) bool { return o.ID != c.ID && strings.EqualFold(o.Name, name) })
	}
	if name != "" {
		if taken(name) {
			return "", fmt.Errorf("%w: %s uma conta chamada %q", cp.ErrConflict, whose, name)
		}
		return name, nil
	}
	base := c.Username + " em " + scm.Host(c.BaseURL)
	name = base
	for n := 2; taken(name); n++ {
		name = fmt.Sprintf("%s (%d)", base, n)
	}
	return name, nil
}

// describe identifica a conta na auditoria.
func describe(c cp.Connection) string {
	return fmt.Sprintf("%s: %s em %s", c.Name, c.Username, scm.Host(c.BaseURL))
}

// changes diz, na auditoria, o que mudou além do nome.
func changes(old, c cp.Connection, cred credential) string {
	out := ""
	if !cred.empty() {
		out += ", token trocado" + cred.how()
	}
	if c.BaseURL != old.BaseURL || c.Username != old.Username {
		out += fmt.Sprintf(" (era %s em %s)", old.Username, scm.Host(old.BaseURL))
	}
	if !slices.Equal(c.Scopes, old.Scopes) {
		out += ", alcance " + strings.Join(c.Scopes, " ")
	}
	if !c.Repositories.Equal(old.Repositories) {
		out += fmt.Sprintf(", repositórios=%s (era %s)", describeList(c), describeList(old))
	}
	if c.Default != old.Default {
		out += fmt.Sprintf(", padrão=%t", c.Default)
	}
	return out
}
