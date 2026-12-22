// Package connections cuida das contas de código das pessoas: conectar, trocar
// o token, apagar, dizer onde cada uma é usada e importar as do formato antigo.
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
	cp.AccountStore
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

func (e *RejectedError) Error() string {
	if e.BadToken() {
		return "o " + e.Provider.Name + " recusou o token: " + e.Err.Error()
	}
	return "o " + e.Provider.Name + " não respondeu: " + e.Err.Error()
}

func (e *RejectedError) Unwrap() error { return e.Err }

// BadToken diz se o problema é o token, e não o servidor.
func (e *RejectedError) BadToken() bool { return errors.Is(e.Err, scm.ErrUnauthorized) }

// Service cuida das contas de código.
type Service struct {
	store Store
	vault Vault
	scm   scm.Registry
	// accounts decide em quais repositórios cada conta trabalha.
	accounts cp.GitAccounts
	audit    cp.Auditor
	log      *slog.Logger
	owners   sync.Map // por pessoa: uma mudança de cada vez, no banco e no cofre
}

// New cria o serviço.
func New(store Store, vault Vault, registry scm.Registry, audit cp.Auditor, log *slog.Logger) *Service {
	return &Service{store: store, vault: vault, scm: registry, accounts: cp.NewAccounts(store, vault, registry), audit: audit, log: log}
}

func (s *Service) lock(ownerID string) (unlock func()) {
	v, _ := s.owners.LoadOrStore(ownerID, &sync.Mutex{})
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
	// Confirm aceita que a conta passe a ser de outro usuário ou servidor.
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

// List são as contas da pessoa, por nome.
func (s *Service) List(ctx context.Context, user cp.User) ([]cp.Connection, error) {
	return s.store.ListConnections(ctx, user.ID)
}

// Create confere o token no servidor e conecta a conta.
func (s *Service) Create(ctx context.Context, user cp.User, req Request) (cp.Connection, error) {
	if err := cp.CheckOperator(user); err != nil {
		return cp.Connection{}, err
	}
	p, ok := s.scm.ByID(req.Provider)
	if !ok {
		return cp.Connection{}, fmt.Errorf("%w: servidor de código desconhecido: %q", cp.ErrInvalidInput, req.Provider)
	}
	if req.BaseURL == "" {
		req.BaseURL = p.BaseURL
	}
	c := cp.Connection{ID: ids.New("con-"), OwnerID: user.ID, Provider: p.ID}
	var err error
	if c.BaseURL, err = cleanBase(req.BaseURL); err != nil {
		return cp.Connection{}, err
	}
	if c.Scopes, err = cleanScopes(req.Scopes); err != nil {
		return cp.Connection{}, err
	}
	if req.Repositories == nil {
		return cp.Connection{}, fmt.Errorf("%w: diga em quais repositórios a conta pode ser usada", cp.ErrInvalidInput)
	}
	if c.Repositories, err = req.Repositories.Clean(c.BaseURL); err != nil {
		return cp.Connection{}, err
	}
	token := strings.TrimSpace(req.Token)
	if c.Username, err = s.checkToken(ctx, p, c.BaseURL, token); err != nil {
		return cp.Connection{}, err
	}
	defer s.lock(user.ID)()
	if c.Name, err = s.name(ctx, c, req.Name); err != nil {
		return cp.Connection{}, err
	}
	if err := s.save(ctx, c, token, cp.MaxConnections); err != nil {
		return cp.Connection{}, err
	}
	created, err := s.finish(ctx, c.ID, req.Default)
	if err != nil {
		if undoErr := s.drop(context.WithoutCancel(ctx), c); undoErr != nil {
			s.log.ErrorContext(ctx, "a conta ficou pela metade; apague-a e conecte de novo", "conexao", c.ID, "erro", undoErr)
		}
		return cp.Connection{}, err
	}
	s.audit.Audit(ctx, user, "connection.create", c.ID, describe(created)+", repositórios="+describeRepos(created.Repositories))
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
func (s *Service) save(ctx context.Context, c cp.Connection, token string, limit int) error {
	if err := s.store.CreateConnection(ctx, c, limit); err != nil {
		return err
	}
	err := s.vault.SetConnectionToken(ctx, c, token)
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

// get devolve a conta se a pessoa puder fazer a ação nela.
func (s *Service) get(ctx context.Context, user cp.User, action cp.Action, id string) (cp.Connection, error) {
	c, err := s.store.GetConnection(ctx, id)
	if err != nil {
		return cp.Connection{}, err
	}
	if err := cp.Authorize(user, action, c.Resource()); err != nil {
		return cp.Connection{}, err
	}
	return c, nil
}

// Update muda a conta e, com Token, o troca. O id não muda: quem usa a conta
// segue com ela.
func (s *Service) Update(ctx context.Context, user cp.User, id string, p Patch) (cp.Connection, error) {
	if _, err := s.get(ctx, user, cp.EditConnection, id); err != nil {
		return cp.Connection{}, err
	}
	defer s.lock(user.ID)()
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
	} else if !c.Repositories.All && !scm.SameHost(c.BaseURL, old.BaseURL) {
		return cp.Connection{}, fmt.Errorf("%w: a lista de repositórios é do endereço antigo; mande a do novo", cp.ErrInvalidInput)
	}
	if p.Default != nil {
		c.Default = *p.Default
	}
	token := ""
	if p.Token != nil {
		token = strings.TrimSpace(*p.Token)
		server, ok := s.scm.ByID(c.Provider)
		if !ok {
			return cp.Connection{}, fmt.Errorf("%w: a instalação não conhece mais o servidor %s", cp.ErrConflict, c.Provider)
		}
		if c.Username, err = s.checkToken(ctx, server, c.BaseURL, token); err != nil {
			return cp.Connection{}, err
		}
	} else if c.BaseURL != old.BaseURL {
		return cp.Connection{}, fmt.Errorf("%w: para mudar o endereço, informe também um token do servidor novo", cp.ErrInvalidInput)
	}
	if !p.Confirm && (c.BaseURL != old.BaseURL || !strings.EqualFold(c.Username, old.Username)) {
		return cp.Connection{}, fmt.Errorf("%w: ela era %s em %s e seria %s em %s; confirme para trocar",
			ErrIdentityChange, old.Username, scm.Host(old.BaseURL), c.Username, scm.Host(c.BaseURL))
	}
	if p.Name != nil {
		if c.Name, err = s.name(ctx, c, *p.Name); err != nil {
			return cp.Connection{}, err
		}
	}
	if err := s.replace(ctx, old, c, token); err != nil {
		return cp.Connection{}, err
	}
	s.audit.Audit(ctx, user, "connection.update", c.ID, describe(c)+changes(old, c, token != ""))
	return s.store.GetConnection(ctx, id)
}

// replace grava o registro e depois o token. Um token que não é do servidor e
// do usuário do registro não vale (ver cp.ConnectionTokens): se a volta também
// falhar, a conta para de funcionar, sem agir com a identidade errada.
func (s *Service) replace(ctx context.Context, old, c cp.Connection, token string) error {
	err := s.store.UpdateConnection(ctx, old, c)
	if errors.Is(err, cp.ErrConflict) {
		return fmt.Errorf("%w: a conta mudou enquanto você editava; abra de novo", cp.ErrConflict)
	}
	if err != nil || token == "" {
		return err
	}
	if err = s.vault.SetConnectionToken(ctx, c, token); err == nil {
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

// Delete apaga o token e depois o registro: se parar no meio, a conta ainda
// aparece e pode ser apagada de novo. Quem a usava passa a pedir outra.
func (s *Service) Delete(ctx context.Context, user cp.User, id string) error {
	c, err := s.get(ctx, user, cp.DeleteConnection, id)
	if err != nil {
		return err
	}
	defer s.lock(user.ID)()
	if id == importedID(c.OwnerID, c.Provider) {
		if err := s.dropLegacy(ctx, c); err != nil {
			return err
		}
	}
	if err := s.vault.DeleteConnectionToken(ctx, id); err != nil {
		return fmt.Errorf("%w: %w", cp.ErrSecretsUnavailable, err)
	}
	if err := s.store.DeleteConnection(ctx, id); err != nil {
		return err
	}
	s.audit.Audit(ctx, user, "connection.delete", id, describe(c))
	return nil
}

// Permissions confere ao vivo o que o token permite, nos repositórios dos
// gatilhos da pessoa que usam a conta e ainda podem trabalhar neles.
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
	uses := make([]cp.RepoUse, len(usage.Triggers))
	for i, t := range usage.Triggers {
		uses[i] = cp.RepoUse{OwnerID: c.OwnerID, TeamID: t.teamID, ConnectionID: c.ID, RepoURL: t.RepoURL}
	}
	refusals, err := s.accounts.Refusals(ctx, uses)
	if err != nil {
		return scm.TokenReport{}, err
	}
	repos := []string{}
	for i, t := range usage.Triggers {
		if path := scm.RepoPath(t.RepoURL); refusals[i] == "" && t.provider == c.Provider && !slices.Contains(repos, path) {
			repos = append(repos, path)
		}
	}
	report, err := p.Client.Permissions(ctx, c.BaseURL, token, repos)
	if err != nil {
		return scm.TokenReport{}, &RejectedError{p, err}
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
		return "", &RejectedError{p, err}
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
	conns, err := s.store.ListConnections(ctx, c.OwnerID)
	if err != nil {
		return "", err
	}
	taken := func(name string) bool {
		return slices.ContainsFunc(conns, func(o cp.Connection) bool { return o.ID != c.ID && strings.EqualFold(o.Name, name) })
	}
	if name != "" {
		if taken(name) {
			return "", fmt.Errorf("%w: você já tem uma conta chamada %q", cp.ErrConflict, name)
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
func changes(old, c cp.Connection, token bool) string {
	out := ""
	if token {
		out += ", token trocado"
	}
	if c.BaseURL != old.BaseURL || c.Username != old.Username {
		out += fmt.Sprintf(" (era %s em %s)", old.Username, scm.Host(old.BaseURL))
	}
	if !slices.Equal(c.Scopes, old.Scopes) {
		out += ", alcance " + strings.Join(c.Scopes, " ")
	}
	if !c.Repositories.Equal(old.Repositories) {
		out += fmt.Sprintf(", repositórios=%s (era %s)", describeRepos(c.Repositories), describeRepos(old.Repositories))
	}
	if c.Default != old.Default {
		out += fmt.Sprintf(", padrão=%t", c.Default)
	}
	return out
}
