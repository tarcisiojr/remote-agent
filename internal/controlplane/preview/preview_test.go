package preview

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"remote-agents/internal/agenttoken"
	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/webcookie"
)

// fakeRelay liga toda porta a um servidor local e anota o que foi pedido.
type fakeRelay struct {
	addr string
	mu   sync.Mutex
	got  []string
	err  error
}

func (f *fakeRelay) DialPort(ctx context.Context, sandboxID string, port int) (net.Conn, error) {
	f.mu.Lock()
	f.got = append(f.got, sandboxID+":"+strconv.Itoa(port))
	f.mu.Unlock()
	if f.err != nil {
		return nil, f.err
	}
	var d net.Dialer
	return d.DialContext(ctx, "tcp", f.addr)
}

type harness struct {
	p      *Proxy
	relay  *fakeRelay
	checks int
	deny   error
	now    time.Time
}

func newHarness(t *testing.T, app http.Handler) *harness {
	t.Helper()
	backend := httptest.NewServer(app)
	t.Cleanup(backend.Close)
	h := &harness{relay: &fakeRelay{addr: strings.TrimPrefix(backend.URL, "http://")}, now: time.Unix(1_800_000_000, 0)}
	h.p = New(Config{Domain: ".Preview.localhost:8090", Keys: agenttoken.Keys{Current: []byte("chave")}}, h.relay, func(_ context.Context, v Visitor, sandbox string) error {
		h.checks++
		if v != (Visitor{"u-ana", "lgn-1"}) || sandbox != "sbx-a" {
			return errors.New("não é dela")
		}
		return h.deny
	})
	h.p.now = func() time.Time { return h.now }
	return h
}

// do faz o pedido ao proxy, como o navegador faria no endereço de preview.
func (h *harness) do(t *testing.T, target string, cookies ...*http.Cookie) *http.Response {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, target, nil)
	for _, c := range cookies {
		r.AddCookie(c)
	}
	w := httptest.NewRecorder()
	h.p.ServeHTTP(w, r)
	return w.Result()
}

// enter segue o link e devolve o cookie do preview.
func (h *harness) enter(t *testing.T, user, sandbox string, port int) *http.Cookie {
	t.Helper()
	link, err := h.p.Link(Visitor{user, "lgn-1"}, sandbox, port)
	if err != nil {
		t.Fatal(err)
	}
	resp := h.do(t, link)
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/" {
		t.Fatalf("login: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
	cookies := resp.Cookies()
	if len(cookies) != 1 || !cookies[0].HttpOnly || cookies[0].SameSite != http.SameSiteLaxMode || cookies[0].Domain != "" {
		t.Fatalf("cookie: %+v", cookies)
	}
	return cookies[0]
}

func TestLinkEEndereco(t *testing.T) {
	h := newHarness(t, http.NotFoundHandler())
	link, err := h.p.Link(Visitor{"u-ana", "lgn-1"}, "sbx-a", 8090)
	if err != nil || !strings.HasPrefix(link, "http://sbx-a-8090.preview.localhost:8090"+LoginPath+"?t=") {
		t.Fatalf("link: %s %v", link, err)
	}
	if !h.p.Matches("SBX-A-8090.preview.localhost:8090") || h.p.Matches("localhost:8090") || h.p.Matches("preview.localhost:8090") {
		t.Fatal("Matches")
	}
	if _, err := h.p.Link(Visitor{"u-ana", "lgn-1"}, "../x", 80); err == nil {
		t.Fatal("sandbox inválida")
	}
	if _, err := h.p.Link(Visitor{"u-ana", "lgn-1"}, "sbx-a", 0); err == nil {
		t.Fatal("porta inválida")
	}
	off := New(Config{}, nil, nil)
	if _, err := off.Link(Visitor{"u", "lgn-1"}, "sbx-a", 80); !errors.Is(err, ErrDisabled) || off.Matches("sbx-a-80.") {
		t.Fatal("sem domínio, o preview fica desligado")
	}
	secure := New(Config{Domain: "preview.empresa.dev", Keys: agenttoken.Keys{Current: []byte("k")}, Secure: true}, nil, nil)
	if link, _ := secure.Link(Visitor{"u", "lgn-1"}, "sbx-a", 80); !strings.HasPrefix(link, "https://sbx-a-80.preview.empresa.dev/") {
		t.Fatalf("https: %s", link)
	}
}

func TestEnderecosInvalidos(t *testing.T) {
	h := newHarness(t, http.NotFoundHandler())
	for _, host := range []string{
		"preview.localhost:8090", "a.b-80.preview.localhost:8090", "sbx-a-0.preview.localhost:8090",
		"sbx-a-080.preview.localhost:8090", "sbx-a-x.preview.localhost:8090", "-80.preview.localhost:8090",
		"sbx-a-80.outro.dev",
	} {
		if resp := h.do(t, "http://"+host+"/"); resp.StatusCode != http.StatusNotFound {
			t.Errorf("%s: %d", host, resp.StatusCode)
		}
	}
}

func TestSoODonoAbreAPorta(t *testing.T) {
	var seen *http.Request
	h := newHarness(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = r
		_, _ = io.WriteString(w, "app "+r.URL.Path)
	}))
	base := "http://sbx-a-8090.preview.localhost:8090"

	if resp := h.do(t, base+"/"); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("sem cookie: %d", resp.StatusCode)
	}
	if resp := h.do(t, base+LoginPath+"?t=lixo"); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("token inválido: %d", resp.StatusCode)
	}
	cookie := h.enter(t, "u-ana", "sbx-a", 8090)

	resp := h.do(t, base+"/pagina?x=1", cookie, &http.Cookie{Name: "sessao_da_app", Value: "1"})
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK || string(body) != "app /pagina" {
		t.Fatalf("repasse: %d %s", resp.StatusCode, body)
	}
	if seen.Host != "localhost:8090" || seen.Header.Get("X-Forwarded-Host") != "sbx-a-8090.preview.localhost:8090" {
		t.Fatalf("host: %s %v", seen.Host, seen.Header)
	}
	if c := seen.Header.Get("Cookie"); c != "sessao_da_app=1" {
		t.Fatalf("o cookie do preview não pode chegar à aplicação: %q", c)
	}
	if got := h.relay.got[len(h.relay.got)-1]; got != "sbx-a:8090" {
		t.Fatalf("destino: %s", got)
	}

	// O token de API agiria como a pessoa: não chega à aplicação. O dela, sim.
	r := httptest.NewRequest(http.MethodGet, base+"/", nil)
	r.AddCookie(cookie)
	r.Header["Authorization"] = []string{"Bearer rat_segredo", "Bearer da-aplicacao", "Bearer\trat_segredo", "Token rat_segredo"}
	h.p.ServeHTTP(httptest.NewRecorder(), r)
	if got := seen.Header.Values("Authorization"); len(got) != 1 || got[0] != "Bearer da-aplicacao" {
		t.Fatalf("Authorization na aplicação: %q", got)
	}
	r.Header.Del("Cookie")
	w := httptest.NewRecorder()
	if h.p.ServeHTTP(w, r); w.Code != http.StatusUnauthorized {
		t.Fatalf("o token de API não abre o preview: %d", w.Code)
	}

	// O cookie de uma porta não abre outra, nem outra sandbox.
	if resp := h.do(t, "http://sbx-a-5173.preview.localhost:8090/", cookie); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("outra porta: %d", resp.StatusCode)
	}
	if resp := h.do(t, "http://sbx-b-8090.preview.localhost:8090/", cookie); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("outra sandbox: %d", resp.StatusCode)
	}
}

func TestCookiePlantadoPorOutraSandboxNaoServe(t *testing.T) {
	h := newHarness(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "ok") }))
	planted := h.enter(t, "u-bia", "sbx-b", 8090)
	mine := h.enter(t, "u-ana", "sbx-a", 8090)
	base := "http://sbx-a-8090.preview.localhost:8090/"
	if resp := h.do(t, base, planted); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("plantado: %d", resp.StatusCode)
	}
	if resp := h.do(t, base, planted, mine); resp.StatusCode != http.StatusOK {
		t.Fatalf("com os dois, vale o certo: %d", resp.StatusCode)
	}
}

func TestValidadeDoLinkEDoCookie(t *testing.T) {
	h := newHarness(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	link, _ := h.p.Link(Visitor{"u-ana", "lgn-1"}, "sbx-a", 8090)
	h.now = h.now.Add(linkTTL)
	if resp := h.do(t, link); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("link vencido: %d", resp.StatusCode)
	}
	cookie := h.enter(t, "u-ana", "sbx-a", 8090)
	h.now = h.now.Add(cookieTTL)
	if resp := h.do(t, "http://sbx-a-8090.preview.localhost:8090/", cookie); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("cookie vencido: %d", resp.StatusCode)
	}
	// Um link não serve de cookie, nem o contrário.
	token := strings.TrimPrefix(link[strings.Index(link, "?t="):], "?t=")
	h.now = h.now.Add(-cookieTTL)
	if resp := h.do(t, "http://sbx-a-8090.preview.localhost:8090/", &http.Cookie{Name: webcookie.Preview, Value: token}); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("link como cookie: %d", resp.StatusCode)
	}
	if resp := h.do(t, "http://sbx-a-8090.preview.localhost:8090"+LoginPath+"?t="+cookie.Value); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("cookie como link: %d", resp.StatusCode)
	}
	forged := strings.Replace(cookie.Value, ".", "x.", 1)
	if resp := h.do(t, "http://sbx-a-8090.preview.localhost:8090/", &http.Cookie{Name: webcookie.Preview, Value: forged}); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("assinatura errada: %d", resp.StatusCode)
	}
}

func TestDonoConferidoComCacheCurto(t *testing.T) {
	h := newHarness(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	cookie := h.enter(t, "u-ana", "sbx-a", 8090)
	base := "http://sbx-a-8090.preview.localhost:8090/"
	h.do(t, base, cookie)
	h.do(t, base, cookie)
	if h.checks != 1 {
		t.Fatalf("consultas: %d", h.checks)
	}
	h.now = h.now.Add(checkTTL)
	h.deny = errors.New("desligada")
	if resp := h.do(t, base, cookie); resp.StatusCode != http.StatusForbidden || h.checks != 2 {
		t.Fatalf("sandbox desligada: %d, consultas %d", resp.StatusCode, h.checks)
	}
}

func TestRedirecionamentoParaLocalhostVoltaAoPreview(t *testing.T) {
	h := newHarness(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/a":
			http.Redirect(w, r, "http://localhost:8090/login?x=1", http.StatusFound)
		case "/b":
			http.Redirect(w, r, "http://127.0.0.1:8090/", http.StatusFound)
		case "/c":
			http.Redirect(w, r, "http://localhost:3000/", http.StatusFound)
		default:
			http.Redirect(w, r, "/relativo", http.StatusFound)
		}
	}))
	cookie := h.enter(t, "u-ana", "sbx-a", 8090)
	for path, want := range map[string]string{
		"/a": "http://sbx-a-8090.preview.localhost:8090/login?x=1",
		"/b": "http://sbx-a-8090.preview.localhost:8090/",
		"/c": "http://localhost:3000/",
		"/d": "/relativo",
	} {
		resp := h.do(t, "http://sbx-a-8090.preview.localhost:8090"+path, cookie)
		if got := resp.Header.Get("Location"); got != want {
			t.Errorf("%s: %s", path, got)
		}
	}
}

func TestPortaFechada(t *testing.T) {
	h := newHarness(t, http.NotFoundHandler())
	cookie := h.enter(t, "u-ana", "sbx-a", 8090)
	h.relay.err = errors.New("porta fechada")
	resp := h.do(t, "http://sbx-a-8090.preview.localhost:8090/", cookie)
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusBadGateway || !strings.Contains(string(body), "Nada respondeu") {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
	if _, err := h.p.dialTarget(context.Background(), "tcp", "outro:80"); err == nil {
		t.Fatal("destino interno inválido")
	}
	if _, err := h.p.dialTarget(context.Background(), "tcp", "sbx-a-x"+internalSuffix+":80"); err == nil {
		t.Fatal("porta interna inválida")
	}
}

func TestWebSocketPassaPeloPreview(t *testing.T) {
	h := newHarness(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		defer c.CloseNow()
		typ, data, err := c.Read(r.Context())
		if err == nil {
			_ = c.Write(r.Context(), typ, append([]byte("eco "), data...))
		}
		c.Close(websocket.StatusNormalClosure, "")
	}))
	cookie := h.enter(t, "u-ana", "sbx-a", 5173)
	front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Host = "sbx-a-5173.preview.localhost:8090"
		h.p.ServeHTTP(w, r)
	}))
	defer front.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(front.URL, "http")+"/hmr", &websocket.DialOptions{
		HTTPHeader: http.Header{"Cookie": {cookie.String()}},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseNow()
	if err := c.Write(ctx, websocket.MessageText, []byte("oi")); err != nil {
		t.Fatal(err)
	}
	_, data, err := c.Read(ctx)
	if err != nil || string(data) != "eco oi" {
		t.Fatalf("%s %v", data, err)
	}
}

func TestSemCookieAPaginaVaiAPlataforma(t *testing.T) {
	h := newHarness(t, http.NotFoundHandler())
	if url, err := h.p.URL("sbx-a", 5173); err != nil || url != "http://sbx-a-5173.preview.localhost:8090/" {
		t.Fatalf("endereço fixo: %s %v", url, err)
	}
	if _, err := h.p.URL("sbx-a", 0); err == nil {
		t.Fatal("porta inválida")
	}
	if _, err := New(Config{}, nil, nil).URL("sbx-a", 80); !errors.Is(err, ErrDisabled) {
		t.Fatal("desligado")
	}

	send := func(p *Proxy, method string, header map[string]string) *http.Response {
		r := httptest.NewRequest(method, "http://sbx-a-5173.preview.localhost:8090/app", nil)
		for k, v := range header {
			r.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		p.ServeHTTP(w, r)
		return w.Result()
	}
	withPlatform := New(Config{Domain: "preview.localhost:8090", Keys: agenttoken.Keys{Current: []byte("k")}, Platform: "https://agents.empresa/"}, nil, nil)
	for name, c := range map[string]struct {
		p      *Proxy
		method string
		header map[string]string
		status int
	}{
		"página":           {withPlatform, http.MethodGet, map[string]string{"Sec-Fetch-Mode": "navigate"}, http.StatusSeeOther},
		"navegador antigo": {withPlatform, http.MethodGet, map[string]string{"Accept": "text/html,*/*"}, http.StatusSeeOther},
		"fetch da página":  {withPlatform, http.MethodGet, map[string]string{"Sec-Fetch-Mode": "cors", "Accept": "text/html"}, http.StatusUnauthorized},
		"formulário":       {withPlatform, http.MethodPost, map[string]string{"Sec-Fetch-Mode": "navigate"}, http.StatusUnauthorized},
		"imagem":           {withPlatform, http.MethodGet, map[string]string{"Accept": "image/png"}, http.StatusUnauthorized},
		"sem plataforma":   {h.p, http.MethodGet, map[string]string{"Sec-Fetch-Mode": "navigate"}, http.StatusUnauthorized},
	} {
		if resp := send(c.p, c.method, c.header); resp.StatusCode != c.status {
			t.Errorf("%s: %d", name, resp.StatusCode)
		}
	}
	resp := send(withPlatform, http.MethodGet, map[string]string{"Sec-Fetch-Mode": "navigate"})
	if got := resp.Header.Get("Location"); got != "https://agents.empresa/api/v1/sandboxes/sbx-a/previews/5173" {
		t.Fatalf("destino: %s", got)
	}
}

func TestTrocaDaChaveNaoFechaOPreviewAberto(t *testing.T) {
	h := newHarness(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) }))
	cookie := h.enter(t, "u-ana", "sbx-a", 8090)
	open := func() int { return h.do(t, "http://sbx-a-8090.preview.localhost:8090/", cookie).StatusCode }
	h.p.cfg.Keys = agenttoken.Keys{Current: []byte("nova"), Previous: []byte("chave")}
	if got := open(); got != http.StatusTeapot {
		t.Errorf("durante a troca: %d", got)
	}
	h.p.cfg.Keys = agenttoken.Keys{Current: []byte("nova")}
	if got := open(); got == http.StatusTeapot {
		t.Error("sem a chave anterior, o cookie não vale mais")
	}
}

// A página de erro diz de quem é a regra que fechou o preview.
func TestPreviewProibidoDizDeQuemEhARegra(t *testing.T) {
	h := newHarness(t, http.NotFoundHandler())
	cookie := h.enter(t, "u-ana", "sbx-a", 8090)
	h.deny = &cp.PreviewOffError{Origin: cp.FromOrganization}
	resp := h.do(t, "http://sbx-a-8090.preview.localhost:8090/", cookie)
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusForbidden || !strings.Contains(string(body), h.deny.Error()) || strings.Contains(string(body), "não está ligada") {
		t.Errorf("%d %s", resp.StatusCode, body)
	}
}

var errDown = errors.New("banco fora")

// Um WebSocket aberto é conferido de novo a cada checkTTL, e cai quando a
// permissão acaba. Sem resposta da conferência, só a segunda falha o derruba. O
// pedido só termina depois de a conferência parar.
func TestWebSocketAbertoCaiQuandoAPermissaoAcaba(t *testing.T) {
	for name, deny := range map[string]error{
		"regra":           &cp.PreviewOffError{Origin: cp.FromOrganization},
		"não é mais dela": cp.ErrNotFound,
		"sem permissão":   cp.ErrForbidden,
		"o login acabou":  cp.ErrLoginEnded,
		"desligada":       fmt.Errorf("%w: a sandbox está suspensa", cp.ErrConflict),
		"banco fora":      errDown,
		"a pessoa fechou": nil,
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				c, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
				if err != nil {
					return
				}
				defer c.CloseNow()
				for {
					typ, data, err := c.Read(context.Background())
					if err != nil || c.Write(context.Background(), typ, data) != nil {
						return
					}
				}
			}))
			waits, tick := make(chan time.Duration), make(chan time.Time)
			h.p.after = func(d time.Duration) <-chan time.Time { waits <- d; return tick }
			next := func(want time.Duration) {
				t.Helper()
				select {
				case d := <-waits:
					if d != want {
						t.Errorf("espera de %s", d)
					}
				case <-time.After(5 * time.Second):
					t.Fatal("ninguém conferiu de novo")
				}
			}
			cookie := h.enter(t, "u-ana", "sbx-a", 5173)
			ended := make(chan struct{})
			front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				defer close(ended)
				r.Host = "sbx-a-5173.preview.localhost:8090"
				h.p.ServeHTTP(w, r)
			}))
			defer front.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			type dialed struct {
				c   *websocket.Conn
				err error
			}
			conn := make(chan dialed, 1)
			go func() {
				c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(front.URL, "http")+"/hmr", &websocket.DialOptions{
					HTTPHeader: http.Header{"Cookie": {cookie.String()}},
				})
				conn <- dialed{c, err}
			}()
			next(checkTTL)
			d := <-conn
			if d.err != nil {
				t.Fatal(d.err)
			}
			defer d.c.CloseNow()
			echo := func() error {
				if err := d.c.Write(ctx, websocket.MessageText, []byte("oi")); err != nil {
					return err
				}
				_, _, err := d.c.Read(ctx)
				return err
			}

			h.now = h.now.Add(checkTTL)
			tick <- h.now
			next(checkTTL) // ainda pode: segue aberto, e a próxima conferência está marcada
			if err := echo(); err != nil {
				t.Fatalf("caiu com permissão: %v", err)
			}
			if deny == nil {
				d.c.CloseNow()
			} else {
				if deny == errDown {
					// Falha uma vez, e a segunda conferência responde: segue aberto.
					h.deny = errDown
					h.now = h.now.Add(checkTTL)
					tick <- h.now
					next(retryWait)
					h.deny = nil
					tick <- h.now
					next(checkTTL)
					if err := echo(); err != nil {
						t.Fatalf("caiu na primeira falha: %v", err)
					}
				}
				h.deny = deny
				h.now = h.now.Add(checkTTL)
				tick <- h.now
				if deny == errDown {
					next(retryWait)
					tick <- h.now
				}
			}
			select {
			case <-ended:
			case <-ctx.Done():
				t.Fatal("o pedido não terminou")
			}
			if err := echo(); err == nil || ctx.Err() != nil {
				t.Errorf("continuou aberto: %v", err)
			}
		})
	}
}

// O preview não vale mais que o login: quem saiu volta à plataforma para entrar de novo,
// e a conferência guardada não segura ninguém.
func TestPreviewAcabaComOLogin(t *testing.T) {
	h := newHarness(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) }))
	h.p.cfg.Platform = "http://plataforma"
	cookie := h.enter(t, "u-ana", "sbx-a", 8090)
	open := func(accept string) *http.Response {
		r := httptest.NewRequest(http.MethodGet, "http://sbx-a-8090.preview.localhost:8090/", nil)
		r.Header.Set("Accept", accept)
		r.AddCookie(cookie)
		w := httptest.NewRecorder()
		h.p.ServeHTTP(w, r)
		return w.Result()
	}
	if got := open("text/html").StatusCode; got != http.StatusTeapot {
		t.Fatalf("com o login: %d", got)
	}
	h.deny = cp.ErrLoginEnded
	if got := open("text/html").StatusCode; got != http.StatusTeapot {
		t.Fatalf("a conferência é guardada: %d", got)
	}
	h.p.Recheck()
	if resp := open("text/html"); resp.StatusCode != http.StatusSeeOther || !strings.HasPrefix(resp.Header.Get("Location"), "http://plataforma/") {
		t.Errorf("a página volta à plataforma: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
	if got := open("*/*").StatusCode; got != http.StatusUnauthorized {
		t.Errorf("os outros pedidos são recusados: %d", got)
	}
}

// Um cookie de antes de o preview saber do login não abre nada.
func TestCookieSemLoginNaoVale(t *testing.T) {
	h := newHarness(t, http.NotFoundHandler())
	old := h.p.sign(ticket{Kind: kindCookie, User: "u-ana", Sandbox: "sbx-a", Port: 8090, Expires: h.now.Add(time.Hour).Unix()})
	resp := h.do(t, "http://sbx-a-8090.preview.localhost:8090/", &http.Cookie{Name: webcookie.Preview, Value: old})
	if resp.StatusCode != http.StatusUnauthorized || h.checks != 0 {
		t.Errorf("%d, %d conferências", resp.StatusCode, h.checks)
	}
}

// Uma resposta dada antes de Recheck, e que chega depois dele, não fica guardada.
func TestRespostaAtrasadaNaoFicaGuardada(t *testing.T) {
	h := newHarness(t, http.NotFoundHandler())
	first := true
	h.p.check = func(context.Context, Visitor, string) error {
		if first {
			first = false
			h.p.Recheck()
			return nil
		}
		return cp.ErrLoginEnded
	}
	key := visit{Visitor{"u-ana", "lgn-1"}, "sbx-a"}
	if _, err := h.p.allowed(context.Background(), key); err != nil {
		t.Fatal(err)
	}
	if _, err := h.p.allowed(context.Background(), key); !errors.Is(err, cp.ErrLoginEnded) {
		t.Errorf("a resposta velha ficou: %v", err)
	}
}

// Quem tem um WebSocket aberto cai na hora em que o login é encerrado.
func TestRecheckAcordaAConexaoAberta(t *testing.T) {
	h := newHarness(t, http.NotFoundHandler())
	h.deny = cp.ErrLoginEnded
	h.p.after = func(time.Duration) <-chan time.Time { return nil }
	ctx, end := context.WithTimeout(context.Background(), 5*time.Second)
	defer end()
	cut := false
	wake := h.p.woken()
	h.p.Recheck()
	h.p.watch(ctx, func() { cut = true }, h.now.Add(checkTTL), wake, visit{Visitor{"u-ana", "lgn-1"}, "sbx-a"})
	if !cut {
		t.Error("continuou aberto")
	}
}
