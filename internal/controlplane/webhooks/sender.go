package webhooks

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"

	cp "remote-agents/internal/controlplane"
)

const (
	// sendTimeout é o prazo de cada tentativa, do DNS ao fim da resposta.
	sendTimeout = 10 * time.Second
	// maxReply é quanto se lê da resposta. O conteúdo é descartado: guardá-lo ou
	// mostrá-lo deixaria ler, por um webhook, o que a rede de dentro responde.
	maxReply       = 4 << 10
	maxReplyHeader = 16 << 10
)

// Sender entrega eventos fora da plataforma.
type Sender struct {
	guard  Guard
	client *http.Client
}

// NewSender lê a configuração da instalação: as faixas internas liberadas e o
// proxy de saída, os dois opcionais. As variáveis HTTP_PROXY do ambiente não
// valem aqui. Com um proxy, é ele quem resolve os nomes e chega aos destinos, e
// portanto quem precisa barrar os endereços internos; daqui, só dá para recusar
// o destino escrito como IP.
func NewSender(allowedCIDRs, proxy string) (*Sender, error) {
	guard, err := NewGuard(allowedCIDRs)
	if err != nil {
		return nil, fmt.Errorf("CP_WEBHOOK_ALLOWED_CIDRS: %w", err)
	}
	transport := &http.Transport{
		DialContext:            (&net.Dialer{Control: guard.control}).DialContext,
		DisableKeepAlives:      true,
		DisableCompression:     true,
		MaxResponseHeaderBytes: maxReplyHeader,
		TLSClientConfig:        &tls.Config{MinVersion: tls.VersionTLS12},
	}
	if proxy != "" {
		u, err := url.Parse(proxy)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return nil, errors.New("CP_WEBHOOK_PROXY precisa ser um endereço http:// ou https://") // sem o valor: pode ter senha
		}
		// A conexão é só com o proxy, que costuma estar na rede de dentro.
		transport.Proxy, transport.DialContext = http.ProxyURL(u), (&net.Dialer{}).DialContext
	}
	return &Sender{guard: guard, client: &http.Client{
		Transport: transport,
		// Um redirecionamento poderia levar para dentro, e levaria o corpo junto.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}, nil
}

// AllowsHost recusa cedo o destino escrito como um IP proibido. O nome só se
// confere ao conectar.
func (s *Sender) AllowsHost(host string) bool {
	addr, err := netip.ParseAddr(host)
	return err != nil || s.guard.Allows(addr)
}

// reply é o que se sabe de uma tentativa.
type reply struct {
	status int
	took   time.Duration
	err    cp.DeliveryError
}

func (r reply) ok() bool { return r.err == "" }

// send faz uma tentativa.
func (s *Sender) send(ctx context.Context, to string, host, id, body, signature string, at time.Time) reply {
	if !s.AllowsHost(host) {
		return reply{err: cp.ErrorAddress}
	}
	ctx, cancel := context.WithTimeout(ctx, sendTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, to, strings.NewReader(body))
	if err != nil {
		return reply{err: cp.ErrorAddress}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "remote-agents-webhooks/1")
	req.Header.Set("webhook-id", id)
	req.Header.Set("webhook-timestamp", strconv.FormatInt(at.Unix(), 10))
	req.Header.Set("webhook-signature", signature)
	start := time.Now()
	resp, err := s.client.Do(req)
	took := time.Since(start)
	if err != nil {
		reason := failure(err)
		if reason == cp.ErrorAddress {
			took = 0 // o tempo do DNS também conta algo da rede de dentro
		}
		return reply{took: took, err: reason}
	}
	defer resp.Body.Close()
	_, _ = io.CopyN(io.Discard, resp.Body, maxReply)
	out := reply{status: resp.StatusCode, took: took}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		out.err = cp.ErrorRejected
	}
	return out
}

// failure escolhe o motivo na lista fixa. O erro original traz o endereço do
// webhook, que pode ter uma credencial: não vai nem para os registros.
func failure(err error) cp.DeliveryError {
	var dns *net.DNSError
	var certificate *tls.CertificateVerificationError
	var record tls.RecordHeaderError
	var alert tls.AlertError
	switch {
	case errors.Is(err, errAddress), errors.As(err, &dns):
		return cp.ErrorAddress
	case errors.As(err, &certificate), errors.As(err, &record), errors.As(err, &alert), errors.Is(err, http.ErrSchemeMismatch):
		return cp.ErrorTLS
	}
	return cp.ErrorNoAnswer
}
