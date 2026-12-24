package scm

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"testing"
)

// jumpServer manda ao destino que o teste escolhe e guarda as credenciais que recebeu.
func jumpServer(t *testing.T, handle http.HandlerFunc) (string, *[]string) {
	t.Helper()
	seen := []string{}
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.Header.Get("Authorization"))
		handle(w, r)
	}))
	t.Cleanup(ts.Close)
	return ts.URL, &seen
}

func TestTailSegueSemACredencial(t *testing.T) {
	ctx, header := context.Background(), http.Header{"Authorization": {"Bearer segredo"}}
	files, seen := jumpServer(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(strings.Repeat("x", 100000) + "fim"))
	})
	api, own := jumpServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/aqui":
			http.Redirect(w, r, "/log", http.StatusFound)
		case "/log":
			_, _ = w.Write([]byte("curto"))
		case "/fora":
			http.Redirect(w, r, files+"/arquivo?sig=chave", http.StatusFound)
		}
	})
	if got, err := caller().Tail(ctx, api+"/fora", header, 5); err != nil || string(got) != "xxfim" {
		t.Fatalf("outro servidor: %q %v", got, err)
	}
	if len(*seen) != 1 || (*seen)[0] != "" {
		t.Errorf("a credencial foi a outro servidor: %q", *seen)
	}
	if got, err := caller().Tail(ctx, api+"/aqui", header, 100); err != nil || string(got) != "curto" {
		t.Fatalf("o mesmo servidor: %q %v", got, err)
	}
	for _, auth := range *own {
		if auth != "Bearer segredo" {
			t.Errorf("o próprio servidor recebe a credencial: %q", *own)
		}
	}
}

func TestTailNaoDevolveACredencialNaVolta(t *testing.T) {
	var api string
	back, _ := jumpServer(t, func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, api+"/volta", http.StatusFound) })
	api, seen := jumpServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/volta" {
			_, _ = w.Write([]byte("ok"))
			return
		}
		http.Redirect(w, r, back, http.StatusFound)
	})
	if _, err := caller().Tail(context.Background(), api+"/ida", http.Header{"Authorization": {"x"}}, 5); err != nil {
		t.Fatal(err)
	}
	if len(*seen) != 2 || (*seen)[1] != "" {
		t.Errorf("credenciais: %q", *seen)
	}
}

func TestTailRecusa(t *testing.T) {
	ctx := context.Background()
	for name, to := range map[string]string{
		"metadados da nuvem": "http://169.254.169.254/latest?sig=chave", "outro esquema": "https://files.example.com/x?sig=chave",
		"arquivo": "file:///etc/passwd", "usuário no link": "http://a:chave@files.example.com/", "rede interna": "http://10.0.0.1/x?sig=chave",
	} {
		api, _ := jumpServer(t, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Location", to)
			w.WriteHeader(http.StatusFound)
		})
		if _, err := caller().Tail(ctx, api, nil, 5); !errors.Is(err, errJump) || strings.Contains(err.Error(), "chave") {
			t.Errorf("%s: %v", name, err)
		}
	}
	loop, seen := jumpServer(t, func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/de-novo", http.StatusFound) })
	if _, err := caller().Tail(ctx, loop, nil, 5); StatusOf(err) != http.StatusFound || len(*seen) != maxTailJumps+1 {
		t.Errorf("redirecionamento sem fim: %v, %d pedidos", err, len(*seen))
	}
	gone, _ := jumpServer(t, func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "apagado", http.StatusGone) })
	if _, err := caller().Tail(ctx, gone, nil, 5); StatusOf(err) != http.StatusGone || !strings.Contains(err.Error(), "apagado") {
		t.Errorf("log apagado: %v", err)
	}
	if _, err := caller().Tail(ctx, "http://127.0.0.1:1/x?sig=chave", nil, 5); err == nil || strings.Contains(err.Error(), "chave") {
		t.Errorf("fora do ar: %v", err)
	}
	if _, err := caller().Tail(ctx, "::", nil, 5); err == nil {
		t.Error("endereço inválido")
	}
	stopped, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := caller().Tail(stopped, gone, nil, 5); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelado: %v", err)
	}
	cut, _ := jumpServer(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", "100")
		_, _ = w.Write([]byte("só o começo"))
	})
	if _, err := caller().Tail(ctx, cut, nil, 5); err == nil {
		t.Error("resposta interrompida")
	}
}

func TestTailDesisteDoLogEnorme(t *testing.T) {
	api, _ := jumpServer(t, func(w http.ResponseWriter, _ *http.Request) {
		block := make([]byte, 1<<20)
		for range maxTail>>20 + 1 {
			if _, err := w.Write(block); err != nil {
				return
			}
		}
	})
	if _, err := caller().Tail(context.Background(), api, nil, 5); !errors.Is(err, ErrLogTooLarge) {
		t.Errorf("log enorme: %v", err)
	}
}

// O servidor na internet não leva a plataforma à rede interna, nem o da rede interna à
// própria máquina.
func TestAteOndeOTailVai(t *testing.T) {
	for _, c := range []struct {
		server, to string
		want       bool
	}{
		{"140.82.112.3", "20.60.1.1", true}, {"140.82.112.3", "10.0.0.5", false}, {"140.82.112.3", "127.0.0.1", false},
		{"10.0.0.4", "10.0.0.5", true}, {"10.0.0.4", "127.0.0.1", false}, {"10.0.0.4", "169.254.169.254", false},
		{"127.0.0.1", "127.0.0.1", true}, {"140.82.112.3", "::ffff:10.0.0.5", false},
	} {
		var r reach
		r.from(netip.MustParseAddr(c.server))
		if got := r.allows(netip.MustParseAddr(c.to)); got != c.want {
			t.Errorf("de %s para %s: %v", c.server, c.to, got)
		}
	}
}

// O download conecta por onde o transporte de base conecta, já com o IP conferido: é nele
// que fica a guarda da vez de quem tem reserva.
func TestTailConectaPelaBase(t *testing.T) {
	refused := errors.New("fora da vez")
	var asked []string
	base := &http.Transport{DialContext: func(_ context.Context, _, addr string) (net.Conn, error) {
		asked = append(asked, addr)
		return nil, refused
	}}
	next, err := http.NewRequest(http.MethodGet, "http://localhost:1/log", nil)
	if err != nil {
		t.Fatal(err)
	}
	where := reach{loopback: true}
	transport, err := where.transport(base, next)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := transport.RoundTrip(next); !errors.Is(err, refused) || len(asked) == 0 {
		t.Errorf("conectou por fora: %v %v", err, asked)
	}
	for _, addr := range asked {
		if to, err := netip.ParseAddrPort(addr); err != nil || !to.Addr().IsLoopback() || to.Port() != 1 {
			t.Errorf("pediu %q, e não um IP conferido", addr)
		}
	}
	asked = nil
	where.loopback = false
	if _, err := transport.RoundTrip(next); !errors.Is(err, errJump) || len(asked) != 0 {
		t.Errorf("um nome levou à própria máquina: %v %v", err, asked)
	}
	// Uma base sem conexão própria usa a comum.
	ts := httptest.NewServer(http.NotFoundHandler())
	defer ts.Close()
	where.loopback = true
	plain, err := where.transport(&http.Transport{}, next)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := plain.DialContext(t.Context(), "tcp", ts.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	conn.Close()
	for _, bad := range []string{"sem-porta", "nada.invalid:80"} {
		if _, err := plain.DialContext(t.Context(), "tcp", bad); err == nil {
			t.Errorf("%q", bad)
		}
	}
}

func TestTailComProxy(t *testing.T) {
	proxy, seen := jumpServer(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.String(), "http://git.example.com") {
			w.Header().Set("Location", r.URL.Query().Get("to"))
			w.WriteHeader(http.StatusFound)
			return
		}
		_, _ = w.Write([]byte("pelo proxy"))
	})
	c := caller()
	base := http.DefaultTransport.(*http.Transport).Clone()
	base.Proxy = func(r *http.Request) (*url.URL, error) { return r.URL.Parse(proxy) }
	c.http = &http.Client{Transport: base}
	if got, err := c.Tail(context.Background(), "http://git.example.com/log?to=http://files.example.com/x", nil, 100); err != nil || string(got) != "pelo proxy" {
		t.Errorf("%q %v", got, err)
	}
	if _, err := c.Tail(context.Background(), "http://git.example.com/log?to=http://169.254.169.254/", nil, 100); !errors.Is(err, errJump) || len(*seen) != 3 {
		t.Errorf("endereço interno pelo proxy: %v %d", err, len(*seen))
	}
}

// O transporte que troca o token recusado não esconde do download o de baixo, com a CA
// e o proxy da instalação, e a conta que para fala por si.
func TestTailComATrocaDeToken(t *testing.T) {
	files := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("log")) }))
	defer files.Close()
	api := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer novo" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		http.Redirect(w, r, files.URL, http.StatusFound)
	}))
	defer api.Close()
	stopped := errors.New("a conta parou")
	rotations := NewRotations()
	rotations.Use(func(_ context.Context, token string) (string, error) {
		if token == "parada" {
			return "", stopped
		}
		return "novo", nil
	})
	// Os dois servidores de teste usam o mesmo certificado, que só este cliente conhece.
	c := NewCaller("Teste", &http.Client{Transport: rotations.Transport(api.Client().Transport)}, func(b []byte) string { return string(b) })
	if got, err := c.Tail(context.Background(), api.URL, http.Header{"Authorization": {"Bearer velho"}}, 9); err != nil || string(got) != "log" {
		t.Errorf("%q %v", got, err)
	}
	if _, err := c.Tail(context.Background(), api.URL, http.Header{"Authorization": {"Bearer parada"}}, 9); !errors.Is(err, stopped) {
		t.Errorf("conta parada: %v", err)
	}
}
