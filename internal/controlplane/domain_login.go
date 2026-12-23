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
	// RequireACR e RequireAMR são os valores de acr e de amr que provam, no ID token, que a
	// pessoa usou um segundo fator no provedor. De cada lista preenchida, o token precisa
	// trazer ao menos um; vazias, nada é exigido.
	RequireACR []string `json:"requireAcr"`
	RequireAMR []string `json:"requireAmr"`
	Enabled    bool     `json:"enabled"`
}

// IsLocal informa se a conta é da própria plataforma (com senha).
func (u User) IsLocal() bool { return strings.HasPrefix(u.Subject, LocalPrefix) }

// Origin é por onde a conta entra: "local", SSOProvider ou o ID do provedor cadastrado.
func (u User) Origin() string {
	if u.IsLocal() {
		return "local"
	}
	if id, _, ok := strings.Cut(u.Subject, "|"); ok && strings.HasPrefix(id, LoginProviderPrefix) {
		return id
	}
	return SSOProvider
}

// SubjectIn é o Subject de quem tem este sub no provedor; vazio, se ele seria o de uma conta
// de outra origem. O sub do SSO da instalação é guardado sem prefixo: sem esta conferência,
// quem fala por ele alcançaria uma conta com senha ou de outro provedor.
func SubjectIn(provider, sub string) string {
	subject := sub
	if provider != SSOProvider {
		subject = provider + "|" + sub
	}
	if sub == "" || (User{Subject: subject}).Origin() != provider {
		return ""
	}
	return subject
}
