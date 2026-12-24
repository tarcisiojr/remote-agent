package scm

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/netip"
	"strings"
	"time"

	"remote-agents/internal/netguard"
)

// Este arquivo baixa o fim de um arquivo que o servidor de código pode guardar em outro
// lugar, como o log de um job.

const (
	// tailTimeout é o prazo do download inteiro.
	tailTimeout = time.Minute
	// tailDial é o prazo de cada conexão.
	tailDial = 10 * time.Second
	// maxTail é quanto se lê até desistir de chegar ao fim.
	maxTail      = 64 << 20
	maxTailJumps = 3
)

var errJump = errors.New("o servidor mandou buscar o arquivo num endereço que não é permitido")

// reach diz a que endereços o download chega depois de um redirecionamento: aos da
// internet e, se o próprio servidor de código está na rede interna, aos dela.
type reach struct{ private, loopback bool }

func (r *reach) from(addr netip.Addr) {
	addr = netguard.Target(addr)
	r.private, r.loopback = netguard.Private(addr), addr.IsLoopback()
}

func (r *reach) allows(addr netip.Addr) bool {
	addr = netguard.Target(addr)
	return !netguard.Never(addr) && (netguard.Internet(addr) || r.private && netguard.Private(addr) || r.loopback && addr.IsLoopback())
}

// dial resolve o nome, confere cada IP e conecta a ele por next, que não consulta mais o
// DNS. Passar por next mantém o que o transporte de base impõe às conexões, como a guarda
// da vez de quem tem reserva.
func (r *reach) dial(next func(ctx context.Context, network, addr string) (net.Conn, error)) func(ctx context.Context, network, addr string) (net.Conn, error) {
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, err
		}
		ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		if err != nil {
			return nil, err
		}
		failed := errJump
		for _, ip := range ips {
			if !r.allows(ip) {
				continue
			}
			attempt, cancel := context.WithTimeout(ctx, tailDial)
			conn, err := next(attempt, network, net.JoinHostPort(ip.Unmap().String(), port))
			cancel()
			if err == nil {
				return conn, nil
			}
			failed = err
		}
		return nil, failed
	}
}

// Tail devolve o fim da resposta, até limit bytes. O redirecionamento a outro endereço é
// seguido sem a credencial: o link já traz a dele.
func (c *Caller) Tail(ctx context.Context, endpoint string, header http.Header, limit int) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, tailTimeout)
	defer cancel()
	stay := *c.http
	below := underneath(stay.Transport)
	stay.Timeout = 0
	stay.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header = header.Clone()
	origin := *req.URL
	var where reach
	direct := !proxied(below, req)
	first := req.WithContext(httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{GotConn: func(info httptrace.GotConnInfo) {
		if addr, err := netip.ParseAddrPort(info.Conn.RemoteAddr().String()); err == nil && direct {
			where.from(addr.Addr())
		}
	}}))
	resp, err := stay.Do(first)
	for range maxTailJumps {
		if err != nil {
			return nil, c.unavailable(err)
		}
		if resp.StatusCode < 300 || resp.StatusCode > 399 {
			break
		}
		to, locErr := resp.Location()
		resp.Body.Close()
		if locErr != nil || to.Scheme != origin.Scheme || to.User != nil {
			return nil, errJump
		}
		next, reqErr := http.NewRequestWithContext(ctx, http.MethodGet, to.String(), nil)
		if reqErr != nil {
			return nil, errJump
		}
		client := stay
		if strings.EqualFold(to.Host, origin.Host) {
			next.Header = req.Header.Clone()
		} else {
			// Dali em diante a credencial não volta, nem se o caminho voltar ao servidor.
			req.Header = http.Header{}
			transport, guardErr := where.transport(below, next)
			if guardErr != nil {
				return nil, guardErr
			}
			defer transport.CloseIdleConnections()
			client.Transport = transport
		}
		resp, err = client.Do(next)
	}
	if err != nil {
		return nil, c.unavailable(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		var raw bytes.Buffer
		_, _ = raw.ReadFrom(io.LimitReader(resp.Body, maxErrorBody))
		return nil, &HTTPError{Server: c.name, Status: resp.StatusCode, Message: c.errorMessage(raw.Bytes()), Retry: RetryTime(resp.Header, time.Now())}
	}
	return tail(resp.Body, limit)
}

// unavailable descreve a falha sem o endereço: o link do arquivo traz uma credencial.
func (c *Caller) unavailable(err error) error {
	if errors.Is(err, errJump) {
		return errJump
	}
	var stopped *StoppedError
	if errors.As(err, &stopped) {
		return stopped.Err
	}
	for _, known := range []error{context.DeadlineExceeded, context.Canceled} {
		if errors.Is(err, known) {
			return fmt.Errorf("%s indisponível: %w", c.name, known)
		}
	}
	return fmt.Errorf("%s indisponível ao baixar o arquivo", c.name)
}

func proxied(rt http.RoundTripper, req *http.Request) bool {
	proxy := http.ProxyFromEnvironment
	if t, ok := rt.(*http.Transport); ok {
		proxy = t.Proxy
	}
	if proxy == nil {
		return false
	}
	u, err := proxy(req)
	return err != nil || u != nil
}

// transport é o do servidor de código, que só conecta aos endereços permitidos. Com um
// proxy de saída, é ele quem resolve o nome e barra os internos: daqui, só dá para
// recusar o destino escrito como IP.
func (r *reach) transport(rt http.RoundTripper, to *http.Request) (*http.Transport, error) {
	if addr, err := netip.ParseAddr(to.URL.Hostname()); err == nil && !r.allows(addr) {
		return nil, errJump
	}
	base, ok := rt.(*http.Transport)
	if !ok {
		base = http.DefaultTransport.(*http.Transport)
	}
	own := base.Clone()
	if !proxied(own, to) {
		next := base.DialContext
		if next == nil {
			next = (&net.Dialer{}).DialContext
		}
		own.DialContext = r.dial(next)
		own.DialTLSContext = nil
	}
	return own, nil
}

// tail lê até o fim e guarda só os últimos limit bytes.
func tail(r io.Reader, limit int) ([]byte, error) {
	limited := &io.LimitedReader{R: r, N: maxTail + 1}
	kept, chunk := make([]byte, 0, 2*limit), make([]byte, 32<<10)
	for {
		n, err := limited.Read(chunk)
		kept = append(kept, chunk[:n]...)
		if len(kept) > 2*limit {
			kept = append(kept[:0], kept[len(kept)-limit:]...)
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("o log parou no meio: %w", err)
		}
	}
	if limited.N <= 0 {
		return nil, ErrLogTooLarge
	}
	return kept[max(0, len(kept)-limit):], nil
}
