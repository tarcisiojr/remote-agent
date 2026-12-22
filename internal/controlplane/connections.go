package controlplane

import (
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

// Connection é uma conta de uma pessoa num servidor de código. O token fica só
// no cofre, em um caminho do ID, e nunca sai do control plane.
type Connection struct {
	ID       string `json:"id"`
	OwnerID  string `json:"-"`
	Provider string `json:"provider"`
	Name     string `json:"name"` // escolhido pela pessoa, sem repetir
	BaseURL  string `json:"baseUrl"`
	Username string `json:"username"` // o dono do token no servidor
	// Scopes são os grupos ou organizações para os quais a conta é a preferida,
	// como "acme" ou "acme/plataforma". Não limitam o que o token alcança.
	Scopes []string `json:"scopes"`
	// Default é a conta usada no servidor quando nenhum alcance decide.
	Default   bool      `json:"default"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// ConnectionLimitError é a recusa de uma conta além de limit.
func ConnectionLimitError(limit int) error {
	return fmt.Errorf("%w: limite de %d contas conectadas por pessoa", ErrConflict, limit)
}

// GitAccount é uma conta com o token, pronta para uso.
type GitAccount struct {
	Connection
	Token string
}

// GitAccounts decide qual conta da pessoa um repositório usa. connectionID é a
// conta escolhida para o recurso; vazio, vale a regra automática. Sem conta, o
// erro é um AccountMissingError.
type GitAccounts interface {
	// Connection escolhe a conta sem ler o cofre.
	Connection(ctx context.Context, ownerID, connectionID, repoURL string) (Connection, error)
	// TriggerConnection é a conta com que o gatilho age. O que ainda não tem
	// uma fica com a escolhida aqui: a identidade dele não muda mais sozinha.
	TriggerConnection(ctx context.Context, t Trigger) (Connection, error)
	// TriggerAccount é a mesma conta, com o token.
	TriggerAccount(ctx context.Context, t Trigger) (GitAccount, error)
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

// PickConnection escolhe, entre as contas da pessoa, a do repositório. É o
// único lugar com essa regra: 1) a do recurso (boundID); 2) a de alcance mais
// específico; 3) a padrão do servidor, ou a única. Na dúvida, recusa. reason é
// vazio quando houve escolha.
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
	path := strings.Split(strings.ToLower(scm.RepoPath(repoURL)), "/")
	reach := 0
	for _, scope := range scopes {
		s := strings.Split(strings.ToLower(scope), "/")
		if len(s) <= len(path) && slices.Equal(s, path[:len(s)]) {
			reach = max(reach, len(s))
		}
	}
	return reach
}

// ConnectionReader é o que a escolha da conta consulta.
type ConnectionReader interface {
	ListConnections(ctx context.Context, ownerID string) ([]Connection, error)
	// PendingImports são as pessoas cujas contas antigas ainda não foram importadas.
	PendingImports(ctx context.Context) ([]string, error)
}

// AccountStore é o que a escolha consulta e onde ela fica guardada.
type AccountStore interface {
	ConnectionReader
	GetSandbox(ctx context.Context, id string) (Sandbox, error)
	GetTrigger(ctx context.Context, id string) (Trigger, error)
	SetSandboxConnection(ctx context.Context, id, from, to string) error
	SetTriggerConnection(ctx context.Context, id, from, to string) error
}

// ConnectionTokens lê do cofre o token de uma conta; vazio se não houver um
// gravado para o mesmo servidor e usuário.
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

// Connection escolhe a conta da pessoa para o repositório.
func (a *Accounts) Connection(ctx context.Context, ownerID, connectionID, repoURL string) (Connection, error) {
	if connectionID == "" && repoURL != "" {
		// Sem saber quais eram as contas antigas da pessoa, qualquer escolha
		// automática poderia trocar a identidade. A ordem importa: lida depois,
		// a lista já tem o que a importação trouxe.
		pending, err := a.store.PendingImports(ctx)
		if err != nil {
			return Connection{}, err
		}
		if slices.Contains(pending, ownerID) {
			return Connection{}, fmt.Errorf("%w: as contas conectadas ainda estão sendo importadas; tente de novo em instantes", ErrSecretsUnavailable)
		}
	}
	conns, err := a.store.ListConnections(ctx, ownerID)
	if err != nil {
		return Connection{}, err
	}
	c, reason := PickConnection(conns, connectionID, repoURL)
	if reason != "" {
		return Connection{}, a.missing(reason, repoURL)
	}
	return c, nil
}

// SandboxConnection é a conta com que a sandbox age no repositório dela. A que
// ainda não tem uma fica com a escolhida aqui.
func (a *Accounts) SandboxConnection(ctx context.Context, sb Sandbox) (Connection, error) {
	c, err := a.Connection(ctx, sb.OwnerID, sb.ConnectionID, sb.RepoURL)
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
	c, err := a.Connection(ctx, t.OwnerID, t.ConnectionID, t.RepoURL)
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

// TriggerAccount é a conta do gatilho, com o token.
func (a *Accounts) TriggerAccount(ctx context.Context, t Trigger) (GitAccount, error) {
	c, err := a.TriggerConnection(ctx, t)
	if err != nil {
		return GitAccount{}, err
	}
	return a.withToken(ctx, c)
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

// withToken lê o token da conta.
func (a *Accounts) withToken(ctx context.Context, c Connection) (GitAccount, error) {
	token := ""
	if a.tokens != nil {
		var err error
		if token, err = a.tokens.ConnectionToken(ctx, c); err != nil {
			return GitAccount{}, fmt.Errorf("%w: lendo o token da conta de código: %w", ErrSecretsUnavailable, err)
		}
	}
	if token == "" {
		return GitAccount{}, TokenMissing(c)
	}
	return GitAccount{Connection: c, Token: token}, nil
}

// TokenMissing é o erro de uma conta sem token no cofre. Não diz o nome da
// conta: a mensagem chega ao time pelo último evento do gatilho.
func TokenMissing(c Connection) error {
	return &AccountMissingError{c.Provider, AccountTokenMissing, "a conta de código usada aqui está sem um token válido para " + scm.Host(c.BaseURL) + "; troque o token em Configurações"}
}

// missing explica à pessoa por que o repositório está sem conta.
func (a *Accounts) missing(reason, repoURL string) error {
	host := scm.Host(repoURL)
	switch reason {
	case AccountGone:
		return &AccountMissingError{"", reason, "a conta de código escolhida aqui foi apagada ou não é de " + host + "; conecte ou escolha outra conta"}
	case AccountAmbiguous:
		return &AccountMissingError{"", reason, "você tem mais de uma conta de " + host + "; escolha qual usar neste repositório"}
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
// público. Mais de uma, sem como decidir, é erro.
func BindConnection(ctx context.Context, accounts GitAccounts, ownerID, connectionID, repoURL string) (Connection, error) {
	if repoURL == "" {
		if connectionID != "" {
			return Connection{}, fmt.Errorf("%w: a conta de código só vale com um repositório", ErrInvalidInput)
		}
		return Connection{}, nil
	}
	c, err := accounts.Connection(ctx, ownerID, connectionID, repoURL)
	if NoAccount(err) {
		return Connection{}, nil
	}
	return c, err
}
