package gitlab

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"remote-agents/internal/controlplane/scm"
)

// OAuthScopes são os escopos que a plataforma pede: api, para MRs, issues e
// quadros, e write_repository, para o git por HTTPS.
const OAuthScopes = "api write_repository"

var _ scm.OAuth = (*Client)(nil)

// AuthorizeURL é a página do GitLab em que a pessoa autoriza a aplicação.
func (c *Client) AuthorizeURL(app scm.App, state, challenge string) string {
	return scm.AuthorizeQuery(app, "/oauth/authorize", OAuthScopes, state, challenge)
}

// Exchange troca o código da autorização pelos tokens.
func (c *Client) Exchange(ctx context.Context, app scm.App, code, verifier string) (scm.Grant, error) {
	return c.api.RequestGrant(ctx, app, "/oauth/token", map[string]string{"grant_type": "authorization_code", "code": code, "code_verifier": verifier})
}

// Renew gasta o token de renovação.
func (c *Client) Renew(ctx context.Context, app scm.App, refresh string) (scm.Grant, error) {
	return c.api.RequestGrant(ctx, app, "/oauth/token", map[string]string{"grant_type": "refresh_token", "refresh_token": refresh})
}

// Revoke invalida os dois tokens: o GitLab não documenta que um leve o outro.
func (c *Client) Revoke(ctx context.Context, app scm.App, g scm.Grant, _ bool) error {
	var errs []error
	for _, token := range []string{g.Refresh, g.Access} {
		errs = append(errs, c.api.Post(ctx, app, "/oauth/revoke", map[string]string{"client_id": app.ClientID, "client_secret": app.Secret, "token": token}))
	}
	return errors.Join(errs...)
}

// oauthScopes são os escopos de um token do OAuth.
func (c *Client) oauthScopes(ctx context.Context, base, token string) ([]string, error) {
	var info struct {
		Scope []string `json:"scope"`
	}
	err := c.api.Do(ctx, http.MethodGet, strings.TrimRight(base, "/")+"/oauth/token/info", headers(token), nil, &info)
	return info.Scope, err
}
