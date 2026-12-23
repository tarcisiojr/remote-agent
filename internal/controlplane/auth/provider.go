package auth

import (
	"context"
	"fmt"
	"slices"
	"strings"

	cp "remote-agents/internal/controlplane"
)

// ErrNotAllowed indica uma conta válida no provedor, mas sem acesso aqui.
var ErrNotAllowed = fmt.Errorf("%w: conta não autorizada", ErrAuth)

// Registered é um provedor cadastrado pela interface: um OIDC que só aceita as
// contas liberadas pelo administrador.
type Registered struct {
	*OIDC
	provider cp.LoginProvider
}

// NewRegistered prepara o login por um provedor cadastrado, lendo os endereços
// dele. discovery troca o endereço da descoberta nos testes; vazio usa o dele.
func NewRegistered(ctx context.Context, p cp.LoginProvider, secret, redirectURL, discovery string) (*Registered, error) {
	o, err := NewOIDC(ctx, OIDCConfig{
		IssuerURL: p.IssuerURL, DiscoveryURL: discovery, ClientID: p.ClientID, ClientSecret: secret,
		RedirectURL: redirectURL, AdminRole: p.AdminRole, RequireACR: p.RequireACR, RequireAMR: p.RequireAMR,
	})
	if err != nil {
		return nil, err
	}
	return &Registered{OIDC: o, provider: p}, nil
}

// Exchange confere a conta e a lista de liberados.
func (r *Registered) Exchange(ctx context.Context, code, nonce string) (Identity, error) {
	id, err := r.OIDC.Exchange(ctx, code, nonce)
	if err != nil {
		return Identity{}, err
	}
	if !r.allowed(id) {
		return Identity{}, ErrNotAllowed
	}
	// Dois provedores podem usar o mesmo identificador para pessoas diferentes.
	id.Subject = r.provider.ID + "|" + id.Subject
	if r.provider.AdminRole == "" {
		id.Role = "" // o papel fica por conta da lista de pessoas
	}
	return id, nil
}

// allowed só confia em e-mail verificado. No Google, o domínio vem de "hd": uma
// conta pessoal pode ter um e-mail da empresa sem pertencer a ela.
func (r *Registered) allowed(id Identity) bool {
	if len(r.provider.Allowed) == 0 {
		return true
	}
	email := strings.ToLower(id.Email)
	if !id.EmailVerified || email == "" {
		return false
	}
	domain := email[strings.LastIndex(email, "@")+1:]
	if r.provider.Kind == cp.LoginGoogle {
		domain = strings.ToLower(id.HostedDomain)
	}
	return slices.Contains(r.provider.Allowed, email) || domain != "" && slices.Contains(r.provider.Allowed, domain)
}

// LogoutURL é vazia: sair daqui não encerra a conta da pessoa no provedor.
func (r *Registered) LogoutURL(string) string { return "" }
