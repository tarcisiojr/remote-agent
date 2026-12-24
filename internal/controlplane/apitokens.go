package controlplane

import (
	"context"
	"fmt"
	"regexp"
	"time"
)

// APITokenPrefix começa todo token de API, para que um detector de segredos o
// reconheça num texto.
const APITokenPrefix = "rat_"

// APIToken é um token pessoal da API. O valor só existe na resposta da criação:
// aqui ficam o que o descreve e o fim dele, para a pessoa saber qual é.
type APIToken struct {
	ID         string  `json:"id"`
	OwnerID    string  `json:"ownerId"`
	Owner      string  `json:"owner"`
	OwnerEmail string  `json:"ownerEmail"`
	Name       string  `json:"name"`
	Scopes     []Scope `json:"scopes"`
	// OwnerLocal e OwnerLogin dizem como e quando o dono entrou (NeedsLogin).
	OwnerLocal bool      `json:"-"`
	OwnerLogin time.Time `json:"-"`
	Hint       string    `json:"hint"` // os 4 últimos caracteres
	CreatedAt  time.Time `json:"createdAt"`
	ExpiresAt  time.Time `json:"expiresAt"`
	// LastUsedAt tem minutos de folga: não é gravado a cada pedido.
	LastUsedAt time.Time `json:"lastUsedAt,omitzero"`
}

// Resource descreve o token para a autorização.
func (t APIToken) Resource() Resource { return Resource{OwnerID: t.OwnerID} }

// APITokenPolicy são as regras da organização para os tokens de API.
type APITokenPolicy struct {
	// Enabled deixa criar e usar tokens. Desligar recusa todos na hora, sem
	// apagar nenhum.
	Enabled bool `json:"enabled"`
	// MaxDays é a maior validade de um token, em dias, contada da criação. Vale
	// também para os que já existem.
	MaxDays int `json:"maxDays"`
	// LoginDays é de quantos em quantos dias o dono precisa entrar na plataforma
	// para os tokens dele e a conversa pelo chat valerem; 0 não exige. O chat o segue
	// mesmo com Enabled desligado. Só conta para quem entra por um
	// provedor de login: quem saiu dele não entra mais, e a plataforma não fica
	// sabendo de outro jeito. As contas com senha se bloqueiam aqui mesmo.
	LoginDays int `json:"loginDays"`
}

// DefaultAPITokenPolicy vale até o administrador escolher outra: desligados.
var DefaultAPITokenPolicy = APITokenPolicy{MaxDays: 90, LoginDays: 30}

// maxTokenDays é o teto dos prazos que a organização pode escolher.
const maxTokenDays = 365

// Check confere os valores.
func (p APITokenPolicy) Check() error {
	if p.MaxDays < 1 || p.MaxDays > maxTokenDays {
		return fmt.Errorf("%w: a validade máxima vai de 1 a %d dias", ErrInvalidInput, maxTokenDays)
	}
	if p.LoginDays < 0 || p.LoginDays > maxTokenDays {
		return fmt.Errorf("%w: o prazo para entrar de novo vai de 1 a %d dias, ou 0 para não exigir", ErrInvalidInput, maxTokenDays)
	}
	return nil
}

// NeedsLogin diz se o token espera o dono entrar de novo.
func (p APITokenPolicy) NeedsLogin(t APIToken, now time.Time) bool {
	return p.stale(t.OwnerLocal, t.OwnerLogin, now)
}

// Stale diz se faz tempo demais que a pessoa não entra, para o que age por ela sem o login.
func (p APITokenPolicy) Stale(u User, now time.Time) bool {
	return p.stale(u.IsLocal(), u.LastLoginAt, now)
}

func (p APITokenPolicy) stale(local bool, login, now time.Time) bool {
	return p.LoginDays > 0 && !local && !now.Before(login.Add(time.Duration(p.LoginDays)*24*time.Hour))
}

// Expiry é quando o token vence sob estas regras. A conta é em UTC: no fuso de
// quem lê o banco, a mudança de horário de verão mexeria no fim.
func (p APITokenPolicy) Expiry(t APIToken) time.Time {
	if limit := t.CreatedAt.UTC().AddDate(0, 0, p.MaxDays); limit.Before(t.ExpiresAt) {
		return limit
	}
	return t.ExpiresAt
}

// APITokenStore guarda os tokens de API e as regras deles. Do valor, guarda só
// o hash.
type APITokenStore interface {
	// APITokenPolicy devolve DefaultAPITokenPolicy se ninguém escolheu outra.
	APITokenPolicy(ctx context.Context) (APITokenPolicy, error)
	SetAPITokenPolicy(ctx context.Context, p APITokenPolicy) error
	// CreateAPIToken devolve ErrConflict se a pessoa já tem um token com o nome
	// ou já tem limit tokens. A conferência e a criação são uma coisa só.
	CreateAPIToken(ctx context.Context, t APIToken, secret string, limit int) error
	// FindAPIToken devolve o token de valor secret, mesmo vencido.
	FindAPIToken(ctx context.Context, secret string) (APIToken, error)
	GetAPIToken(ctx context.Context, id string) (APIToken, error)
	// ListAPITokens traz os da pessoa, o mais novo primeiro; ownerID vazio traz
	// os de todos.
	ListAPITokens(ctx context.Context, ownerID string) ([]APIToken, error)
	// SetAPITokenUsed grava o último uso.
	SetAPITokenUsed(ctx context.Context, id string, at time.Time) error
	DeleteAPIToken(ctx context.Context, id string) error
}

// apiTokenIn acha o token no cabeçalho. O que vem antes não pode ser parte de
// outra credencial, como um JWT que tenha "rat_" no meio.
var apiTokenIn = regexp.MustCompile(`(?:^|[^A-Za-z0-9_.+/-])(` + APITokenPrefix + `\S*)`)

// APITokenFrom tira o token de API de um cabeçalho Authorization; ok é falso se
// ele traz outra coisa. O esquema não importa: um token escrito com "Token" ou
// separado por tabulação continua sendo um token, e nunca a vez do cookie.
func APITokenFrom(authorization string) (token string, ok bool) {
	m := apiTokenIn.FindStringSubmatch(authorization)
	if m == nil {
		return "", false
	}
	return m[1], true
}
