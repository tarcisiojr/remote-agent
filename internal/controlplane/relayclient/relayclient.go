// Package relayclient fala com o Relay em nome do control plane: consulta o
// estado ao vivo das sandboxes e repassa terminais, comandos de sessão e anexos.
package relayclient

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"time"

	cp "remote-agents/internal/controlplane"
)

// Client acessa a API interna do Relay com o token do control plane.
type Client struct {
	base   *url.URL
	token  string
	client *http.Client
	proxy  *httputil.ReverseProxy
}

// New cria o cliente para o Relay em base (ex.: http://relay:8080).
func New(base, token string) (*Client, error) {
	u, err := url.Parse(strings.TrimRight(base, "/"))
	if err != nil || u.Scheme == "" || u.Host == "" {
		return nil, fmt.Errorf("URL do Relay inválida: %q", base)
	}
	c := &Client{base: u, token: token, client: &http.Client{Timeout: 5 * time.Second}}
	c.proxy = &httputil.ReverseProxy{
		Rewrite: func(r *httputil.ProxyRequest) {
			r.SetURL(u)
			// A UI chama /api/v1/...; o Relay atende em /v1/...
			r.Out.URL.Path = strings.TrimPrefix(r.In.URL.Path, "/api")
			r.Out.URL.RawPath = ""
			r.Out.Header.Set("Authorization", "Bearer "+token)
			r.Out.Header.Del("Cookie")
		},
		// Terminais são fluxos longos: repassa cada frame sem buffer.
		FlushInterval: -1,
	}
	return c, nil
}

// List devolve as sandboxes conectadas ao Relay.
func (c *Client) List(ctx context.Context) ([]cp.LiveSandbox, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base.String()+"/v1/sandboxes", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("consultando o Relay: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("o Relay respondeu %d", resp.StatusCode)
	}
	var body struct {
		Items []cp.LiveSandbox `json:"items"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return nil, err
	}
	return body.Items, nil
}

// ServeHTTP repassa a requisição (inclusive WebSocket) ao Relay.
// Quem chama deve ter autenticado o usuário e conferido a posse da sandbox.
func (c *Client) ServeHTTP(w http.ResponseWriter, r *http.Request) { c.proxy.ServeHTTP(w, r) }
