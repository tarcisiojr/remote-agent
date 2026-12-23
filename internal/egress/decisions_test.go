package egress

import (
	"context"
	"io"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestCadaDecisaoEAvisada(t *testing.T) {
	backend := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer backend.Close()
	plain := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer plain.Close()
	p := New(ParseAllowlist("ok.example fora.example"), quiet)
	p.Dial = func(ctx context.Context, network, addr string) (net.Conn, error) {
		target := strings.TrimPrefix(plain.URL, "http://")
		if strings.HasSuffix(addr, ":443") {
			target = strings.TrimPrefix(backend.URL, "https://")
		}
		if strings.HasPrefix(addr, "fora.") {
			target = "127.0.0.1:1"
		}
		var d net.Dialer
		return d.DialContext(ctx, network, target)
	}
	var mu sync.Mutex
	got := map[string]int{}
	p.Decided = func(decision string) {
		mu.Lock()
		defer mu.Unlock()
		got[decision]++
	}
	proxy := httptest.NewServer(p)
	defer proxy.Close()
	proxyURL, _ := url.Parse(proxy.URL)
	client := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(proxyURL)}}
	for _, u := range []string{"http://ok.example/", "http://fora.example/", "http://evil.example/", "http://ok.example:22/", "http://10.0.0.1/"} {
		resp, err := client.Get(u)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
	}
	_, _ = tunnelTo(t, proxy, "ok.example:443", "ok.example")
	_, _ = tunnelTo(t, proxy, "ok.example:443", "evil.example")
	conn, _ := connect(t, proxy, "fora.example:443")
	conn.Close()
	want := map[string]int{DecisionAllowed: 2, DecisionDeniedHost: 1, DecisionDeniedPort: 2, DecisionDeniedTLSName: 1, DecisionUpstreamError: 2}
	deadline := time.Now().Add(5 * time.Second)
	for {
		mu.Lock()
		same := maps.Equal(got, want)
		mu.Unlock()
		if same {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("decisões: %v, esperava %v", got, want)
		}
		time.Sleep(5 * time.Millisecond)
	}
	// Duas dependem do control plane (TestCadaSandboxComASuaLista), e uma, do endereço do
	// destino (TestNomeLiberadoQueApontaParaDentro).
	if len(want)+3 != len(Decisions) {
		t.Error("Decisions precisa ter todas")
	}
}

func TestVidaDoProxy(t *testing.T) {
	proxy := newProxy(t, "x.com", "127.0.0.1:1")
	resp, err := http.Get(proxy.URL + HealthPath)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if body, _ := io.ReadAll(resp.Body); resp.StatusCode != http.StatusOK || string(body) != "ok" {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
}

func TestSincroniaAvisaOResultado(t *testing.T) {
	fake := &fakePolicy{fail: true}
	ts := httptest.NewServer(fake)
	defer ts.Close()
	results := make(chan error, 10)
	p := New(Allowlist{}, quiet)
	p.Synced = func(err error) {
		if err != nil {
			fake.set(false, "pypi.org")
		}
		select {
		case results <- err:
		default:
		}
	}
	go p.FollowPolicy(t.Context(), PolicySource{URL: ts.URL, Token: "segredo", Interval: time.Millisecond})
	if err := <-results; err == nil {
		t.Error("a primeira consulta falhou e não foi avisada")
	}
	if err := <-results; err != nil {
		t.Errorf("a segunda deu certo: %v", err)
	}
}
