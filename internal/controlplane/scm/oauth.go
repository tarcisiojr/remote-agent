package scm

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

// App é a aplicação que quem administra cadastrou num servidor de código, para
// as pessoas conectarem a conta sem colar um token.
type App struct {
	BaseURL  string
	ClientID string
	Secret   string
	// Callback é o endereço da plataforma para onde o servidor devolve a pessoa.
	Callback string
}

// Grant são os tokens de uma autorização. Renovar gasta o Refresh e, com ele, o
// Access anterior.
type Grant struct {
	Access  string
	Refresh string
	// ExpiresIn é quanto o Access ainda vale.
	ExpiresIn time.Duration
}

// OAuth é como um servidor autoriza a plataforma a agir por uma pessoa.
type OAuth interface {
	// AuthorizeURL é a página do servidor em que a pessoa autoriza.
	AuthorizeURL(app App, state, challenge string) string
	// Exchange troca o código da autorização pelos tokens.
	Exchange(ctx context.Context, app App, code, verifier string) (Grant, error)
	// Renew gasta o token de renovação e devolve os tokens novos.
	Renew(ctx context.Context, app App, refresh string) (Grant, error)
	// Revoke invalida os tokens no servidor. everywhere encerra a autorização
	// inteira da pessoa, onde o servidor distingue uma coisa da outra.
	Revoke(ctx context.Context, app App, g Grant, everywhere bool) error
}

var (
	// ErrGrantRefused indica que o servidor não aceita mais a autorização: repetir
	// não resolve, e a pessoa precisa autorizar de novo.
	ErrGrantRefused = errors.New("a autorização não vale mais")
	// ErrAppRefused indica que o servidor recusou a aplicação, e não a pessoa.
	ErrAppRefused = errors.New("o servidor recusou o id ou o segredo da aplicação")
	// ErrNoExpiry indica uma aplicação que emite tokens sem validade.
	ErrNoExpiry = errors.New("a aplicação emite tokens que não vencem; ligue a expiração dos tokens de usuário nela")
)

// Challenge é o desafio S256 do PKCE para o verifier (RFC 7636).
func Challenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// AuthorizeQuery monta a página de autorização com o que os servidores têm em comum.
func AuthorizeQuery(app App, path, scope, state, challenge string) string {
	return app.BaseURL + path + "?" + url.Values{
		"client_id": {app.ClientID}, "redirect_uri": {app.Callback}, "response_type": {"code"}, "scope": {scope},
		"state": {state}, "code_challenge": {challenge}, "code_challenge_method": {"S256"},
	}.Encode()
}

// Códigos de erro do OAuth, dos dois servidores.
var (
	refusedGrants = []string{"invalid_grant", "bad_refresh_token", "bad_verification_code"}
	refusedApps   = []string{"invalid_client", "unauthorized_client", "incorrect_client_credentials", "redirect_uri_mismatch"}
)

// RequestGrant pede tokens em path. O erro nunca traz o corpo da resposta: só o
// código, entre os conhecidos.
func (c *Caller) RequestGrant(ctx context.Context, app App, path string, form map[string]string) (Grant, error) {
	body := map[string]string{"client_id": app.ClientID, "client_secret": app.Secret, "redirect_uri": app.Callback}
	for k, v := range form {
		body[k] = v
	}
	var out struct {
		Access    string `json:"access_token"`
		Refresh   string `json:"refresh_token"`
		ExpiresIn int64  `json:"expires_in"`
		Error     string `json:"error"` // o GitHub responde 200 também na recusa
	}
	header := http.Header{}
	header.Set("Accept", "application/json")
	err := c.post(ctx, app.BaseURL+path, header, body, &out)
	var failed *HTTPError
	if errors.As(err, &failed) {
		out.Error = cmp.Or(out.Error, failed.Code)
	}
	switch {
	case slices.Contains(refusedGrants, out.Error):
		return Grant{}, ErrGrantRefused
	case slices.Contains(refusedApps, out.Error):
		return Grant{}, ErrAppRefused
	case failed != nil:
		// Sem o status como erro: ninguém pode tomar isto por recusa do token da conta.
		return Grant{}, fmt.Errorf("o servidor respondeu %d à troca de tokens", failed.Status)
	case err != nil:
		return Grant{}, err
	case out.Error != "" || out.Access == "":
		return Grant{}, errors.New("o servidor respondeu sem os tokens")
	}
	g := Grant{Access: out.Access, Refresh: out.Refresh, ExpiresIn: time.Duration(out.ExpiresIn) * time.Second}
	if g.Refresh == "" || g.ExpiresIn <= 0 {
		return g, ErrNoExpiry
	}
	return g, nil
}

// post é Do sem seguir nenhum redirecionamento: o corpo leva o segredo da aplicação.
func (c *Caller) post(ctx context.Context, endpoint string, header http.Header, body, out any) error {
	own := *c.http
	own.CheckRedirect = func(*http.Request, []*http.Request) error {
		return errors.New("redirecionamento recusado: confira o endereço do servidor")
	}
	direct := *c
	direct.http = &own
	return direct.Do(ctx, http.MethodPost, endpoint, header, body, out)
}

// Post é o pedido com o segredo da aplicação no corpo, sem redirecionamentos.
func (c *Caller) Post(ctx context.Context, app App, path string, body any) error {
	return c.post(ctx, app.BaseURL+path, http.Header{}, body, nil)
}

// InstallURL é a página em que se escolhem os repositórios da aplicação
// slug; vazio sem um.
func InstallURL(base, slug string) string {
	if slug == "" {
		return ""
	}
	apps := "/github-apps/" // Enterprise Server
	if SameHost(base, "https://github.com") {
		apps = "/apps/"
	}
	return strings.TrimRight(base, "/") + apps + url.PathEscape(slug) + "/installations/new"
}
