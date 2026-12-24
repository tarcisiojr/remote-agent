package remote

import (
	"bytes"
	"cmp"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"remote-agents/internal/standby"
)

// patience é quanto se espera por uma resposta que ninguém mais espera.
const patience = 5 * time.Second

// Client disputa a vez pelas réplicas do control plane. Implementa standby.Ledger.
type Client struct {
	base  *url.URL
	token string
	// cut recebe os acessos cortados, antes de a vez valer e a cada renovação.
	cut func(sandboxID string, before time.Time)
	// resolve devolve os endereços das réplicas.
	resolve func(ctx context.Context, host string) ([]string, error)
	http    *http.Client

	mu    sync.Mutex
	known []string // os últimos que o DNS deu
}

var _ standby.Ledger = (*Client)(nil)

// NewClient cria o cliente das réplicas em base, um nome que resolve para todas elas.
func NewClient(base, token string, cut func(sandboxID string, before time.Time)) (*Client, error) {
	u, err := url.Parse(base)
	if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return nil, fmt.Errorf("endereço da vez inválido: %q", base)
	}
	if token == "" {
		return nil, errors.New("a vez exige o token interno")
	}
	return &Client{
		base: u, token: token, cut: cut, resolve: net.DefaultResolver.LookupHost,
		// Fora da guarda da vez, como as conexões do registro no control plane: é por aqui que
		// ela é pedida e entregue. Sem proxy: o destino é da rede da plataforma.
		http: &http.Client{
			Transport: &http.Transport{
				DialContext: (&net.Dialer{}).DialContext, MaxIdleConnsPerHost: 2, IdleConnTimeout: time.Minute,
				TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12, ServerName: u.Hostname()}, // a conexão é pelo IP
			},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}, nil
}

// Watch implementa standby.Ledger.
func (c *Client) Watch(ctx context.Context, id string, ready bool) (standby.Turn, int, error) {
	out, err := c.ask(ctx, request{Op: opWatch, ID: id, Ready: ready})
	return out.Turn, out.Ahead, err
}

// Take implementa standby.Ledger.
func (c *Client) Take(ctx context.Context, seen standby.Turn, id string) (standby.Turn, error) {
	out, err := c.ask(ctx, request{Op: opTake, ID: id, Turn: seen})
	return out.Turn, err
}

// Renew implementa standby.Ledger.
func (c *Client) Renew(ctx context.Context, mine standby.Turn) (int, error) {
	out, err := c.ask(ctx, request{Op: opRenew, Turn: mine})
	return out.Reserves, err
}

// Release implementa standby.Ledger.
func (c *Client) Release(ctx context.Context, mine standby.Turn) error {
	_, err := c.ask(ctx, request{Op: opRelease, Turn: mine})
	return err
}

// ask pergunta a todas as réplicas ao mesmo tempo e fica com a primeira que sabe responder:
// uma congelada ou sem rede não atrasa a renovação.
func (c *Client) ask(ctx context.Context, req request) (reply, error) {
	body, err := json.Marshal(req)
	if err != nil {
		return reply{}, err
	}
	hosts, err := c.replicas(ctx)
	if err != nil {
		return reply{}, err
	}
	// As outras terminam o que receberam: cortá-las a cada segundo faria todas refazerem a
	// conexão, até a do banco.
	limit, ok := ctx.Deadline()
	if !ok {
		limit = time.Now().Add(patience)
	}
	asking, cancel := context.WithDeadline(context.WithoutCancel(ctx), limit)
	var pending sync.WaitGroup
	defer func() { go func() { pending.Wait(); cancel() }() }()
	type result struct {
		reply reply
		err   error
	}
	results := make(chan result, len(hosts))
	for _, host := range hosts {
		pending.Go(func() {
			out, err := c.post(asking, host, body)
			results <- result{out, err}
		})
	}
	var failed []error
	for range hosts {
		var got result
		select {
		case got = <-results:
		case <-ctx.Done():
			return reply{}, errors.Join(append(failed, ctx.Err())...)
		}
		if errors.Is(got.err, standby.ErrLost) {
			return reply{}, standby.ErrLost
		}
		if got.err != nil {
			failed = append(failed, got.err)
			continue
		}
		for id, before := range got.reply.Cuts {
			c.cut(id, before)
		}
		return got.reply, nil
	}
	return reply{}, errors.Join(failed...)
}

// replicas são os endereços do control plane. O DNS pode estar no nó que caiu: sem resposta
// em pouco tempo, valem os últimos, e a consulta segue por conta própria.
func (c *Client) replicas(ctx context.Context) ([]string, error) {
	const hurry = 300 * time.Millisecond
	done := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), patience)
		defer cancel()
		hosts, err := c.resolve(ctx, c.base.Hostname())
		if err == nil && len(hosts) > 0 {
			slices.Sort(hosts)
			c.mu.Lock()
			c.known = slices.Compact(hosts)
			c.mu.Unlock()
		}
		done <- err
	}()
	last := func() []string { c.mu.Lock(); defer c.mu.Unlock(); return slices.Clone(c.known) }
	var late <-chan time.Time
	if len(last()) > 0 {
		late = time.After(hurry)
	}
	var err error
	select {
	case err = <-done:
	case <-late:
	case <-ctx.Done():
		err = ctx.Err()
	}
	if hosts := last(); len(hosts) > 0 {
		return hosts, nil
	}
	return nil, fmt.Errorf("procurando o control plane: %w", cmp.Or(err, errNobody))
}

var errNobody = errors.New("nenhuma réplica no ar")

func (c *Client) post(ctx context.Context, host string, body []byte) (out reply, err error) {
	u := *c.base
	u.Host, u.Path = host, Path
	if port := c.base.Port(); port != "" {
		u.Host = net.JoinHostPort(host, port)
	} else if strings.Contains(host, ":") {
		u.Host = "[" + host + "]"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), bytes.NewReader(body))
	if err != nil {
		return out, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return out, err
	}
	defer resp.Body.Close()
	err = json.NewDecoder(io.LimitReader(resp.Body, maxReply)).Decode(&out)
	switch {
	case resp.StatusCode == http.StatusConflict && err == nil:
		return out, standby.ErrLost
	case resp.StatusCode != http.StatusOK:
		return out, fmt.Errorf("%s respondeu %d: %s", host, resp.StatusCode, out.Error)
	case err != nil:
		return out, fmt.Errorf("%s respondeu algo que não é a vez: %w", host, err)
	}
	return out, nil
}
