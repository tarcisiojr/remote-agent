package auth

import (
	"context"
	"crypto/subtle"
	"fmt"
	"net/url"
	"slices"
	"strings"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"

	cp "remote-agents/internal/controlplane"
)

// OIDCConfig descreve o provedor de identidade (Keycloak ou outro IdP OIDC).
type OIDCConfig struct {
	// IssuerURL é o emissor público, como aparece nos tokens.
	IssuerURL string
	// DiscoveryURL é o endereço interno do mesmo emissor, quando o control
	// plane não alcança a URL pública. Vazio usa IssuerURL.
	DiscoveryURL string
	ClientID     string
	ClientSecret string
	RedirectURL  string
	// AdminRole é o papel do IdP que dá acesso de administrador.
	AdminRole string
	// RequireACR e RequireAMR são como em controlplane.LoginProvider.
	RequireACR, RequireAMR []string
}

// OIDC autentica pelo fluxo authorization code do OpenID Connect.
type OIDC struct {
	oauth      oauth2.Config
	verifier   *oidc.IDTokenVerifier
	adminRole  string
	endSession string
	// groupsScope diz que o provedor anuncia o escopo dos grupos.
	groupsScope bool
	acr, amr    []string // o que o token precisa provar
}

// groupsScope é o nome que os provedores costumam dar ao escopo que traz os grupos.
const groupsScope = "groups"

var _ Authenticator = (*OIDC)(nil)

// NewOIDC faz a descoberta do provedor. ctx só limita essa descoberta.
func NewOIDC(ctx context.Context, cfg OIDCConfig) (*OIDC, error) {
	discovery := cfg.IssuerURL
	if cfg.DiscoveryURL != "" && cfg.DiscoveryURL != cfg.IssuerURL {
		// O emissor continua sendo validado: só o endereço da descoberta muda.
		ctx = oidc.InsecureIssuerURLContext(ctx, cfg.IssuerURL)
		discovery = cfg.DiscoveryURL
	}
	provider, err := oidc.NewProvider(ctx, discovery)
	if err != nil {
		return nil, fmt.Errorf("descobrindo o provedor OIDC: %w", err)
	}
	var meta struct {
		EndSession string   `json:"end_session_endpoint"`
		Scopes     []string `json:"scopes_supported"`
	}
	if err := provider.Claims(&meta); err != nil {
		return nil, fmt.Errorf("lendo os metadados do provedor OIDC: %w", err)
	}
	return &OIDC{
		oauth: oauth2.Config{
			ClientID: cfg.ClientID, ClientSecret: cfg.ClientSecret, RedirectURL: cfg.RedirectURL,
			Endpoint: provider.Endpoint(), Scopes: []string{oidc.ScopeOpenID, "profile", "email"},
		},
		verifier:   provider.Verifier(&oidc.Config{ClientID: cfg.ClientID}),
		adminRole:  cfg.AdminRole,
		endSession: meta.EndSession, groupsScope: slices.Contains(meta.Scopes, groupsScope),
		acr: cfg.RequireACR, amr: cfg.RequireAMR,
	}, nil
}

// AuthCodeURL devolve a página de login do provedor.
func (o *OIDC) AuthCodeURL(state, nonce string, groups bool) string {
	ask := o.oauth
	// Pedir um escopo que o provedor não conhece pode fazê-lo recusar o login.
	if groups && o.groupsScope {
		ask.Scopes = append(slices.Clone(ask.Scopes), groupsScope)
	}
	options := []oauth2.AuthCodeOption{oidc.Nonce(nonce)}
	if len(o.acr) > 0 {
		// Sem pedir, muitos provedores nem perguntam o segundo fator. É só um pedido: o que
		// vale é o que vier no token.
		options = append(options, oauth2.SetAuthURLParam("acr_values", strings.Join(o.acr, " ")))
	}
	return ask.AuthCodeURL(state, options...)
}

// Exchange troca o código pelo ID token e valida assinatura, emissor,
// audiência, validade e nonce.
func (o *OIDC) Exchange(ctx context.Context, code, nonce string) (Identity, error) {
	token, err := o.oauth.Exchange(ctx, code)
	if err != nil {
		return Identity{}, fmt.Errorf("%w: troca do código: %v", ErrAuth, err)
	}
	raw, ok := token.Extra("id_token").(string)
	if !ok {
		return Identity{}, fmt.Errorf("%w: resposta sem id_token", ErrAuth)
	}
	idToken, err := o.verifier.Verify(ctx, raw)
	if err != nil {
		return Identity{}, fmt.Errorf("%w: id_token: %v", ErrAuth, err)
	}
	if nonce == "" || subtle.ConstantTimeCompare([]byte(idToken.Nonce), []byte(nonce)) != 1 {
		return Identity{}, fmt.Errorf("%w: nonce não confere", ErrAuth)
	}
	var claims struct {
		Email    string   `json:"email"`
		Name     string   `json:"name"`
		Username string   `json:"preferred_username"`
		Roles    []string `json:"roles"`
		Verified any      `json:"email_verified"` // alguns provedores mandam texto
		Hosted   string   `json:"hd"`
	}
	if err := idToken.Claims(&claims); err != nil {
		return Identity{}, fmt.Errorf("%w: claims: %v", ErrAuth, err)
	}
	var all map[string]any
	if err := idToken.Claims(&all); err != nil {
		return Identity{}, fmt.Errorf("%w: claims: %v", ErrAuth, err)
	}
	if err := o.checkFactor(all); err != nil {
		return Identity{}, err
	}
	id := Identity{Claims: all, Subject: idToken.Subject, Email: claims.Email, Name: claims.Name, Role: cp.RoleDev,
		EmailVerified: claims.Verified == true || claims.Verified == "true", HostedDomain: claims.Hosted}
	if id.Name == "" {
		id.Name = claims.Username
	}
	if o.adminRole != "" && slices.Contains(claims.Roles, o.adminRole) {
		id.Role = cp.RoleAdmin
	}
	return id, nil
}

// ErrSecondFactor indica uma conta válida que entrou no provedor sem o segundo fator exigido.
var ErrSecondFactor = fmt.Errorf("%w: o provedor não confirmou o segundo fator exigido", ErrAuth)

// checkFactor confere o acr e o amr do token. O amr é uma lista (RFC 8176), mas há provedor
// que manda um texto só: vale como lista de um item. Qualquer outro formato não prova nada.
func (o *OIDC) checkFactor(claims map[string]any) error {
	acr, _ := claims["acr"].(string)
	methods, _ := claims["amr"].([]any)
	if one, ok := claims["amr"].(string); ok {
		methods = []any{one}
	}
	used := slices.ContainsFunc(methods, func(m any) bool {
		name, ok := m.(string)
		return ok && slices.Contains(o.amr, name)
	})
	if len(o.acr) > 0 && !slices.Contains(o.acr, acr) || len(o.amr) > 0 && !used {
		// Como vieram, para quem administra saber o que o provedor manda.
		return fmt.Errorf("%w (acr %.60q, amr %.200q)", ErrSecondFactor, fmt.Sprint(claims["acr"]), fmt.Sprint(claims["amr"]))
	}
	return nil
}

// LogoutURL encerra também a sessão no provedor, voltando para postLogout.
func (o *OIDC) LogoutURL(postLogout string) string {
	if o.endSession == "" {
		return ""
	}
	return o.endSession + "?" + url.Values{
		"client_id":                {o.oauth.ClientID},
		"post_logout_redirect_uri": {postLogout},
	}.Encode()
}
