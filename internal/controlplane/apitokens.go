package controlplane

import (
	"context"
	"strings"
	"time"
)

// APITokenPrefix começa todo token de API, para que um detector de segredos o
// reconheça num texto.
const APITokenPrefix = "rat_"

// APIToken é um token pessoal da API. O valor só existe na resposta da criação:
// aqui ficam o que o descreve e o fim dele, para a pessoa saber qual é.
type APIToken struct {
	ID         string    `json:"id"`
	OwnerID    string    `json:"ownerId"`
	Owner      string    `json:"owner"`
	OwnerEmail string    `json:"ownerEmail"`
	Name       string    `json:"name"`
	Scopes     []Scope   `json:"scopes"`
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
}

// DefaultAPITokenPolicy vale até o administrador escolher outra: desligados.
var DefaultAPITokenPolicy = APITokenPolicy{MaxDays: 90}

// Expiry é quando o token vence sob estas regras.
func (p APITokenPolicy) Expiry(t APIToken) time.Time {
	if limit := t.CreatedAt.AddDate(0, 0, p.MaxDays); limit.Before(t.ExpiresAt) {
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

// APITokenFrom tira o token de API de um cabeçalho Authorization; ok é falso se
// ele traz outra coisa.
func APITokenFrom(authorization string) (token string, ok bool) {
	scheme, token, _ := strings.Cut(strings.TrimSpace(authorization), " ")
	token = strings.TrimSpace(token)
	return token, strings.EqualFold(scheme, "Bearer") && strings.HasPrefix(token, APITokenPrefix)
}
