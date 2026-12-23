package controlplane

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"remote-agents/internal/controlplane/scm"
)

// MaxConnections é quantas contas de código cada pessoa conecta.
const MaxConnections = 20

// Connection é uma conta num servidor de código, de uma pessoa ou de um time
// (um robô). O token fica só no cofre, em um caminho do ID, e nunca sai do
// control plane.
type Connection struct {
	ID      string `json:"id"`
	OwnerID string `json:"-"` // vazio na conta de um time
	// TeamID é o time dono da conta; vazio, ela é da pessoa.
	TeamID string `json:"teamId,omitempty"`
	// CreatedBy é quem cadastrou a conta do time.
	CreatedBy string `json:"-"`
	Provider  string `json:"provider"`
	Name      string `json:"name"` // escolhido pela pessoa, sem repetir
	BaseURL   string `json:"baseUrl"`
	Username  string `json:"username"` // o dono do token no servidor
	// Scopes são os grupos ou organizações para os quais a conta é a preferida,
	// como "acme" ou "acme/plataforma". Não limitam onde ela é usada: isso é de
	// Repositories.
	Scopes []string `json:"scopes"`
	// Repositories são os repositórios em que a pessoa deixa a plataforma usar a
	// conta. O valor zero não deixa nenhum.
	Repositories RepoRule `json:"repositories"`
	// Default é a conta usada no servidor quando nenhum alcance decide.
	Default bool `json:"default"`
	// Auth é de onde vem a credencial: AuthToken, AuthOAuth ou AuthInstallation. Quem usa a conta não
	// precisa saber.
	Auth string `json:"auth"`
	// AppID é a aplicação que autorizou a conta; vazio com AuthToken.
	AppID string `json:"-"`
	// InstallationID é a instalação do App no servidor; só com AuthInstallation.
	InstallationID int64 `json:"installationId,omitempty"`
	// RepoIDs são os números, no servidor, dos repositórios que alguém provou administrar,
	// pelo caminho em minúsculas; só com AuthInstallation. O nome pode passar a ser de outro.
	RepoIDs map[string]int64 `json:"-"`
	// Reconnect é por que a conta precisa de outra autorização (Reconnect*); vazio,
	// não precisa.
	Reconnect string    `json:"reconnect,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// Holder é de quem é a conta: o ID do time ou o da pessoa.
func (c Connection) Holder() string { return cmp.Or(c.TeamID, c.OwnerID) }

// ConnectionLimitError é a recusa da conta c, além de limit.
func ConnectionLimitError(c Connection, limit int) error {
	if c.TeamID != "" {
		return fmt.Errorf("%w: limite de %d contas de código por time", ErrConflict, limit)
	}
	return fmt.Errorf("%w: limite de %d contas conectadas por pessoa", ErrConflict, limit)
}

// GitAccount é uma conta com o token, pronta para uso.
type GitAccount struct {
	Connection
	Token string
	// Commanders é quem comanda o agente, na conta de um gatilho de repositório.
	Commanders Commanders
}

// GitAccounts decide qual conta da pessoa um repositório usa. Sem conta, o erro
// é um AccountMissingError; fora das listas de repositórios, um RepoDeniedError.
type GitAccounts interface {
	// Connection escolhe a conta sem ler o cofre.
	Connection(ctx context.Context, use RepoUse) (Connection, error)
	// CheckRepo diz se um recurso pode trabalhar no repositório dele.
	CheckRepo(ctx context.Context, use RepoUse) error
	CheckShared(ctx context.Context, teamID, repoURL string) error
	// TriggerConnection é a conta com que o gatilho age. O que ainda não tem
	// uma fica com a escolhida aqui: a identidade dele não muda mais sozinha.
	TriggerConnection(ctx context.Context, t Trigger) (Connection, error)
	// TriggerAccount é a mesma conta, com o token e com quem comanda o agente.
	TriggerAccount(ctx context.Context, t Trigger) (GitAccount, error)
	// CheckTrigger diz se o gatilho ainda pode trabalhar: ao contrário de
	// CheckRepo, a conta que ele usava e sumiu também é uma recusa.
	CheckTrigger(ctx context.Context, t Trigger) error
	// Commanders é quem comanda o agente de um gatilho que age com a conta c.
	Commanders(ctx context.Context, t Trigger, c Connection) (Commanders, error)
	// TriggerStates é a situação de cada gatilho, para uma lista.
	TriggerStates(ctx context.Context, list []Trigger) ([]TriggerState, error)
}

// Motivos de um repositório ficar sem conta.
const (
	// AccountNone indica que nenhuma conta é do servidor do repositório.
	AccountNone = "not_connected"
	// AccountGone indica que a conta escolhida foi apagada ou é de outro
	// servidor. Nenhuma outra entra no lugar dela: a identidade não muda sozinha.
	AccountGone = "connection_gone"
	// AccountAmbiguous indica que mais de uma serve e falta escolher.
	AccountAmbiguous = "connection_ambiguous"
	// AccountTokenMissing indica que o cofre não tem o token desta conta.
	AccountTokenMissing = "connection_token_missing"
	// AccountUncommanded indica um gatilho com a conta de um time e ninguém que
	// possa comandar o agente.
	AccountUncommanded = "connection_without_commander"
	// AccountOutside indica que a instalação do App da conta não alcança o repositório.
	AccountOutside = "repository_not_installed"
	// AccountRefused indica que as contas do servidor não estão liberadas para o
	// repositório (RepoDeniedError).
	AccountRefused = "repository_not_allowed"
)

// AccountMissingError indica que não há uma conta utilizável para o
// repositório. Provider é vazio quando não se sabe qual é o servidor.
type AccountMissingError struct{ Provider, Reason, message string }

func (e *AccountMissingError) Error() string { return e.message }

// NoAccount diz se err é a falta de qualquer conta do servidor do repositório,
// o que ainda permite usar um repositório público.
func NoAccount(err error) bool {
	var missing *AccountMissingError
	return errors.As(err, &missing) && missing.Reason == AccountNone
}

// PickConnection escolhe, entre as contas dadas, a do repositório. É o único
// lugar com essa regra: 1) a do recurso (boundID); 2) a de alcance mais
// específico; 3) a padrão do servidor, ou a única. As regras 2 e 3 só olham as
// contas liberadas para o repositório; a do recurso é conferida depois, por
// Accounts. Na dúvida, recusa. reason é vazio quando houve escolha.
func PickConnection(conns []Connection, boundID, repoURL string) (chosen Connection, reason string) {
	here := []Connection{}
	for _, c := range conns {
		if scm.SameHost(repoURL, c.BaseURL) {
			here = append(here, c)
		}
	}
	if boundID != "" {
		if i := slices.IndexFunc(here, func(c Connection) bool { return c.ID == boundID }); i >= 0 {
			return here[i], ""
		}
		return Connection{}, AccountGone
	}
	if len(here) == 0 {
		return Connection{}, AccountNone
	}
	here = slices.DeleteFunc(here, func(c Connection) bool { return !c.Repositories.Allows(repoURL) })
	if len(here) == 0 {
		return Connection{}, AccountRefused
	}
	best, reach := here, 0
	for _, c := range here {
		switch n := scopeReach(c.Scopes, repoURL); {
		case n > reach:
			best, reach = []Connection{c}, n
		case n == reach && n > 0:
			best = append(best, c)
		}
	}
	if len(best) == 1 {
		return best[0], ""
	}
	defaults := slices.DeleteFunc(slices.Clone(best), func(c Connection) bool { return !c.Default })
	if len(defaults) == 1 {
		return defaults[0], ""
	}
	return Connection{}, AccountAmbiguous
}

// scopeReach é quantos segmentos do caminho do repositório o alcance mais
// específico cobre; 0 se nenhum cobre. "acme" não cobre "acme-interno/api".
func scopeReach(scopes []string, repoURL string) int {
	return prefixReach(scopes, scm.RepoPath(repoURL))
}

// prefixReach é quantos segmentos de name o prefixo mais longo cobre, sem
// diferenciar maiúsculas; 0 se nenhum cobre.
func prefixReach(prefixes []string, name string) int {
	path := strings.Split(strings.ToLower(name), "/")
	reach := 0
	for _, prefix := range prefixes {
		s := strings.Split(strings.ToLower(prefix), "/")
		if len(s) <= len(path) && slices.Equal(s, path[:len(s)]) {
			reach = max(reach, len(s))
		}
	}
	return reach
}

// ConnectionReader é o que a escolha da conta consulta.
type ConnectionReader interface {
	ListConnections(ctx context.Context, ownerID string) ([]Connection, error)
	// TeamConnections são as contas de um time.
	TeamConnections(ctx context.Context, teamID string) ([]Connection, error)
	// PendingImports são as pessoas cujas contas antigas ainda não foram importadas.
	PendingImports(ctx context.Context) ([]string, error)
}

// AccountStore é o que a escolha consulta e onde ela fica guardada.
type AccountStore interface {
	ConnectionReader
	GetUser(ctx context.Context, id string) (User, error)
	OrganizationRepos(ctx context.Context) (RepoRule, error)
	TeamRepos(ctx context.Context, id string) (RepoRule, error)
	GetSandbox(ctx context.Context, id string) (Sandbox, error)
	GetTrigger(ctx context.Context, id string) (Trigger, error)
	SetSandboxConnection(ctx context.Context, id, from, to string) error
	SetTriggerConnection(ctx context.Context, id, from, to string) error
	AppRobots(ctx context.Context) ([]Connection, error)
}

// ConnectionTokens lê o token de uma conta, já renovado se ele vence; vazio se
// não houver um para o mesmo servidor e usuário. O de uma conta por App instalado é uma
// referência, que o conector troca pelo token do repositório a cada operação (scm.References). O erro de uma conta que precisa
// de outra autorização é um AccountMissingError, e o do servidor, um RenewError.
type ConnectionTokens interface {
	ConnectionToken(ctx context.Context, c Connection) (string, error)
}

// Accounts implementa GitAccounts sobre o banco e o cofre.
type Accounts struct {
	store  AccountStore
	tokens ConnectionTokens
	scm    scm.Registry
}

var _ GitAccounts = (*Accounts)(nil)

// NewAccounts cria a escolha de contas. tokens pode ser nil: sem cofre,
// nenhuma conta tem token.
func NewAccounts(store AccountStore, tokens ConnectionTokens, registry scm.Registry) *Accounts {
	return &Accounts{store: store, tokens: tokens, scm: registry}
}

// Connection escolhe a conta da pessoa para o repositório e confere se a
// organização, o time e a conta deixam trabalhar nele.
func (a *Accounts) Connection(ctx context.Context, use RepoUse) (Connection, error) {
	// Antes da conta: um repositório público, sem nenhuma, também precisa estar liberado.
	if err := a.checkRules(ctx, use, nil); err != nil {
		return Connection{}, err
	}
	if use.ConnectionID == "" && use.RepoURL != "" {
		// Sem saber quais eram as contas antigas da pessoa, qualquer escolha
		// automática poderia trocar a identidade. A ordem importa: lida depois,
		// a lista já tem o que a importação trouxe.
		pending, err := a.store.PendingImports(ctx)
		if err != nil {
			return Connection{}, err
		}
		if slices.Contains(pending, use.OwnerID) {
			return Connection{}, fmt.Errorf("%w: as contas conectadas ainda estão sendo importadas; tente de novo em instantes", ErrSecretsUnavailable)
		}
	}
	conns, err := a.store.ListConnections(ctx, use.OwnerID)
	if err != nil {
		return Connection{}, err
	}
	c, reason, err := a.pick(ctx, conns, use)
	if err != nil {
		return Connection{}, err
	}
	// Uma regra sobre com que conta o agente trabalha sozinho (use.Unattended)
	// entra aqui, e em nenhum outro lugar: todo gatilho, agendamento, reserva e
	// sandbox de tarefa passa por este ponto a cada uso.
	switch reason {
	case "":
	case AccountRefused:
		return Connection{}, &RepoDeniedError{RepoLevelConnection, RepoName(use.RepoURL)}
	default:
		if use.ByToken && reason == AccountGone {
			return Connection{}, &AccountMissingError{"", AccountGone, "a conta de código escolhida não é sua; um token de API não usa as contas do time, só as da própria pessoa"}
		}
		if reason == AccountGone && use.TeamID != "" {
			if err := a.ownerStopped(ctx, use); err != nil {
				return Connection{}, err
			}
		}
		return Connection{}, a.missing(reason, use.RepoURL)
	}
	if err := a.checkRules(ctx, use, &c); err != nil {
		return Connection{}, err
	}
	return c, nil
}

// SandboxConnection é a conta com que a sandbox age no repositório dela. A que
// ainda não tem uma fica com a escolhida aqui.
func (a *Accounts) SandboxConnection(ctx context.Context, sb Sandbox) (Connection, error) {
	c, err := a.Connection(ctx, sb.RepoUse())
	if err != nil || sb.ConnectionID != "" {
		return c, err
	}
	err = a.store.SetSandboxConnection(ctx, sb.ID, "", c.ID)
	if errors.Is(err, ErrConflict) { // outro pedido escolheu antes: vale a dele
		if sb, err = a.store.GetSandbox(ctx, sb.ID); err == nil {
			return a.SandboxConnection(ctx, sb)
		}
	}
	if err != nil {
		return Connection{}, err
	}
	return c, nil
}

// SandboxAccount é a conta da sandbox, com o token.
func (a *Accounts) SandboxAccount(ctx context.Context, sb Sandbox) (GitAccount, error) {
	c, err := a.SandboxConnection(ctx, sb)
	if err != nil {
		return GitAccount{}, err
	}
	return a.withToken(ctx, c)
}

// TriggerConnection é a conta com que o gatilho age; ver GitAccounts.
func (a *Accounts) TriggerConnection(ctx context.Context, t Trigger) (Connection, error) {
	c, err := a.Connection(ctx, t.RepoUse())
	if err == nil {
		err = CheckTriggerServer(a.scm, t.Provider, c)
	}
	if err != nil {
		return Connection{}, err
	}
	if t.ConnectionID != "" {
		return c, nil
	}
	err = a.store.SetTriggerConnection(ctx, t.ID, "", c.ID)
	if errors.Is(err, ErrConflict) {
		if t, err = a.store.GetTrigger(ctx, t.ID); err == nil {
			return a.TriggerConnection(ctx, t)
		}
	}
	if err != nil {
		return Connection{}, err
	}
	return c, nil
}

// TriggerAccount é a conta do gatilho, com o token e com quem comanda o agente.
func (a *Accounts) TriggerAccount(ctx context.Context, t Trigger) (GitAccount, error) {
	c, err := a.TriggerConnection(ctx, t)
	if err != nil {
		return GitAccount{}, err
	}
	account, err := a.withToken(ctx, c)
	if err == nil {
		account.Commanders, err = a.Commanders(ctx, t, c)
	}
	return account, err
}

// CheckTriggerServer recusa, num gatilho de repositório, a conta de outro tipo
// de servidor: é na do servidor que manda os eventos que a plataforma confere
// quem comanda o agente.
func CheckTriggerServer(registry scm.Registry, provider string, c Connection) error {
	if p, ok := registry.ByID(provider); ok && c.Provider != p.ID {
		return fmt.Errorf("%w: o gatilho recebe eventos do %s, e a conta escolhida não é de lá", ErrInvalidInput, p.Name)
	}
	return nil
}

// withToken lê o token da conta, que já passou por Connection.
func (a *Accounts) withToken(ctx context.Context, c Connection) (GitAccount, error) {
	token := ""
	if a.tokens != nil {
		var err error
		if token, err = a.tokens.ConnectionToken(ctx, c); err != nil {
			return GitAccount{}, TokenError(err)
		}
	}
	if token == "" {
		return GitAccount{}, TokenMissing(c)
	}
	return GitAccount{Connection: c, Token: token}, nil
}

// RenewError indica que o servidor não renovou o acesso da conta agora. Para quem
// espera, é como o cofre fora do ar: passa, e a conta continua conectada.
type RenewError struct {
	Server string
	Err    error
}

func (e *RenewError) Error() string {
	return "o " + e.Server + " não renovou agora o acesso da conta de código: " + e.Err.Error()
}

func (e *RenewError) Unwrap() error { return e.Err }

func (e *RenewError) Is(target error) bool { return target == ErrSecretsUnavailable }

// TokenError explica a falha de ConnectionTokens: o que não é da conta nem da
// renovação é do cofre.
func TokenError(err error) error {
	var missing *AccountMissingError
	var renewal *RenewError
	if errors.As(err, &missing) || errors.As(err, &renewal) {
		return err
	}
	return fmt.Errorf("%w: lendo o token da conta de código: %w", ErrSecretsUnavailable, err)
}

// TokenMissing é o erro de uma conta sem token no cofre. Não diz o nome da
// conta: a mensagem chega ao time pelo último evento do gatilho.
func TokenMissing(c Connection) error {
	who := "troque o token em Configurações"
	if c.TeamID != "" {
		who = "quem cuida do time pode trocá-lo em Times"
	}
	return &AccountMissingError{c.Provider, AccountTokenMissing, "a conta de código usada aqui está sem um token válido para " + scm.Host(c.BaseURL) + "; " + who}
}

// missing explica à pessoa por que o repositório está sem conta.
func (a *Accounts) missing(reason, repoURL string) error {
	host := scm.Host(repoURL)
	switch reason {
	case AccountGone:
		return &AccountMissingError{"", reason, "a conta de código escolhida aqui foi apagada, é de um time de que o dono saiu ou não é de " + host + "; conecte ou escolha outra conta"}
	case AccountAmbiguous:
		return &AccountMissingError{"", reason, "há mais de uma conta de " + host + " para usar; escolha qual vale neste repositório"}
	}
	var names []string
	for _, p := range a.scm {
		if p.Hosts(repoURL) {
			return &AccountMissingError{p.ID, reason, "conecte sua conta do " + p.Name + " em Configurações"}
		}
		names = append(names, p.Name)
	}
	return &AccountMissingError{"", reason, "nenhuma conta conectada é de " + host + "; conecte o " + strings.Join(names, " ou o ") + " desse endereço em Configurações"}
}

// BindConnection escolhe a conta que um recurso novo passa a usar sempre.
// Sem nenhuma conta do servidor, devolve o valor zero: o repositório pode ser
// público. Mais de uma, sem como decidir, é erro, como o repositório fora das
// listas de quem o usa.
func BindConnection(ctx context.Context, accounts GitAccounts, use RepoUse) (Connection, error) {
	if use.RepoURL == "" {
		if use.ConnectionID != "" {
			return Connection{}, fmt.Errorf("%w: a conta de código só vale com um repositório", ErrInvalidInput)
		}
		return Connection{}, nil
	}
	c, err := accounts.Connection(ctx, use)
	if NoAccount(err) {
		return Connection{}, nil
	}
	return c, err
}
