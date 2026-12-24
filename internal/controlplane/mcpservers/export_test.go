package mcpservers

import (
	"context"
	"crypto/tls"
	"net"
	"time"
)

// Reach leva todo destino do cliente a addr, que confia em tr: nos testes, os nomes não
// existem no DNS.
func (c *Client) Reach(addr string, config *tls.Config) {
	t := c.transport
	t.TLSClientConfig = config
	t.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, addr)
	}
}

// Resolve faz todo nome levar a addr, com o guard conferindo o endereço da conexão.
func (c *Client) Resolve(addr string) {
	t := c.transport
	dial := t.DialContext
	t.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) { return dial(ctx, network, addr) }
}

// SetRevokeWait muda quanto parar espera por elas.
func (s *Service) SetRevokeWait(d time.Duration) { s.logins.revokeWait = d }

// WaitRevocations espera as revogações em segundo plano.
func (s *Service) WaitRevocations() { s.logins.revoking.Wait() }
