package mcpauth

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/scm"
)

// offline é o escopo com que um servidor OpenID Connect dá a renovação.
const offline = "offline_access"

// ClientName é como a plataforma se apresenta ao servidor de autorização.
const ClientName = "Remote Agents"

// Document é o documento que descreve a plataforma a quem aceita o endereço dele como client.
type Document struct {
	ID        string   `json:"client_id,omitempty"`
	Name      string   `json:"client_name"`
	Redirects []string `json:"redirect_uris"`
	Grants    []string `json:"grant_types"`
	Responses []string `json:"response_types"`
	Method    string   `json:"token_endpoint_auth_method"`
	Kind      string   `json:"application_type"`
}

// Describe monta o documento; id é o endereço dele, vazio num cadastro.
func Describe(id, callback, method string) Document {
	kind := "web"
	if strings.HasPrefix(callback, "http://") { // só o ambiente local
		kind = "native"
	}
	return Document{
		ID: id, Name: ClientName, Redirects: []string{callback}, Grants: []string{"authorization_code", "refresh_token"},
		Responses: []string{"code"}, Method: method, Kind: kind,
	}
}

// Given completa um client que alguém cadastrou à mão no servidor de autorização.
func (l Login) Given(app cp.MCPApp) cp.MCPApp {
	app.Issuer, app.Method = l.Issuer, method(app.Secret, l.methods)
	return app
}

// NewApp cadastra a plataforma no servidor de autorização (RFC 7591).
func (c *Client) NewApp(ctx context.Context, l Login, callback string) (cp.MCPApp, error) {
	want := method("um segredo", l.methods)
	if slices.Contains(l.methods, MethodNone) {
		want = MethodNone
	}
	body, err := json.Marshal(Describe("", callback, want))
	if err != nil {
		return cp.MCPApp{}, err
	}
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, l.Register, bytes.NewReader(body))
	if err != nil {
		return cp.MCPApp{}, ErrMetadata
	}
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Accept", "application/json")
	var got struct {
		ID      string `json:"client_id"`
		Secret  string `json:"client_secret"`
		Method  string `json:"token_endpoint_auth_method"`
		Expires int64  `json:"client_secret_expires_at"`
	}
	status, _, err := c.send(c.post, r, &got)
	if err != nil && !errors.Is(err, ErrReply) {
		return cp.MCPApp{}, err
	}
	if err != nil || status != http.StatusCreated && status != http.StatusOK || !printable(got.ID) || got.Secret != "" && !printable(got.Secret) {
		return cp.MCPApp{}, ErrRegistration
	}
	app := cp.MCPApp{ID: got.ID, Secret: got.Secret, Issuer: l.Issuer, Callback: callback, Method: got.Method}
	if app.Secret == "" {
		app.Method = MethodNone
	} else if app.Method != MethodBasic && app.Method != MethodPost {
		app.Method = method(app.Secret, l.methods)
	}
	if got.Expires > 0 && app.Secret != "" {
		app.ExpiresAt = time.Unix(got.Expires, 0).UTC()
	}
	return app, nil
}

// AuthorizeURL é a página em que a pessoa autoriza.
func (l Login) AuthorizeURL(app cp.MCPApp, callback, state, verifier string, scopes []string) string {
	u, _ := url.Parse(l.Authorize)
	q := u.Query()
	for name, value := range map[string]string{
		"response_type": "code", "client_id": app.ID, "redirect_uri": callback, "state": state, "resource": l.Resource,
		"code_challenge": scm.Challenge(verifier), "code_challenge_method": "S256",
	} {
		q.Set(name, value)
	}
	if len(scopes) > 0 {
		q.Set("scope", strings.Join(scopes, " "))
	}
	u.RawQuery = q.Encode()
	return u.String()
}

// Asks são as permissões a pedir: as de quem cuida do servidor ou, sem elas, as que ele diz
// precisar, com as que já faltaram.
func (l Login) Asks(chosen, wanted []string) []string {
	if len(chosen) > 0 {
		return chosen
	}
	out := cp.CleanMCPScopes(append(slices.Clone(l.Scopes), wanted...))
	if l.Offline && !slices.Contains(out, offline) {
		out = append(out, offline)
	}
	return out
}

// Tokens é o que o servidor deu.
type Tokens struct {
	Access, Refresh string
	// Life é quanto o acesso vale; zero, o servidor não disse.
	Life time.Duration
	// Scopes é o que ele liberou, se for diferente do pedido.
	Scopes []string
}

// Exchange troca o código da volta pelos tokens.
func (c *Client) Exchange(ctx context.Context, l Login, app cp.MCPApp, callback, code, verifier string) (Tokens, error) {
	return c.tokens(ctx, l.Token, app, url.Values{
		"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {callback}, "code_verifier": {verifier}, "resource": {l.Resource},
	})
}

// Renew troca o token de renovação, que em muitos servidores vale uma vez só.
func (c *Client) Renew(ctx context.Context, app cp.MCPApp, g cp.MCPGrant) (Tokens, error) {
	return c.tokens(ctx, g.TokenURL, app, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {g.Refresh}, "resource": {g.Resource}})
}

// maxLife é o maior prazo de um acesso que se acredita.
const maxLife = 366 * 24 * 60 * 60

func (c *Client) tokens(ctx context.Context, address string, app cp.MCPApp, values url.Values) (Tokens, error) {
	var got struct {
		Access  string  `json:"access_token"`
		Refresh string  `json:"refresh_token"`
		Type    string  `json:"token_type"`
		Expires float64 `json:"expires_in"`
		Scope   string  `json:"scope"`
		Error   string  `json:"error"`
	}
	status, err := c.form(ctx, address, app, values, &got)
	switch {
	case err != nil:
		return Tokens{}, err
	case got.Error == "invalid_grant":
		return Tokens{}, ErrRefused
	case got.Error == "invalid_client", got.Error == "unauthorized_client":
		return Tokens{}, ErrApp
	case status != http.StatusOK, !strings.EqualFold(got.Type, "bearer"), !printable(got.Access), got.Refresh != "" && !printable(got.Refresh):
		return Tokens{}, ErrReply
	}
	return Tokens{
		Access: got.Access, Refresh: got.Refresh, Scopes: cp.CleanMCPScopes(strings.Fields(got.Scope)),
		Life: time.Duration(min(max(got.Expires, 0), maxLife)) * time.Second,
	}, nil
}

// printable diz se o valor cabe num cabeçalho e no cofre, sem espaço nem controle.
func printable(s string) bool {
	return s != "" && len(s) <= maxSecret && !strings.ContainsFunc(s, func(r rune) bool { return r <= ' ' || r > '~' })
}

const maxSecret = 8 << 10

// Revoke encerra os tokens no servidor (RFC 7009): o de renovação primeiro, que costuma levar
// o outro. Uma falha num não impede o outro.
func (c *Client) Revoke(ctx context.Context, app cp.MCPApp, g cp.MCPGrant) error {
	var failed error
	for _, one := range [][2]string{{g.Refresh, "refresh_token"}, {g.Access, "access_token"}} {
		if one[0] == "" {
			continue
		}
		status, err := c.form(ctx, g.RevokeURL, app, url.Values{"token": {one[0]}, "token_type_hint": {one[1]}}, nil)
		if err == nil && status != http.StatusOK && status != http.StatusNoContent {
			err = ErrReply
		}
		failed = cmp.Or(failed, err)
	}
	return failed
}
