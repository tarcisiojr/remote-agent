package controlplane

import "strings"

// Tipos de provedor de login cadastrados pela interface.
const (
	LoginGoogle = "google"
	LoginOIDC   = "oidc"

	// LocalPrefix começa o Subject das contas próprias.
	LocalPrefix = "local|"
	// LoginProviderPrefix começa o ID dos provedores cadastrados pela interface.
	LoginProviderPrefix = "idp-"
)

// LoginProvider é uma forma de entrar cadastrada pelo administrador.
type LoginProvider struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Kind      string `json:"kind"`
	IssuerURL string `json:"issuerUrl"`
	ClientID  string `json:"clientId"`
	// Allowed são os domínios e e-mails aceitos. Obrigatório no Google, em que
	// qualquer pessoa tem conta; nos demais, vazio aceita todos do provedor.
	Allowed []string `json:"allowed"`
	// AdminRole é o papel do provedor que dá acesso de administrador; vazio
	// deixa o papel por conta da lista de pessoas.
	AdminRole string `json:"adminRole"`
	Enabled   bool   `json:"enabled"`
}

// IsLocal informa se a conta é da própria plataforma (com senha).
func (u User) IsLocal() bool { return strings.HasPrefix(u.Subject, LocalPrefix) }
