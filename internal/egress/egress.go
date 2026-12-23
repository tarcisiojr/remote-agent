// Package egress implementa o proxy de saída das sandboxes: só deixa passar
// conexões para domínios da allowlist, nas portas 80 e 443, e registra cada
// decisão. É o único caminho das sandboxes para a internet.
package egress

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"remote-agents/internal/netguard"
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

// named informa se o host está na lista pelo nome inteiro, e não por um curinga.
func (a Allowlist) named(host string) bool {
	return a.exact[strings.TrimSuffix(strings.ToLower(host), ".")]
}

// Decisões do proxy. Nenhuma diz o destino: ele fica só nos registros.
const (
	DecisionAllowed = "allowed"
	// DecisionDeniedHost: o domínio está fora da lista.
	DecisionDeniedHost = "denied_host"
	// DecisionDeniedBlueprint: a organização libera, mas a sandbox é mais restrita.
	DecisionDeniedBlueprint = "denied_blueprint"
	// DecisionDeniedCaller: não se sabe de que sandbox é a conexão.
	DecisionDeniedCaller = "denied_unknown_caller"
	// DecisionDeniedPort: IP literal ou outra porta, que nenhuma lista libera.
	DecisionDeniedPort = "denied_ip_or_port"
	// DecisionDeniedAddress: o domínio está liberado, mas aponta para a rede interna.
	DecisionDeniedAddress = "denied_internal_address"
	// DecisionDeniedTLSName: o nome no TLS não é o do destino pedido.
	DecisionDeniedTLSName = "denied_tls_name"
	// DecisionUpstreamError: o destino é permitido, mas não respondeu.
	DecisionUpstreamError = "upstream_error"
)

// Decisions são todas as decisões.
var Decisions = []string{DecisionAllowed, DecisionDeniedHost, DecisionDeniedBlueprint, DecisionDeniedCaller, DecisionDeniedPort, DecisionDeniedAddress, DecisionDeniedTLSName, DecisionUpstreamError}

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
	Log *slog.Logger
	// Dial troca a conexão com o destino, para os testes: o endereço não é conferido. nil é
	// a de verdade.
	Dial    func(ctx context.Context, network, addr string) (net.Conn, error)
	Timeout time.Duration
	// Declared são as faixas da rede interna que a instalação declara.
	Declared netguard.Ranges
	// Decided recebe cada decisão (as constantes Decision*), e Synced, o fim de
	// cada consulta ao control plane. Servem às métricas; nil não mede.
	Decided func(decision string)
	Synced  func(err error)
	// LookedUp recebe cada pergunta sobre de quem é um endereço (Lookups), e Cut, cada
	// conexão cortada (Cuts).
	LookedUp func(result string)
	Cut      func(reason string)

	dialer   net.Dialer // o Control dele roda depois da conferência do endereço
	networks func() (netguard.Ranges, error)
	// dial abre a conexão com o discador já com a conferência; os testes o trocam.
	dial     func(ctx context.Context, d *net.Dialer, network, addr string) (net.Conn, error)
	goClient *http.Client
	policy   atomic.Pointer[policy]
	callers  atomic.Pointer[callers] // nil sem control plane: a lista é uma só
	blocked  blockLog
	sources  sourceLog
	flows    flowSet
}

// policy é o que a última sincronia mandou aplicar. Um valor novo a cada uma: quem guardou
// o antigo sabe que ela mudou.
type policy struct {
	allow Allowlist
	// narrowed diz que os destinos dependem de quem se conecta.
	narrowed bool
}

// names diz se quem administra liberou o destino pelo nome completo, para todos ou para quem
// se conecta.
func (p *policy) names(caller protocol.EgressCaller, host string) bool {
	return p.allow.named(host) || parseHosts(caller.Granted).named(host)
}

// New cria o proxy com o discador padrão.
func New(allow Allowlist, log *slog.Logger) *Proxy {
	p := &Proxy{Log: log, Timeout: 30 * time.Second, dialer: net.Dialer{Timeout: 10 * time.Second}, networks: ownNetworks, dial: func(ctx context.Context, d *net.Dialer, network, addr string) (net.Conn, error) {
		return d.DialContext(ctx, network, addr)
	}}
	p.SetAllowlist(allow)
	p.goClient = &http.Client{CheckRedirect: checkGoRedirect, Transport: &http.Transport{
		// Os dois destinos do espelho são da internet: nenhum conta como nome exato.
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			conn, _, err := p.connect(ctx, network, addr, false)
			return conn, err
		},
		ResponseHeaderTimeout: p.Timeout,
	}}
	return p
}

// SetAllowlist troca os destinos permitidos; vale para as conexões seguintes.
func (p *Proxy) SetAllowlist(a Allowlist) { p.policy.Store(&policy{allow: a}) }

func (p *Proxy) allowlist() Allowlist { return p.policy.Load().allow }

// HealthPath diz que o proxy está vivo.
const HealthPath = "/healthz"

// ServeHTTP trata CONNECT (HTTPS) e requisições HTTP simples.
func (p *Proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet && !r.URL.IsAbs() && r.URL.Path == HealthPath {
		_, _ = w.Write([]byte("ok"))
		return
	}
	p.sources.add(sourceIP(r.RemoteAddr))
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

// verdict é a decisão sobre um pedido.
type verdict struct {
	addr, host, ip string
	// owner é de quem é a conexão; vazio, não foi preciso saber, ou não se soube.
	owner string
	// exact diz que quem administra liberou o destino pelo nome inteiro.
	exact bool
	// denied é a decisão que recusou, ou vazio, e cause, qual lista não tem o destino.
	denied, cause string
	policy        *policy
}

// decide confere host, porta e, se há listas por blueprint, de quem é a conexão. Um domínio
// recusado por uma lista fica registrado para a pessoa ver na sandbox.
func (p *Proxy) decide(ctx context.Context, remote, hostport, defaultPort string) verdict {
	host, port, err := net.SplitHostPort(hostport)
	if err != nil {
		host, port = hostport, defaultPort
	}
	v := verdict{host: host, ip: sourceIP(remote), policy: p.policy.Load()}
	if net.ParseIP(host) != nil || !allowedPorts[port] {
		// IPs literais ignoram a allowlist de domínios: sempre bloqueados. Outras
		// portas também, e não há o que liberar na tela.
		v.denied = DecisionDeniedPort
		return v
	}
	v.addr = net.JoinHostPort(host, port)
	// A lista do blueprint não conta: com ela, quem cuida dele faria de um curinga da
	// organização um nome exato.
	v.exact = v.policy.names(protocol.EgressCaller{}, host)
	if !v.policy.narrowed && v.policy.allow.Allowed(host) {
		return v
	}
	wait := callerWait
	if !v.policy.narrowed { // já está recusada
		wait = reportWait
	}
	caller := p.caller(ctx, v.ip, wait)
	v.owner = ownerOf(caller)
	switch {
	case !v.policy.narrowed:
		v.denied, v.cause = DecisionDeniedHost, protocol.CauseOrganization
	case v.owner == "":
		v.denied = DecisionDeniedCaller
		return v
	case parseHosts(caller.Allow).Allowed(host):
		v.exact = v.policy.names(caller, host)
		return v
	default:
		v.denied, v.cause = DecisionDeniedHost, causeOf(caller, host)
		if v.cause != protocol.CauseOrganization {
			v.denied = DecisionDeniedBlueprint
		}
	}
	p.blocked.add(host, caller.Sandbox, v.cause, time.Now())
	return v
}

// caller diz de quem é o endereço; vazio, não se soube.
func (p *Proxy) caller(ctx context.Context, ip string, wait time.Duration) protocol.EgressCaller {
	who := p.callers.Load()
	if who == nil {
		return protocol.EgressCaller{}
	}
	caller, err := who.find(ctx, ip, callerAge, wait)
	if err != nil {
		p.Log.Warn("egress: não se soube de quem é a conexão", "origem", ip, "erro", err)
	}
	return caller
}

// reasons é o que a recusa diz a quem está no terminal.
var reasons = map[string]string{
	protocol.CauseOrganization: "%s não está liberado pela organização. Peça na sandbox, em Destinos recusados.",
	protocol.CauseBlueprint:    "%s está fora da lista do blueprint desta sandbox. Quem cuida dele pode incluir.",
	protocol.CauseLimit:        "%s está fora do alcance desta sandbox: ela veio de um blueprint mais restrito. Uma sandbox nova usa a rede do blueprint atual.",
	protocol.CauseAddress:      "%s está liberado, mas aponta para um endereço da rede interna, que as sandboxes não alcançam. Pedir liberação não resolve: fale com quem administra.",
	protocol.CauseWildcard:     "%s aponta para a rede interna e só está liberado por um curinga. Se for um serviço da sua empresa, peça o nome completo na sandbox, em Destinos recusados.",
}

// deny responde a recusa. details vão só para os registros.
func (p *Proxy) deny(w http.ResponseWriter, r *http.Request, v verdict, details ...any) {
	p.decided(v.denied)
	p.Log.Warn("egress bloqueado", append([]any{"destino", v.host, "origem", r.RemoteAddr, "metodo", r.Method, "decisao", v.denied}, details...)...)
	text := "a plataforma só deixa sair por nome de domínio, nas portas 80 e 443."
	switch v.denied {
	case DecisionDeniedCaller:
		text = "A plataforma não reconheceu esta conexão. Tente de novo; se continuar, avise quem administra."
	case DecisionDeniedHost, DecisionDeniedBlueprint, DecisionDeniedAddress:
		text = fmt.Sprintf(reasons[v.cause], v.host)
	}
	// Num pedido http, sem isto não dá para saber se quem respondeu 403 foi o destino.
	w.Header().Set(protocol.HeaderProxyStatus, protocol.ProxyDenied)
	http.Error(w, text, http.StatusForbidden)
}

func (p *Proxy) handleConnect(w http.ResponseWriter, r *http.Request) {
	v := p.decide(r.Context(), r.RemoteAddr, r.Host, "443")
	if v.denied != "" {
		p.deny(w, r, v)
		return
	}
	addr := v.addr
	f, done := p.start(r.Context(), v)
	defer done()
	upstream, byName, err := p.connect(r.Context(), "tcp", addr, v.exact)
	if inside, ok := errors.AsType[*addressError](err); ok {
		p.denyAddress(w, r, v, inside)
		return
	}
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
	f.onCut(func() {
		_ = client.Close()
		_ = upstream.Close()
	})
	if byName {
		p.reached(r.Context(), f, v)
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
	v := p.decide(r.Context(), r.RemoteAddr, r.URL.Host, "80")
	if v.denied != "" {
		p.deny(w, r, v)
		return
	}
	addr := v.addr
	f, done := p.start(r.Context(), v)
	defer done()
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	f.onCut(cancel)
	out := r.Clone(ctx)
	out.RequestURI = ""
	for _, h := range hopHeaders {
		out.Header.Del(h)
	}
	transport := &http.Transport{
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			conn, byName, err := p.connect(ctx, network, addr, v.exact)
			if byName {
				p.reached(ctx, f, v)
			}
			return conn, err
		},
		ResponseHeaderTimeout: p.Timeout,
	}
	resp, err := transport.RoundTrip(out)
	if inside, ok := errors.AsType[*addressError](err); ok {
		p.denyAddress(w, r, v, inside)
		return
	}
	if err != nil {
		p.decided(DecisionUpstreamError)
		p.Log.Warn("egress: falha na requisição", "destino", addr, "erro", err)
		http.Error(w, "falha ao acessar o destino", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	p.decided(DecisionAllowed)
	p.Log.Info("egress permitido", "destino", addr, "origem", r.RemoteAddr)
	resp.Header.Del(protocol.HeaderProxyStatus) // só este proxy diz que recusou
	for k, vs := range resp.Header {
		for _, v := range vs {
			w.Header().Add(k, v)
		}
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
	f.abortIfCut()
}

// abortIfCut encerra a resposta como interrompida. Sem isso, quem baixa receberia só um
// pedaço e o tomaria pelo arquivo inteiro.
func (f *flow) abortIfCut() {
	if f.wasCut() {
		panic(http.ErrAbortHandler)
	}
}

// ErrNoAllowlist indica configuração sem nenhum domínio permitido.
var ErrNoAllowlist = errors.New("egress: allowlist vazia")
