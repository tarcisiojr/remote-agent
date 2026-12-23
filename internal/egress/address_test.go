package egress

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"remote-agents/internal/netguard"
	"remote-agents/internal/protocol"
)

func TestEnderecosDoDestino(t *testing.T) {
	own := netguard.Ranges{netip.MustParsePrefix("172.20.0.0/16"), netip.MustParsePrefix("fd55::/64")}
	declared, err := ParseRanges("10.20.0.0/16,198.18.0.0/15,172.20.0.0/16,169.254.0.0/16,127.0.0.0/8")
	if err != nil {
		t.Fatal(err)
	}
	const open, exactOnly, declaredOnly, never = "sempre", "nome exato", "faixa declarada", "nunca"
	for addr, want := range map[string]string{
		"8.8.8.8": open, "2606:4700:4700::1111": open, "::ffff:8.8.8.8": open, "64:ff9b::808:808": open,
		"10.0.0.1": exactOnly, "172.16.0.1": exactOnly, "192.168.1.1": exactOnly, "100.64.0.1": exactOnly, "fd12::1": exactOnly,
		"::ffff:10.0.0.1": exactOnly, "64:ff9b::a00:1": exactOnly,
		"10.20.0.1": declaredOnly, "::ffff:10.20.0.1": declaredOnly, "64:ff9b::a14:1": declaredOnly,
		"127.0.0.1": never, "127.8.8.8": never, "::1": never, "0.0.0.0": never, "::": never,
		"169.254.169.254": never, "169.254.170.2": never, "fe80::1": never, "fe80::1%eth0": never,
		"224.0.0.1": never, "ff02::1": never, "255.255.255.255": never,
		"100.100.100.200": never, "168.63.129.16": never, "192.0.0.192": never, "fd00:ec2::254": never, "fd20:ce::254": never,
		"::ffff:127.0.0.1": never, "::ffff:169.254.169.254": never, "64:ff9b::a9fe:a9fe": never, "64:ff9b::7f00:1": never,
		// As redes do proxy, mesmo declaradas.
		"172.20.0.1": never, "::ffff:172.20.0.1": never, "64:ff9b::ac14:1": never, "fd55::9": never,
		// Embutem um IPv4 de um jeito que não se confere.
		"2002:7f00:1::": never, "2001:0:a00:1::": never, "::10.0.0.1": never, "64:ff9b:1::a00:1": never,
		"240.0.0.1": never, "192.0.2.1": never,
	} {
		a := netip.MustParseAddr(addr)
		got := never
		switch {
		case refusal(a, own, nil, false) == "":
			got = open
		case refusal(a, own, declared, false) == "":
			got = declaredOnly
		case refusal(a, own, nil, true) == "":
			got = exactOnly
		case refusal(a, own, declared, true) == "":
			t.Errorf("%s passou com as duas coisas", addr)
		}
		if got != want {
			t.Errorf("%s: %s, esperado %s", addr, got, want)
		}
	}
	// Fora da rede privada, o nome exato não basta.
	if a := netip.MustParseAddr("198.18.0.1"); refusal(a, own, nil, true) == "" || refusal(a, own, declared, false) != "" {
		t.Error("198.18.0.1 só passa declarado")
	}
}

func TestFaixaInvalidaNaPartida(t *testing.T) {
	for _, bad := range []string{"10.0.0.1/8", "rede", "0.0.0.0/0", "10.0.0.0/8 10.1.0.0/16"} {
		if _, err := ParseRanges(bad); err == nil || !strings.Contains(err.Error(), "EGRESS_ALLOWED_CIDRS") {
			t.Errorf("%q: %v", bad, err)
		}
	}
}

func TestRedesDoProxy(t *testing.T) {
	own, err := ownNetworks()
	if err != nil || !own.Contains(netip.MustParseAddr("127.0.0.1")) {
		t.Fatalf("%v %v", own, err)
	}
}

// names responde o DNS: cada consulta de um nome leva a próxima resposta dele, e a última
// se repete.
type names struct {
	mu      sync.Mutex
	answers map[string][][]string
}

func (n *names) next(host string) []string {
	n.mu.Lock()
	defer n.mu.Unlock()
	list := n.answers[host]
	if len(list) == 0 {
		return nil
	}
	if len(list) > 1 {
		n.answers[host] = list[1:]
	}
	return list[0]
}

// resolver sobe um DNS com os nomes. Só há registros A.
func (n *names) resolver(t *testing.T) *net.Resolver {
	t.Helper()
	server, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Close() })
	go func() {
		buf := make([]byte, 1500)
		for {
			size, from, err := server.ReadFrom(buf)
			if err != nil {
				return
			}
			_, _ = server.WriteTo(n.reply(buf[:size]), from)
		}
	}()
	return &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "udp", server.LocalAddr().String())
	}}
}

func (n *names) reply(query []byte) []byte {
	var labels []string
	at := 12
	for query[at] != 0 {
		size := int(query[at])
		labels = append(labels, string(query[at+1:at+1+size]))
		at += 1 + size
	}
	question := query[12 : at+5]
	var ips []string
	if binary.BigEndian.Uint16(query[at+1:]) == 1 { // A
		ips = n.next(strings.Join(labels, "."))
	}
	out := slices.Concat(query[:2], []byte{0x81, 0x80, 0, 1, 0, byte(len(ips)), 0, 0, 0, 0}, question)
	for _, ip := range ips {
		v4 := netip.MustParseAddr(ip).As4()
		out = append(out, 0xc0, 12, 0, 1, 0, 1, 0, 0, 0, 0, 0, 4)
		out = append(out, v4[:]...)
	}
	return out
}

var errReached = errors.New("o teste não sai para a rede")

// guarded é um proxy com o discador de verdade e um DNS falso. O que a conferência deixa
// passar fica anotado e para ali.
type guarded struct {
	*Proxy
	url  string
	logs *bytes.Buffer

	mu      sync.Mutex
	reached []string
}

func newGuarded(t *testing.T, allow string, answers map[string][][]string) *guarded {
	t.Helper()
	g := &guarded{logs: &bytes.Buffer{}}
	g.Proxy = New(ParseAllowlist(allow), slog.New(slog.NewTextHandler(g.logs, nil)))
	g.guard(t, answers)
	ts := httptest.NewServer(g.Proxy)
	t.Cleanup(ts.Close)
	g.url = ts.URL
	return g
}

func (g *guarded) guard(t *testing.T, answers map[string][][]string) {
	g.Dial = nil
	g.networks = func() (netguard.Ranges, error) {
		return netguard.Ranges{netip.MustParsePrefix("172.20.0.0/16")}, nil
	}
	g.dialer.Resolver = (&names{answers: answers}).resolver(t)
	g.dialer.Control = func(_, address string, _ syscall.RawConn) error {
		g.mu.Lock()
		defer g.mu.Unlock()
		g.reached = append(g.reached, address)
		return errReached
	}
}

func (g *guarded) took() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	out := g.reached
	g.reached = nil
	return out
}

// get pede o endereço pelo proxy.
func (g *guarded) get(t *testing.T, target string) (int, string) {
	t.Helper()
	proxyURL, _ := url.Parse(g.url)
	client := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(proxyURL), DisableKeepAlives: true}}
	resp, err := client.Get(target)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(body)
}

func TestNomeLiberadoQueApontaParaDentro(t *testing.T) {
	g := newGuarded(t, "git.example.com exato.example.com proxy.golang.org .curinga.example", map[string][][]string{
		"git.example.com":     {{"10.1.2.3"}},
		"exato.example.com":   {{"172.20.0.5"}},
		"git.curinga.example": {{"10.1.2.3"}},
		"proxy.golang.org":    {{"169.254.169.254"}},
	})
	var decisions []string
	g.Decided = func(d string) { decisions = append(decisions, d) }

	if status, _ := g.get(t, "http://git.example.com/"); status != http.StatusBadGateway || !slices.Equal(g.took(), []string{"10.1.2.3:80"}) {
		t.Errorf("o git interno, liberado pelo nome exato: %d", status)
	}
	for _, target := range []string{"http://exato.example.com/", "http://git.curinga.example/", g.url + "/go/a.b/c/@v/v1.zip"} {
		status, body := g.get(t, target)
		if strings.HasPrefix(target, g.url) { // o espelho Go não é um pedido de proxy
			resp, err := http.Get(target)
			if err != nil {
				t.Fatal(err)
			}
			text, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			status, body = resp.StatusCode, string(text)
		}
		if status != http.StatusForbidden || !strings.Contains(body, "rede interna") || strings.Contains(body, "o nome completo") != strings.Contains(target, "curinga") || strings.Contains(body, "não está liberado") {
			t.Errorf("%s: %d %q", target, status, body)
		}
		for _, ip := range []string{"10.1.2.3", "172.20", "169.254"} {
			if strings.Contains(body, ip) {
				t.Errorf("%s: a resposta conta o endereço: %q", target, body)
			}
		}
	}
	conn, err := net.Dial("tcp", strings.TrimPrefix(g.url, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_, _ = io.WriteString(conn, "CONNECT git.curinga.example:443 HTTP/1.1\r\nHost: x\r\nConnection: close\r\n\r\n")
	if answer, _ := io.ReadAll(conn); !strings.HasPrefix(string(answer), "HTTP/1.1 403") || !strings.Contains(string(answer), "rede interna") {
		t.Errorf("CONNECT: %q", answer)
	}
	if got := g.took(); len(got) != 0 {
		t.Errorf("conexões abertas: %v", got)
	}
	if !slices.Contains(decisions, DecisionDeniedAddress) || slices.Contains(decisions, DecisionAllowed) {
		t.Errorf("decisões: %v", decisions)
	}
	// Quem administra acha o endereço e o motivo nos registros do proxy.
	if logs := g.logs.String(); !strings.Contains(logs, "endereco=10.1.2.3") || !strings.Contains(logs, AllowedCIDRsEnv) {
		t.Errorf("registros: %s", logs)
	}
	blocked := g.blocked.take()
	// Só o que está na rede da empresa por um curinga se resolve com o nome completo.
	if len(blocked) != 3 || slices.ContainsFunc(blocked, func(b protocol.EgressBlock) bool {
		return (b.Cause == protocol.CauseWildcard) != (b.Host == "git.curinga.example") || b.Cause != protocol.CauseWildcard && b.Cause != protocol.CauseAddress
	}) {
		t.Errorf("recusas: %+v", blocked)
	}
}

func TestFaixaDeclaradaAbreOCuringa(t *testing.T) {
	g := newGuarded(t, ".curinga.example", map[string][][]string{"git.curinga.example": {{"10.1.2.3"}}, "b.curinga.example": {{"10.9.0.1"}}})
	g.Declared, _ = ParseRanges("10.1.0.0/16")
	if status, _ := g.get(t, "http://git.curinga.example/"); status != http.StatusBadGateway || !slices.Equal(g.took(), []string{"10.1.2.3:80"}) {
		t.Errorf("na faixa: %d", status)
	}
	if status, _ := g.get(t, "http://b.curinga.example/"); status != http.StatusForbidden || len(g.took()) != 0 {
		t.Errorf("fora da faixa: %d", status)
	}
}

// Só o endereço público é usado, e o interno não vira a causa quando é o público que falha.
func TestNomeComVariosEnderecos(t *testing.T) {
	g := newGuarded(t, ".curinga.example", map[string][][]string{
		"dois.curinga.example":  {{"10.1.2.3", "8.8.8.8"}},
		"tres.curinga.example":  {{"8.8.8.8", "169.254.169.254", "127.0.0.1"}},
		"todos.curinga.example": {{"10.1.2.3", "127.0.0.1"}},
	})
	for _, host := range []string{"dois", "tres"} {
		if status, _ := g.get(t, "http://"+host+".curinga.example/"); status != http.StatusBadGateway || !slices.Equal(g.took(), []string{"8.8.8.8:80"}) {
			t.Errorf("%s: %d", host, status)
		}
	}
	if status, _ := g.get(t, "http://todos.curinga.example/"); status != http.StatusForbidden || len(g.took()) != 0 {
		t.Errorf("todos internos: %d", status)
	}
	// Um deles nunca se alcança: não se promete que o nome completo resolva.
	if got := g.blocked.take(); len(got) != 1 || got[0].Cause != protocol.CauseAddress {
		t.Errorf("causa: %+v", got)
	}
}

func TestDNSQueMudaEntreDuasConsultas(t *testing.T) {
	g := newGuarded(t, ".curinga.example", map[string][][]string{"muda.curinga.example": {{"8.8.8.8"}, {"169.254.169.254"}}})
	if status, _ := g.get(t, "http://muda.curinga.example/"); status != http.StatusBadGateway || !slices.Equal(g.took(), []string{"8.8.8.8:80"}) {
		t.Errorf("a primeira: %d", status)
	}
	if status, _ := g.get(t, "http://muda.curinga.example/"); status != http.StatusForbidden || len(g.took()) != 0 {
		t.Errorf("a segunda: %d", status)
	}
}

func TestSemSaberAsRedesNaoConecta(t *testing.T) {
	g := newGuarded(t, "git.example.com", map[string][][]string{"git.example.com": {{"8.8.8.8"}}})
	g.networks = func() (netguard.Ranges, error) { return nil, errors.New("fora") }
	if status, _ := g.get(t, "http://git.example.com/"); status != http.StatusBadGateway || len(g.took()) != 0 {
		t.Errorf("%d", status)
	}
}

// O nome exato é o de quem administra: incluí-lo na lista do blueprint não abre a rede
// interna, e liberá-lo ao blueprint, sim. A recusa vai para a sandbox que a causou.
func TestNomeExatoComListas(t *testing.T) {
	const ip = "10.7.7.7"
	inList := sandboxCaller("sbx-lista", []string{".corp.example"}, []string{"git.corp.example"}, nil)
	inList.Allow = []string{"git.corp.example"}
	granted := sandboxCaller("sbx-liberada", []string{".corp.example"}, nil, nil)
	granted.Granted = []string{"git.corp.example"}
	cp := &controlPlane{policy: protocol.EgressPolicy{Allow: []string{".corp.example"}, Narrowed: true}, callers: map[string]protocol.EgressCaller{"127.0.0.1": inList}}
	f := newFollower(t, cp, "")
	g := &guarded{Proxy: f.Proxy, logs: &bytes.Buffer{}}
	g.guard(t, map[string][][]string{"git.corp.example": {{ip}}})
	ts := httptest.NewServer(g.Proxy)
	defer ts.Close()
	g.url = ts.URL

	if status, _ := g.get(t, "http://git.corp.example/"); status != http.StatusForbidden || len(g.took()) != 0 {
		t.Errorf("só na lista do blueprint: %d", status)
	}
	if got := g.blocked.take(); len(got) != 1 || got[0].Sandbox != "sbx-lista" || got[0].Cause != protocol.CauseWildcard {
		t.Errorf("recusas: %+v", got)
	}
	cp.change(func() { cp.callers["127.0.0.1"] = granted })
	deadline := time.Now().Add(3 * callerAge)
	for {
		status, _ := g.get(t, "http://git.corp.example/")
		if status == http.StatusBadGateway && slices.Equal(g.took(), []string{ip + ":80"}) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("liberado ao blueprint pelo nome exato: %d", status)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// remoteAs é uma conexão que diz vir de outro endereço: o teste não alcança a rede interna.
type remoteAs struct {
	net.Conn
	addr net.Addr
}

func (c remoteAs) RemoteAddr() net.Addr { return c.addr }

// Um curinga cobre o nome, mas quem abriu a conexão para a rede interna foi o nome completo:
// sem ele, ela é cortada. A que não precisou dele continua.
func TestCortaQuemPerdeuONomeCompleto(t *testing.T) {
	const me, host, inside, outside = "127.0.0.1", "git.corp.example", "10.7.7.7", "8.8.8.8"
	narrowed := func(allow ...string) protocol.EgressPolicy {
		return protocol.EgressPolicy{Allow: allow, Narrowed: true}
	}
	granted := func(hosts ...string) protocol.EgressCaller {
		c := sandboxCaller("sbx-a", []string{".corp.example"}, nil, nil)
		c.Granted = hosts
		return c
	}
	wide, all := narrowed(".corp.example"), protocol.EgressPolicy{Allow: []string{".corp.example"}}
	for name, c := range map[string]struct {
		before, after protocol.EgressPolicy
		who, then     protocol.EgressCaller
		ip, declared  string
		during, open  bool // a mudança chega com a conexão abrindo; o túnel continua
	}{
		"liberação encerrada":         {before: wide, after: wide, who: granted(host), then: granted(), ip: inside},
		"durante a abertura":          {before: wide, after: wide, who: granted(host), then: granted(), ip: inside, during: true},
		"a última liberação":          {before: wide, after: all, who: granted(host), ip: inside},
		"a organização tira o nome":   {before: protocol.EgressPolicy{Allow: []string{".corp.example", host}}, after: all, ip: inside},
		"a organização ainda o tem":   {before: narrowed(".corp.example", host), after: narrowed(".corp.example", host), who: granted(host), then: granted(), ip: inside, open: true},
		"nada mudou":                  {before: wide, after: wide, who: granted(host), then: granted(host), ip: inside, open: true},
		"o nome leva à internet":      {before: wide, after: wide, who: granted(host), then: granted(), ip: outside, open: true},
		"a faixa interna é declarada": {before: wide, after: wide, who: granted(host), then: granted(), ip: inside, declared: "10.0.0.0/8", open: true},
	} {
		for _, plain := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, http %v", name, plain), func(t *testing.T) {
				cp := &controlPlane{policy: c.before, callers: map[string]protocol.EgressCaller{me: c.who}}
				f := newFollower(t, cp, "")
				change := func() {
					cp.change(func() { cp.policy, cp.callers[me] = c.after, c.then })
					if err := f.syncOnce(context.Background(), f.src); err != nil {
						t.Error(err)
					}
				}
				target := echo(t)
				if plain {
					target = dripping(t)
				}
				f.Dial = nil
				f.networks = func() (netguard.Ranges, error) { return nil, nil }
				f.Declared, _ = ParseRanges(c.declared)
				f.dial = func(ctx context.Context, d *net.Dialer, network, addr string) (net.Conn, error) {
					_, port, _ := net.SplitHostPort(addr)
					to := netip.MustParseAddrPort(net.JoinHostPort(c.ip, port))
					if err := d.Control(network, to.String(), nil); err != nil {
						return nil, err
					}
					conn, err := (&net.Dialer{}).DialContext(ctx, network, target)
					if err != nil {
						return nil, err
					}
					if c.during {
						change()
					}
					return remoteAs{conn, net.TCPAddrFromAddrPort(to)}, nil
				}
				proxy := httptest.NewServer(f)
				defer proxy.Close()
				alive, stop := tunnelAlive(t, proxy, host)
				if plain {
					alive, stop = downloadAlive(t, proxy, host)
				}
				defer stop()
				if !c.during {
					if !alive() {
						t.Fatal("não abriu")
					}
					change()
				}
				if got := alive(); got != c.open {
					t.Fatalf("aberta = %v, esperado %v", got, c.open)
				}
			})
		}
	}
}

// tunnelAlive abre um túnel TLS e devolve quem diz se ele ainda responde.
func tunnelAlive(t *testing.T, proxy *httptest.Server, host string) (alive func() bool, stop func()) {
	t.Helper()
	raw, err := net.Dial("tcp", proxy.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	fmt.Fprintf(raw, "CONNECT %s:443 HTTP/1.1\r\nHost: %s:443\r\n\r\n", host, host)
	head := make([]byte, len("HTTP/1.1 200 Connection Established\r\n\r\n"))
	_, _ = io.ReadFull(raw, head)
	c := tls.Client(raw, &tls.Config{ServerName: host, InsecureSkipVerify: true}) //nolint:gosec // certificado de teste
	return func() bool { return says(c) }, func() { _ = raw.Close() }
}

// downloadAlive começa um download que não acaba e devolve quem diz se ele ainda chega.
func downloadAlive(t *testing.T, proxy *httptest.Server, host string) (alive func() bool, stop func()) {
	t.Helper()
	raw, err := net.Dial("tcp", proxy.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	fmt.Fprintf(raw, "GET http://%s/ HTTP/1.1\r\nHost: %s\r\n\r\n", host, host)
	return func() bool { // mais do que cabe nos buffers do caminho
		_ = raw.SetReadDeadline(time.Now().Add(5 * time.Second))
		n, err := io.CopyN(io.Discard, raw, 32<<20)
		return err == nil && n == 32<<20
	}, func() { _ = raw.Close() }
}

// dripping é um servidor HTTP cuja resposta não acaba.
func dripping(t *testing.T) string {
	t.Helper()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		chunk := make([]byte, 64<<10)
		for r.Context().Err() == nil {
			if _, err := w.Write(chunk); err != nil {
				return
			}
		}
	}))
	t.Cleanup(func() { ts.CloseClientConnections(); ts.Close() })
	return ts.Listener.Addr().String()
}
