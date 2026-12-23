package webhooks

import (
	"context"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/outbound"
	"remote-agents/internal/standby"
)

const (
	// sendTimeout é o prazo de cada tentativa, do DNS ao fim da resposta.
	sendTimeout = 10 * time.Second
	// maxReply é quanto se lê da resposta. O conteúdo é descartado: guardá-lo ou
	// mostrá-lo deixaria ler, por um webhook, o que a rede de dentro responde.
	maxReply = 4 << 10
)

// Sender entrega eventos fora da plataforma.
type Sender struct {
	guard  outbound.Guard
	client *http.Client
	// transport é o de client, para WrapDial.
	transport *http.Transport
}

// NewSender lê a configuração da instalação: as faixas internas liberadas e o
// proxy de saída, os dois opcionais (ver outbound.Transport).
func NewSender(allowedCIDRs, proxy string) (*Sender, error) {
	guard, transport, err := outbound.Transport("CP_WEBHOOK_ALLOWED_CIDRS", allowedCIDRs, "CP_WEBHOOK_PROXY", proxy)
	if err != nil {
		return nil, err
	}
	return &Sender{guard: guard, client: &http.Client{Transport: transport, CheckRedirect: outbound.NoRedirect}, transport: transport}, nil
}

// WrapDial troca como as entregas conectam (ver outbound.WrapDial). Chame antes de usar.
func (s *Sender) WrapDial(wrap func(standby.Dial) standby.Dial) { outbound.WrapDial(s.transport, wrap) }

// AllowsHost recusa cedo o destino escrito como um IP proibido.
func (s *Sender) AllowsHost(host string) bool { return s.guard.AllowsHost(host) }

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

func failure(err error) cp.DeliveryError {
	switch outbound.Why(err) {
	case outbound.BadAddress:
		return cp.ErrorAddress
	case outbound.BadTLS:
		return cp.ErrorTLS
	}
	return cp.ErrorNoAnswer
}
