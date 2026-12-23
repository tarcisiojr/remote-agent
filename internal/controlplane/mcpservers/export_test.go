package mcpservers

import (
	"context"
	"crypto/tls"
	"net"
	"net/http"
)

// Reach leva todo destino do cliente a addr, que confia em tr: nos testes, os nomes não
// existem no DNS.
func (c *Client) Reach(addr string, config *tls.Config) {
	t := c.transport.(*http.Transport)
	t.TLSClientConfig = config
	t.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, addr)
	}
}

// Resolve faz todo nome levar a addr, com o guard conferindo o endereço da conexão.
func (c *Client) Resolve(addr string) {
	t := c.transport.(*http.Transport)
	dial := t.DialContext
	t.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) { return dial(ctx, network, addr) }
}
