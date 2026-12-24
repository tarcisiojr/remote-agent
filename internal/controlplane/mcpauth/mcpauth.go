// Package mcpauth fala com os servidores de autorização dos servidores MCP: descobre onde a
// pessoa autoriza, cadastra a plataforma, troca, renova e revoga os tokens. Segue a
// especificação de autorização do MCP, versão 2026-07-28 (ADR 0061).
//
// Tudo o que a descoberta traz foi escrito por quem cuida de outro servidor: os endereços são
// conferidos aqui, e o texto das respostas nunca sai nos erros.
package mcpauth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/outbound"
)

const (
	maxReply     = 256 << 10
	maxURL       = 2000
	maxRedirects = 3
	// askLimit é o prazo de cada pedido.
	askLimit = 10 * time.Second
)

// O que pode dar errado na descoberta e no cadastro.
var (
	// ErrUnreachable é um endereço que não respondeu, ou a que a plataforma não chega.
	ErrUnreachable = errors.New("o servidor de login não respondeu, ou o endereço dele não pode ser alcançado")
	// ErrNoLogin é um servidor MCP que não diz onde se faz o login.
	ErrNoLogin = errors.New("o servidor não diz onde se faz o login")
	// ErrResource é um login que é de outro servidor MCP.
	ErrResource = errors.New("o login que o servidor indica é de outro endereço")
	// ErrMetadata é um servidor de autorização que se descreve de um jeito que não se aceita.
	ErrMetadata = errors.New("o servidor de login não segue o que a especificação exige")
	// ErrPKCE é um que não diz aceitar PKCE com S256.
	ErrPKCE = errors.New("o servidor de login não aceita PKCE com S256")
	// ErrOrigin é um que manda a pessoa a outra origem sem se identificar na volta.
	ErrOrigin = errors.New("a página de login fica em outra origem, e o servidor de login não diz na volta quem respondeu")
	// ErrRegistration é o cadastro automático recusado.
	ErrRegistration = errors.New("o servidor de login recusou o cadastro da plataforma")
)

// O que pode dar errado com um token.
var (
	// ErrRefused é a autorização que não vale mais: só a pessoa resolve.
	ErrRefused = errors.New("o servidor de login recusou a autorização")
	// ErrApp é o cadastro da plataforma que o servidor não reconhece.
	ErrApp = errors.New("o servidor de login não reconhece o cadastro da plataforma")
	// ErrReply é uma resposta que não serve.
	ErrReply = errors.New("a resposta do servidor de login não serve")
)

// Client faz os pedidos. Os endereços internos só passam com a exceção da instalação.
type Client struct {
	guard     outbound.Guard
	get, post *http.Client
}

// New cria o cliente sobre o transporte que confere o IP de cada conexão.
func New(guard outbound.Guard, transport http.RoundTripper) *Client {
	return &Client{
		guard: guard,
		get:   &http.Client{Transport: transport, Timeout: askLimit, CheckRedirect: sameOrigin},
		// Um POST leva o código, os tokens ou o segredo: não segue para lugar nenhum.
		post: &http.Client{Transport: transport, Timeout: askLimit, CheckRedirect: outbound.NoRedirect},
	}
}

func origin(u *url.URL) string {
	return u.Scheme + "://" + strings.TrimSuffix(strings.ToLower(u.Host), ":443")
}

// sameOrigin só segue um redirecionamento que fica no mesmo servidor.
func sameOrigin(r *http.Request, via []*http.Request) error {
	if len(via) > maxRedirects || origin(r.URL) != origin(via[0].URL) {
		return http.ErrUseLastResponse
	}
	return nil
}

// check confere um endereço que veio de fora: HTTPS, por nome, sem credencial nem fragmento.
func (c *Client) check(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || len(raw) > maxURL || u.Scheme != "https" || u.User != nil || u.Fragment != "" || !c.guard.AllowsHost(u.Hostname()) {
		return nil, ErrMetadata
	}
	if name, err := cp.NormalizeHost(u.Hostname()); err != nil || name != strings.ToLower(u.Hostname()) {
		return nil, ErrMetadata
	}
	return u, nil
}

// document lê um documento JSON. found é falso se o servidor respondeu que ele não existe.
func (c *Client) document(ctx context.Context, address string, out any) (found bool, err error) {
	if _, err := c.check(address); err != nil {
		return false, err
	}
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return false, ErrMetadata
	}
	r.Header.Set("Accept", "application/json")
	status, _, err := c.send(c.get, r, out)
	if err != nil && !errors.Is(err, ErrReply) {
		return false, err
	}
	return status == http.StatusOK && err == nil, nil
}

// send faz o pedido e lê o JSON da resposta em out, qualquer que seja o status.
func (c *Client) send(with *http.Client, r *http.Request, out any) (int, http.Header, error) {
	r.Header.Set("User-Agent", "remote-agents-mcp/1")
	resp, err := with.Do(r)
	if err != nil {
		return 0, nil, fmt.Errorf("%w (%w)", ErrUnreachable, cause(err))
	}
	defer resp.Body.Close()
	if out == nil {
		return resp.StatusCode, resp.Header, nil
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxReply+1))
	if err != nil {
		return resp.StatusCode, resp.Header, fmt.Errorf("%w (%w)", ErrUnreachable, cause(err))
	}
	media, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if len(raw) > maxReply || media != "application/json" || json.Unmarshal(raw, out) != nil {
		return resp.StatusCode, resp.Header, ErrReply
	}
	return resp.StatusCode, resp.Header, nil
}

// cause tira do erro da conexão o endereço, que pode levar um código.
func cause(err error) error {
	var where *url.Error
	if errors.As(err, &where) {
		return where.Err
	}
	return err
}

// form faz um pedido com um formulário, como os de token e de revogação.
func (c *Client) form(ctx context.Context, address string, app cp.MCPApp, values url.Values, out any) (int, error) {
	if _, err := c.check(address); err != nil {
		return 0, err
	}
	if app.Method != MethodBasic {
		values.Set("client_id", app.ID)
	}
	if app.Method == MethodPost {
		values.Set("client_secret", app.Secret)
	}
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, address, strings.NewReader(values.Encode()))
	if err != nil {
		return 0, ErrMetadata
	}
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Accept", "application/json")
	if app.Method == MethodBasic {
		r.SetBasicAuth(url.QueryEscape(app.ID), url.QueryEscape(app.Secret))
	}
	status, _, err := c.send(c.post, r, out)
	return status, err
}

// Como a plataforma se identifica no pedido de token.
const (
	MethodNone  = "none"
	MethodBasic = "client_secret_basic"
	MethodPost  = "client_secret_post"
)

// method escolhe como se identificar com o segredo dado, entre o que o servidor aceita. Quem
// não diz nada aceita o básico (RFC 8414).
func method(secret string, accepts []string) string {
	switch {
	case secret == "":
		return MethodNone
	case !slices.Contains(accepts, MethodBasic) && slices.Contains(accepts, MethodPost):
		return MethodPost
	}
	return MethodBasic
}
