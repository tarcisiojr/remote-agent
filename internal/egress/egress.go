// Package egress implementa o proxy de saída das sandboxes: só deixa passar
// conexões para domínios da allowlist, nas portas 80 e 443, e registra cada
// decisão. É o único caminho das sandboxes para a internet.
package egress

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"remote-agents/internal/protocol"
)

// Allowlist decide se um host pode ser acessado.
// Entradas com ponto inicial (".exemplo.com") aceitam o domínio e subdomínios;
// as demais exigem correspondência exata.
type Allowlist struct {
	exact    map[string]bool
	suffixes []string
}

// ParseAllowlist lê entradas separadas por vírgula ou espaço.
func ParseAllowlist(raw string) Allowlist {
	a := Allowlist{exact: map[string]bool{}}
	for _, item := range strings.FieldsFunc(raw, func(r rune) bool { return r == ',' || r == ' ' || r == '\n' }) {
		item = strings.ToLower(strings.TrimSpace(item))
		switch {
		case item == "":
		case strings.HasPrefix(item, "."):
			a.suffixes = append(a.suffixes, item)
		default:
			a.exact[item] = true
		}
	}
	return a
}

// Allowed informa se o host (sem porta) pode ser acessado.
func (a Allowlist) Allowed(host string) bool {
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	if host == "" {
		return false
	}
	if a.exact[host] {
		return true
	}
	for _, s := range a.suffixes {
		if strings.HasSuffix(host, s) || host == s[1:] {
			return true
		}
	}
	return false
}

// Decisões do proxy. Nenhuma diz o destino: ele fica só nos registros.
const (
	DecisionAllowed = "allowed"
	// DecisionDeniedHost: o domínio está fora da lista.
	DecisionDeniedHost = "denied_host"
	// DecisionDeniedPort: IP literal ou outra porta, que nenhuma lista libera.
	DecisionDeniedPort = "denied_ip_or_port"
	// DecisionDeniedTLSName: o nome no TLS não é o do destino pedido.
	DecisionDeniedTLSName = "denied_tls_name"
	// DecisionUpstreamError: o destino é permitido, mas não respondeu.
	DecisionUpstreamError = "upstream_error"
)

// Decisions são todas as decisões.
var Decisions = []string{DecisionAllowed, DecisionDeniedHost, DecisionDeniedPort, DecisionDeniedTLSName, DecisionUpstreamError}

func (p *Proxy) decided(decision string) {
	if p.Decided != nil {
		p.Decided(decision)
	}
}

// DefaultScanHosts são os destinos de quem baixa a base de falhas das imagens: o
// ghcr.io e de onde ele entrega o conteúdo.
const DefaultScanHosts = "ghcr.io,pkg-containers.githubusercontent.com"

var allowedPorts = map[string]bool{"80": true, "443": true}

// Proxy é o servidor HTTP do proxy de egress.
type Proxy struct {
	Log     *slog.Logger
	Dial    func(ctx context.Context, network, addr string) (net.Conn, error)
	Timeout time.Duration
	// Decided recebe cada decisão (as constantes Decision*), e Synced, o fim de
	// cada consulta ao control plane. Servem às métricas; nil não mede.
	Decided func(decision string)
	Synced  func(err error)

	goClient *http.Client
	allow    atomic.Pointer[Allowlist]
	blocked  blockLog
}

// New cria o proxy com o discador padrão.
func New(allow Allowlist, log *slog.Logger) *Proxy {
	d := &net.Dialer{Timeout: 10 * time.Second}
	p := &Proxy{Log: log, Dial: d.DialContext, Timeout: 30 * time.Second}
	p.SetAllowlist(allow)
	p.goClient = &http.Client{CheckRedirect: checkGoRedirect, Transport: &http.Transport{
		DialContext:           func(ctx context.Context, network, addr string) (net.Conn, error) { return p.Dial(ctx, network, addr) },
		ResponseHeaderTimeout: p.Timeout,
	}}
	return p
}

// SetAllowlist troca os destinos permitidos; vale para as conexões seguintes.
func (p *Proxy) SetAllowlist(a Allowlist) { p.allow.Store(&a) }

func (p *Proxy) allowlist() Allowlist { return *p.allow.Load() }

// HealthPath diz que o proxy está vivo.
const HealthPath = "/healthz"

// ServeHTTP trata CONNECT (HTTPS) e requisições HTTP simples.
func (p *Proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet && !r.URL.IsAbs() && r.URL.Path == HealthPath {
		_, _ = w.Write([]byte("ok"))
		return
	}
	if r.Method == http.MethodConnect {
		p.handleConnect(w, r)
		return
	}
	if !r.URL.IsAbs() && strings.HasPrefix(r.URL.Path, protocol.GoProxyPath) {
		p.handleGo(w, r)
		return
	}
	p.handleHTTP(w, r)
}

// check valida host e porta; devolve o endereço normalizado, ou vazio e a decisão
// que o recusou. Um domínio fora
// da lista fica registrado para o administrador decidir em Configurações > Rede.
func (p *Proxy) check(hostport, defaultPort string) (addr, denied string) {
	host, port, err := net.SplitHostPort(hostport)
	if err != nil {
		host, port = hostport, defaultPort
	}
	if net.ParseIP(host) != nil || !allowedPorts[port] {
		// IPs literais ignoram a allowlist de domínios: sempre bloqueados. Outras
		// portas também, e não há o que liberar na tela.
		return "", DecisionDeniedPort
	}
	if !p.allowlist().Allowed(host) {
		p.blocked.add(host, time.Now())
		return "", DecisionDeniedHost
	}
	return net.JoinHostPort(host, port), ""
}

func (p *Proxy) deny(w http.ResponseWriter, r *http.Request, target, decision string) {
	p.decided(decision)
	p.Log.Warn("egress bloqueado", "destino", target, "origem", r.RemoteAddr, "metodo", r.Method)
	http.Error(w, "destino fora da lista de rede da plataforma: "+target+
		". Um administrador pode liberá-lo em Configurações > Rede.", http.StatusForbidden)
}

func (p *Proxy) handleConnect(w http.ResponseWriter, r *http.Request) {
	addr, denied := p.check(r.Host, "443")
	if denied != "" {
		p.deny(w, r, r.Host, denied)
		return
	}
	upstream, err := p.Dial(r.Context(), "tcp", addr)
	if err != nil {
		p.decided(DecisionUpstreamError)
		p.Log.Warn("egress: falha ao conectar", "destino", addr, "erro", err)
		http.Error(w, "falha ao conectar ao destino", http.StatusBadGateway)
		return
	}
	hj, ok := w.(http.Hijacker)
	if !ok {
		upstream.Close()
		http.Error(w, "proxy sem suporte a CONNECT", http.StatusInternalServerError)
		return
	}
	client, buf, err := hj.Hijack()
	if err != nil {
		upstream.Close()
		return
	}
	_, _ = client.Write([]byte("HTTP/1.1 200 Connection Established\r\n\r\n"))
	// Vários sites dividem o mesmo servidor (CDN): com outro nome no TLS, um
	// domínio liberado levaria a qualquer um deles.
	name, hello := serverName(client, buf.Reader)
	if host, _, _ := net.SplitHostPort(addr); !sameHost(name, host) {
		p.decided(DecisionDeniedTLSName)
		p.Log.Warn("egress bloqueado: o nome no TLS não é o do destino", "destino", addr, "nome", name, "origem", r.RemoteAddr)
		client.Close()
		upstream.Close()
		return
	}
	p.decided(DecisionAllowed)
	p.Log.Info("egress permitido", "destino", addr, "origem", r.RemoteAddr)
	if n := buf.Reader.Buffered(); n > 0 {
		pending, _ := buf.Reader.Peek(n)
		hello = append(hello, pending...)
	}
	_, _ = upstream.Write(hello)
	tunnel(client, upstream)
}

func sameHost(a, b string) bool {
	return strings.EqualFold(strings.TrimSuffix(a, "."), strings.TrimSuffix(b, "."))
}

// tunnel copia bytes nos dois sentidos até um lado fechar.
func tunnel(a, b net.Conn) {
	var wg sync.WaitGroup
	wg.Add(2)
	cp := func(dst, src net.Conn) {
		defer wg.Done()
		_, _ = io.Copy(dst, src)
		if tc, ok := dst.(interface{ CloseWrite() error }); ok {
			_ = tc.CloseWrite()
		} else {
			_ = dst.Close()
		}
	}
	go cp(a, b)
	go cp(b, a)
	wg.Wait()
	_ = a.Close()
	_ = b.Close()
}

var hopHeaders = []string{"Connection", "Proxy-Connection", "Keep-Alive", "Proxy-Authorization", "Te", "Trailer", "Transfer-Encoding", "Upgrade"}

func (p *Proxy) handleHTTP(w http.ResponseWriter, r *http.Request) {
	if !r.URL.IsAbs() || r.URL.Scheme != "http" {
		http.Error(w, "use o proxy como HTTP_PROXY/HTTPS_PROXY", http.StatusBadRequest)
		return
	}
	addr, denied := p.check(r.URL.Host, "80")
	if denied != "" {
		p.deny(w, r, r.URL.Host, denied)
		return
	}
	out := r.Clone(r.Context())
	out.RequestURI = ""
	for _, h := range hopHeaders {
		out.Header.Del(h)
	}
	transport := &http.Transport{
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return p.Dial(ctx, network, addr)
		},
		ResponseHeaderTimeout: p.Timeout,
	}
	resp, err := transport.RoundTrip(out)
	if err != nil {
		p.decided(DecisionUpstreamError)
		p.Log.Warn("egress: falha na requisição", "destino", addr, "erro", err)
		http.Error(w, "falha ao acessar o destino", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	p.decided(DecisionAllowed)
	p.Log.Info("egress permitido", "destino", addr, "origem", r.RemoteAddr)
	for k, vs := range resp.Header {
		for _, v := range vs {
			w.Header().Add(k, v)
		}
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
}

// ErrNoAllowlist indica configuração sem nenhum domínio permitido.
var ErrNoAllowlist = errors.New("egress: allowlist vazia")
