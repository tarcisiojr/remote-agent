package egress

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"remote-agents/internal/protocol"
)

var quiet = slog.New(slog.NewTextHandler(io.Discard, nil))

func TestAllowlist(t *testing.T) {
	a := ParseAllowlist(".anthropic.com, gitlab.com\n registry.npmjs.org ,")
	tests := map[string]bool{
		"api.anthropic.com":  true,
		"anthropic.com":      true,
		"API.Anthropic.com.": true,
		"gitlab.com":         true,
		"evil.gitlab.com":    false,
		"registry.npmjs.org": true,
		"anthropic.com.evil": false,
		"exemplo.com":        false,
		"":                   false,
	}
	for host, want := range tests {
		if got := a.Allowed(host); got != want {
			t.Errorf("Allowed(%q) = %v, esperado %v", host, got, want)
		}
	}
}

// upstream finge ser a internet: qualquer host:porta vai para o servidor de teste.
func newProxy(t *testing.T, allow string, target string) *httptest.Server {
	t.Helper()
	p := New(ParseAllowlist(allow), quiet)
	p.Dial = func(ctx context.Context, network, _ string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, network, target)
	}
	ts := httptest.NewServer(p)
	t.Cleanup(ts.Close)
	return ts
}

func TestHTTPPermitidoEBloqueado(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Destino", r.Host)
		w.Header().Set(protocol.HeaderProxyStatus, protocol.ProxyDenied) // um site que imita a recusa
		fmt.Fprint(w, "olá do destino")
	}))
	defer backend.Close()
	proxy := newProxy(t, "deb.debian.org", strings.TrimPrefix(backend.URL, "http://"))
	proxyURL, _ := url.Parse(proxy.URL)
	client := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(proxyURL)}}

	resp, err := client.Get("http://deb.debian.org/debian/dists")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || string(body) != "olá do destino" || resp.Header.Get("X-Destino") != "deb.debian.org" || resp.Header.Get(protocol.HeaderProxyStatus) != "" {
		t.Fatalf("permitido: %d %q %v", resp.StatusCode, body, resp.Header)
	}

	for _, u := range []string{"http://exfiltra.com/", "http://deb.debian.org:8080/", "http://10.0.0.1/"} {
		resp, err := client.Get(u)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden || resp.Header.Get(protocol.HeaderProxyStatus) != protocol.ProxyDenied {
			t.Errorf("%s: esperava o 403 do proxy, veio %d %v", u, resp.StatusCode, resp.Header)
		}
	}
}

func TestRequisicaoNaoProxy(t *testing.T) {
	proxy := newProxy(t, "x.com", "127.0.0.1:1")
	resp, err := http.Get(proxy.URL + "/caminho")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("status %d", resp.StatusCode)
	}
}

func TestHTTPDestinoForaDoAr(t *testing.T) {
	proxy := newProxy(t, "x.com", "127.0.0.1:1")
	proxyURL, _ := url.Parse(proxy.URL)
	client := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(proxyURL)}}
	resp, err := client.Get("http://x.com/")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadGateway {
		t.Fatalf("status %d", resp.StatusCode)
	}
}

// connect abre um túnel CONNECT pelo proxy e devolve a conexão.
func connect(t *testing.T, proxy *httptest.Server, target string) (net.Conn, int) {
	t.Helper()
	conn, err := net.Dial("tcp", strings.TrimPrefix(proxy.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	fmt.Fprintf(conn, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\n", target, target)
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatal(err)
	}
	return conn, resp.StatusCode
}

// tunnelTo faz o TLS por dentro do túnel, com o nome pedido, e baixa a página.
func tunnelTo(t *testing.T, proxy *httptest.Server, target, name string) (string, error) {
	t.Helper()
	conn, status := connect(t, proxy, target)
	defer conn.Close()
	if status != 200 {
		t.Fatalf("status %d", status)
	}
	c := tls.Client(conn, &tls.Config{ServerName: name, InsecureSkipVerify: true}) //nolint:gosec // certificado de teste
	if _, err := fmt.Fprint(c, "GET / HTTP/1.0\r\n\r\n"); err != nil {
		return "", err
	}
	body, err := io.ReadAll(c)
	return string(body), err
}

func TestConnectConfereONomeNoTLS(t *testing.T) {
	backend := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "nome:", r.TLS.ServerName)
	}))
	defer backend.Close()
	proxy := newProxy(t, ".anthropic.com", backend.Listener.Addr().String())

	for _, name := range []string{"api.anthropic.com", "API.anthropic.com"} {
		if body, err := tunnelTo(t, proxy, "api.anthropic.com:443", name); err != nil || !strings.Contains(strings.ToLower(body), "nome:api.anthropic.com") {
			t.Fatalf("%s: %q %v", name, body, err)
		}
	}
	for _, name := range []string{"evil.com", "outro.anthropic.com", ""} {
		if body, err := tunnelTo(t, proxy, "api.anthropic.com:443", name); err == nil || body != "" {
			t.Errorf("%q deveria ser recusado: %q %v", name, body, err)
		}
	}
	// Sem TLS, o proxy não sabe com quem a sandbox fala.
	conn, _ := connect(t, proxy, "api.anthropic.com:443")
	defer conn.Close()
	fmt.Fprint(conn, "GET / HTTP/1.1\r\nHost: evil.com\r\n\r\n")
	if data, _ := io.ReadAll(conn); len(data) != 0 {
		t.Fatalf("sem TLS deveria fechar: %q", data)
	}
}

// goUpstream finge ser o proxy do Go e o depósito dele.
func goUpstream(t *testing.T, allow string) (*httptest.Server, *[]*http.Request) {
	t.Helper()
	var seen []*http.Request
	backend := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r)
		switch {
		case strings.HasSuffix(r.URL.Path, "grande.zip"):
			http.Redirect(w, r, "https://storage.googleapis.com/proxy-golang-org-prod/x?sig=1", http.StatusFound)
		case strings.HasSuffix(r.URL.Path, "bucket.zip"):
			http.Redirect(w, r, "https://storage.googleapis.com/outro/x", http.StatusFound)
		case strings.HasSuffix(r.URL.Path, "fuga.zip"):
			http.Redirect(w, r, "https://storage.googleapis.com/proxy-golang-org-prod/../outro/x", http.StatusFound)
		case strings.HasSuffix(r.URL.Path, "ausente.zip"):
			http.NotFound(w, r)
		default:
			fmt.Fprint(w, r.Host, r.URL.Path)
		}
	}))
	t.Cleanup(backend.Close)
	p := New(ParseAllowlist(allow), quiet)
	p.Dial = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, backend.Listener.Addr().String())
	}
	p.goClient.Transport.(*http.Transport).TLSClientConfig = &tls.Config{InsecureSkipVerify: true} //nolint:gosec // certificado de teste
	ts := httptest.NewServer(p)
	t.Cleanup(ts.Close)
	return ts, &seen
}

func TestEspelhoGo(t *testing.T) {
	proxy, seen := goUpstream(t, "proxy.golang.org")
	for file, want := range map[string]struct {
		status int
		body   string
	}{
		"a.b/c/@v/v1.zip":       {200, "proxy.golang.org/a.b/c/@v/v1.zip"},
		"a.b/!c/@v/grande.zip":  {200, "storage.googleapis.com/proxy-golang-org-prod/x"},
		"a.b/c/@v/bucket.zip":   {502, "falha"},
		"a.b/c/@v/fuga.zip":     {502, "falha"},
		"a.b/c/@v/ausente.zip":  {404, ""},
		"a.b/c/@v/v1.zip?d=seg": {400, ""},
		"a.b/%2e%2e/c":          {400, ""},
	} {
		req, _ := http.NewRequest(http.MethodGet, proxy.URL+"/go/"+file, nil)
		req.Header.Set("X-Segredo", "x")
		resp, err := http.DefaultTransport.RoundTrip(req)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != want.status || !strings.Contains(string(body), want.body) {
			t.Errorf("%s: %d %q", file, resp.StatusCode, body)
		}
	}
	for _, r := range *seen {
		if r.Header.Get("X-Segredo") != "" {
			t.Fatal("cabeçalhos da sandbox não podem sair")
		}
	}
	resp, err := http.Post(proxy.URL+"/go/a", "text/plain", strings.NewReader("dados"))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("envio: %d", resp.StatusCode)
	}
	closed, _ := goUpstream(t, "x.com")
	resp, err = http.Get(closed.URL + "/go/a")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("fora da allowlist: %d", resp.StatusCode)
	}
}

func TestConnectBloqueado(t *testing.T) {
	proxy := newProxy(t, ".anthropic.com", "127.0.0.1:1")
	for _, target := range []string{"exfiltra.com:443", "api.anthropic.com:22", "1.2.3.4:443"} {
		conn, status := connect(t, proxy, target)
		conn.Close()
		if status != http.StatusForbidden {
			t.Errorf("%s: esperava 403, veio %d", target, status)
		}
	}
}

func TestConnectDestinoForaDoAr(t *testing.T) {
	proxy := newProxy(t, ".anthropic.com", "127.0.0.1:1")
	conn, status := connect(t, proxy, "api.anthropic.com:443")
	conn.Close()
	if status != http.StatusBadGateway {
		t.Fatalf("status %d", status)
	}
}

func TestErroDeAllowlistVazia(t *testing.T) {
	if !errors.Is(ErrNoAllowlist, ErrNoAllowlist) {
		t.Fatal("sentinela")
	}
}
