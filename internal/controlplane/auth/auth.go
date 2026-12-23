// Package auth autentica usuários no control plane: OIDC (SSO corporativo,
// ex.: Keycloak) ou um modo de desenvolvimento com usuário fixo.
package auth

import (
	"context"
	"errors"
	"net/url"

	cp "remote-agents/internal/controlplane"
)

// ErrAuth indica falha na autenticação (código inválido, token recusado…).
var ErrAuth = errors.New("falha na autenticação")

// Identity é quem o provedor de identidade diz que o usuário é.
type Identity struct {
	Subject string
	Email   string
	Name    string
	// Role vazio deixa o papel por conta da plataforma.
	Role cp.Role
	// EmailVerified e HostedDomain (Google) servem para decidir quem pode entrar.
	EmailVerified bool
	HostedDomain  string
	// Claims são todos os campos do token do provedor, já conferido.
	Claims map[string]any
}

// Authenticator conduz o fluxo de login.
type Authenticator interface {
	// AuthCodeURL devolve para onde mandar o navegador para fazer login. groups pede também
	// os grupos da pessoa, se o provedor diz que os dá por um escopo próprio.
	AuthCodeURL(state, nonce string, groups bool) string
	// Exchange troca o código recebido no callback pela identidade do usuário.
	Exchange(ctx context.Context, code, nonce string) (Identity, error)
	// LogoutURL devolve a URL de logout no provedor (vazia se não houver).
	LogoutURL(postLogout string) string
}

// Dev é o autenticador do ambiente local: qualquer login vira o mesmo usuário.
// Nunca deve ser usado fora do desenvolvimento local.
type Dev struct {
	CallbackPath string
	Identity     Identity
}

// NewDev cria o autenticador de desenvolvimento.
func NewDev(callbackPath string) *Dev {
	return &Dev{
		CallbackPath: callbackPath,
		Identity:     Identity{Subject: "dev|local", Email: "dev@localhost", Name: "Dev Local", Role: cp.RoleAdmin},
	}
}

func (d *Dev) AuthCodeURL(state, _ string, _ bool) string {
	return d.CallbackPath + "?" + url.Values{"code": {"dev"}, "state": {state}}.Encode()
}

func (d *Dev) Exchange(_ context.Context, code, _ string) (Identity, error) {
	if code != "dev" {
		return Identity{}, ErrAuth
	}
	return d.Identity, nil
}

func (d *Dev) LogoutURL(string) string { return "" }
