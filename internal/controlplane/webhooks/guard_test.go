package webhooks

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
)

// refused são endereços que nenhum webhook alcança sem uma exceção.
var refused = []string{
	"127.0.0.1", "127.8.8.8", "0.0.0.0", "10.0.0.1", "172.16.0.1", "172.31.255.255", "192.168.1.1", // de dentro
	"169.254.169.254", "169.254.170.2", "168.63.129.16", "100.100.100.200", // metadados das nuvens
	"100.64.0.1", "100.127.255.254", // CGNAT
	"192.0.0.1", "192.0.2.1", "192.88.99.1", "198.18.0.1", "198.51.100.1", "203.0.113.1", "224.0.0.1", "239.1.1.1", "240.0.0.1", "255.255.255.255",
	"::", "::1", "fe80::1", "fec0::1", "fc00::1", "fd12:3456::1", "fd00:ec2::254", "ff02::1", "100::1", "2001:db8::1", "3fff::1",
	// IPv4 dentro de IPv6: mapeado, compatível, NAT64, 6to4 e Teredo.
	"::ffff:127.0.0.1", "::ffff:10.0.0.1", "::ffff:169.254.169.254", "::127.0.0.1", "64:ff9b::a00:1", "64:ff9b:1::a00:1", "2002:7f00:1::", "2001:0:a00:1::",
}

func TestEnderecosProibidos(t *testing.T) {
	for _, addr := range refused {
		if (Guard{}).Allows(netip.MustParseAddr(addr)) {
			t.Errorf("%s passou", addr)
		}
	}
	for _, addr := range []string{"8.8.8.8", "1.1.1.1", "172.32.0.1", "100.128.0.1", "2606:4700:4700::1111", "::ffff:8.8.8.8"} {
		if !(Guard{}).Allows(netip.MustParseAddr(addr)) {
			t.Errorf("%s foi recusado", addr)
		}
	}
	if (Guard{}).Allows(netip.Addr{}) || (Guard{}).Allows(netip.MustParseAddr("fe80::1%en0")) {
		t.Error("endereço inválido ou com zona passou")
	}
	if err := (Guard{}).control("tcp", "sem porta", nil); err == nil {
		t.Error("endereço que não se lê passou")
	}
}

func TestExcecoesDaInstalacao(t *testing.T) {
	g, err := NewGuard(" 10.20.0.0/16, ,fd12::/48,169.254.0.0/16,192.0.0.0/24,fd00:ec2::/48,fd20:ce::/48,fd00:c1::/48,fd00:42::/48")
	if err != nil {
		t.Fatal(err)
	}
	for addr, want := range map[string]bool{
		"10.20.1.1": true, "::ffff:10.20.1.1": true, "10.21.0.1": false, "fd12::1": true, "fd13::1": false, "127.0.0.1": false,
		"192.0.0.1": true, "192.0.0.192": false, "fd00:ec2::254": false, "fd00:ec2::23": false, "fd20:ce::1": true, "fd20:ce::254": false,
		"fd00:c1::a9fe:a9fe": false, "fd00:42::42": false,
		"169.254.169.254": false, // as credenciais da máquina não saem nem com exceção
	} {
		if g.Allows(netip.MustParseAddr(addr)) != want {
			t.Errorf("%s: %v", addr, !want)
		}
	}
	for _, bad := range []string{"10.20.0.1/16", "10.20.0.0", "rede", "0.0.0.0/0", "::/0", "::ffff:10.0.0.0/104", "fd00::/8", "fd12::/47", "2000::/3",
		"::/96", "64:ff9b::/96", "64:ff9b::a9fe:a9fe/128", "64:ff9b:1::/48", "2002:a9fe:a9fe::/48", "2001:0:a00::/48"} {
		if _, err := NewSender(bad, ""); err == nil || !strings.Contains(err.Error(), "CP_WEBHOOK_ALLOWED_CIDRS") {
			t.Errorf("%q: %v", bad, err)
		}
	}
	for _, bad := range []string{"proxy:3128", "socks5://proxy", "http://", "http://user:segredo@%zz"} {
		if _, err := NewSender("", bad); err == nil || strings.Contains(err.Error(), "segredo") {
			t.Errorf("proxy %q: %v", bad, err)
		}
	}
}

// target é um destino em 127.0.0.1, que conta as conexões que recebe.
type target struct {
	*httptest.Server
	conns atomic.Int32
}

func newTarget(t *testing.T, h http.HandlerFunc) *target {
	t.Helper()
	tg := &target{}
	tg.Server = httptest.NewUnstartedServer(h)
	tg.Config.ConnState = func(_ net.Conn, s http.ConnState) {
		if s == http.StateNew {
			tg.conns.Add(1)
		}
	}
	tg.StartTLS()
	t.Cleanup(tg.Close)
	return tg
}

// loopback é um Sender com a exceção para 127.0.0.1, que confia em tg.
func loopback(t *testing.T, tg *target) *Sender {
	t.Helper()
	s, err := NewSender("127.0.0.0/8", "")
	if err != nil {
		t.Fatal(err)
	}
	trust(s, tg)
	return s
}

func trust(s *Sender, tg *target) {
	s.client.Transport.(*http.Transport).TLSClientConfig.RootCAs = tg.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs
}

func post(s *Sender, to string) reply {
	host := strings.TrimPrefix(to, "https://")
	host, _, _ = strings.Cut(host, "/")
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	return s.send(context.Background(), to, host, "evt-1", "{}", "v1,x", time.Now())
}

// Sem a exceção, nada chega a abrir conexão: nem pelo IP, nem por um nome que
// leva para dentro. Quem pediu lê o mesmo de um nome que não existe.
func TestDestinoInternoNaoRecebeConexao(t *testing.T) {
	tg := newTarget(t, func(http.ResponseWriter, *http.Request) {})
	s, err := NewSender("", "")
	if err != nil {
		t.Fatal(err)
	}
	trust(s, tg)
	_, port, _ := net.SplitHostPort(tg.Listener.Addr().String())
	for _, to := range []string{tg.URL, "https://localhost:" + port, "https://[::ffff:127.0.0.1]:" + port, "https://nao-existe.invalid:" + port} {
		if r := post(s, to); r != (reply{err: cp.ErrorAddress}) {
			t.Errorf("%s: %+v", to, r)
		}
	}
	if n := tg.conns.Load(); n != 0 {
		t.Errorf("%d conexões abertas", n)
	}
	if s.AllowsHost("10.0.0.1") || !s.AllowsHost("8.8.8.8") || !s.AllowsHost("example.com") {
		t.Error("a conferência do IP escrito no endereço")
	}
}

// O nome responde um endereço bom na conferência e um de dentro na conexão: quem
// decide é o IP da conexão.
func TestNomeQueMudaDeEndereco(t *testing.T) {
	tg := newTarget(t, func(http.ResponseWriter, *http.Request) {})
	s, err := NewSender("", "")
	if err != nil {
		t.Fatal(err)
	}
	transport := s.client.Transport.(*http.Transport)
	dial := transport.DialContext
	lookups := []string{"8.8.8.8", "127.0.0.1"}
	transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		if !s.AllowsHost(lookups[0]) {
			t.Fatal("o primeiro endereço é bom")
		}
		_, port, _ := net.SplitHostPort(tg.Listener.Addr().String())
		return dial(ctx, network, net.JoinHostPort(lookups[1], port))
	}
	if r := post(s, "https://muda.example.com/x"); r.err != cp.ErrorAddress || tg.conns.Load() != 0 {
		t.Errorf("%+v, %d conexões", r, tg.conns.Load())
	}
}

func TestRespostasDoDestino(t *testing.T) {
	inside := newTarget(t, func(http.ResponseWriter, *http.Request) {})
	var got http.Header
	tg := newTarget(t, func(w http.ResponseWriter, r *http.Request) {
		got = r.Header
		switch r.URL.Path {
		case "/ok":
			w.WriteHeader(http.StatusAccepted)
		case "/para-dentro":
			http.Redirect(w, r, inside.URL, http.StatusTemporaryRedirect)
		case "/enorme":
			for range 1 << 10 {
				if _, err := w.Write(make([]byte, 64<<10)); err != nil {
					return
				}
			}
		case "/cabeçalho":
			w.Header().Set("X", strings.Repeat("a", 64<<10))
		case "/cai":
			panic(http.ErrAbortHandler)
		default:
			w.WriteHeader(http.StatusInternalServerError)
		}
	})
	s := loopback(t, tg)
	for path, want := range map[string]reply{
		"/ok":             {status: 202},
		"/enorme":         {status: 200},
		"/para-dentro":    {status: 307, err: cp.ErrorRejected},
		"/quebrado":       {status: 500, err: cp.ErrorRejected},
		"/cabe%C3%A7alho": {err: cp.ErrorNoAnswer},
		"/cai":            {err: cp.ErrorNoAnswer},
	} {
		r := post(s, tg.URL+path)
		if r.took <= 0 {
			t.Errorf("%s: sem duração", path)
		}
		if r.took = 0; r != want || r.ok() != (want.err == "") {
			t.Errorf("%s: %+v, esperado %+v", path, r, want)
		}
	}
	if inside.conns.Load() != 0 {
		t.Error("o redirecionamento foi seguido")
	}
	if got.Get("webhook-id") != "evt-1" || got.Get("webhook-signature") != "v1,x" || got.Get("webhook-timestamp") == "" || got.Get("Content-Type") != "application/json" {
		t.Errorf("cabeçalhos: %v", got)
	}

	strict, _ := NewSender("127.0.0.0/8", "")
	if r := post(strict, tg.URL+"/ok"); r.err != cp.ErrorTLS {
		t.Errorf("certificado de ninguém: %+v", r)
	}
	plain := httptest.NewServer(http.NotFoundHandler())
	defer plain.Close()
	if r := post(s, strings.Replace(plain.URL, "http:", "https:", 1)); r.err != cp.ErrorTLS {
		t.Errorf("sem TLS: %+v", r)
	}
	tg.Close()
	if r := post(s, tg.URL+"/ok"); r.err != cp.ErrorNoAnswer {
		t.Errorf("destino fora do ar: %+v", r)
	}
	if r := s.send(context.Background(), "https://exa mple/", "example.com", "", "", "", time.Now()); r.err != cp.ErrorAddress {
		t.Errorf("endereço que não se lê: %+v", r)
	}
}

// HTTP_PROXY não vale; o proxy da instalação vale, e o IP proibido nem chega a
// ele.
func TestProxyDeSaida(t *testing.T) {
	var asked []string
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.Method+" "+r.Host)
		w.WriteHeader(http.StatusForbidden)
	}))
	defer proxy.Close()
	t.Setenv("HTTPS_PROXY", proxy.URL)
	direct, _ := NewSender("", "")
	if r := post(direct, "https://nao-existe.invalid/x"); r.err != cp.ErrorAddress || len(asked) != 0 {
		t.Errorf("o proxy do ambiente foi usado: %+v %v", r, asked)
	}
	s, err := NewSender("", proxy.URL)
	if err != nil {
		t.Fatal(err)
	}
	if r := post(s, "https://hooks.example.com/x"); r.err != cp.ErrorNoAnswer || len(asked) != 1 || asked[0] != "CONNECT hooks.example.com:443" {
		t.Errorf("pelo proxy: %+v %v", r, asked)
	}
	if r := post(s, "https://169.254.169.254/x"); r.err != cp.ErrorAddress || len(asked) != 1 {
		t.Errorf("IP proibido: %+v %v", r, asked)
	}
}
