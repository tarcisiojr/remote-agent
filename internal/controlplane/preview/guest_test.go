package preview

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	"remote-agents/internal/agenttoken"
	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/webcookie"
)

const (
	share     = "shrabc"
	guestHost = "shrabc-3000.preview.localhost:8090"
)

// guestHarness é a sbx-a com a porta 3000 aberta à Bia pelo convite shrabc.
type guestHarness struct {
	*harness
	err   error
	inUse atomic.Int32
	cut   context.CancelFunc
}

func newGuestHarness(t *testing.T, app http.Handler) *guestHarness {
	t.Helper()
	h := &guestHarness{harness: newHarness(t, app)}
	access, cut := context.WithCancel(context.Background())
	t.Cleanup(cut)
	h.cut = cut
	h.p.cfg.Platform = "http://plataforma"
	h.p.UseGuests(func(_ context.Context, v Visitor, shareID string, port int) (Guest, error) {
		if h.err != nil {
			return Guest{}, h.err
		}
		if v != (Visitor{"u-bia", "lgn-2"}) || shareID != share || port != 3000 {
			return Guest{}, cp.ErrNotFound
		}
		h.inUse.Add(1)
		return Guest{Context: access, SandboxID: "sbx-a", Leave: func() { h.inUse.Add(-1) }}, nil
	})
	return h
}

func (h *guestHarness) enterGuest(t *testing.T) *http.Cookie {
	t.Helper()
	link, err := h.p.GuestLink(Visitor{"u-bia", "lgn-2"}, share, 3000)
	if err != nil || !strings.HasPrefix(link, "http://"+guestHost+LoginPath) {
		t.Fatalf("link: %s %v", link, err)
	}
	resp := h.do(t, link)
	if cookies := resp.Cookies(); resp.StatusCode == http.StatusSeeOther && len(cookies) == 1 {
		return cookies[0]
	}
	t.Fatalf("entrada: %d %v", resp.StatusCode, resp.Header)
	return nil
}

// ask é um pedido com estes cabeçalhos.
func (h *guestHarness) ask(cookie *http.Cookie, method string, header map[string]string) *http.Response {
	r := httptest.NewRequest(method, "http://"+guestHost+"/app", nil)
	if cookie != nil {
		r.AddCookie(cookie)
	}
	for k, v := range header {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	h.p.ServeHTTP(w, r)
	return w.Result()
}

func TestConvidadoAbreSoOEnderecoDele(t *testing.T) {
	h := newGuestHarness(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) }))
	cookie := h.enterGuest(t)
	if got := h.ask(cookie, http.MethodGet, nil); got.StatusCode != http.StatusTeapot || got.Header.Get("Cache-Control") != "no-store" {
		t.Errorf("com o acesso: %d %v", got.StatusCode, got.Header)
	}
	if got := h.relay.got; len(got) != 1 || got[0] != "sbx-a:3000" || h.inUse.Load() != 0 {
		t.Errorf("destino %v, em uso %d", got, h.inUse.Load())
	}
	// O cookie não abre a outra porta, o preview da dona nem outro convite, e o da dona não
	// abre este.
	for _, host := range []string{"shrabc-5173", "sbx-a-3000", "shrxyz-3000"} {
		if resp := h.do(t, "http://"+host+".preview.localhost:8090/", cookie); resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("%s: %d", host, resp.StatusCode)
		}
	}
	if resp := h.ask(h.enter(t, "u-ana", "sbx-a", 3000), http.MethodGet, nil); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("com o cookie da dona: %d", resp.StatusCode)
	}
	page := map[string]string{"Accept": "text/html"}
	for name, c := range map[string]struct {
		err    error
		header map[string]string
		status int
		text   string
	}{
		"o login acabou":              {cp.ErrLoginEnded, page, http.StatusSeeOther, ""},
		"o login acabou, numa imagem": {cp.ErrLoginEnded, nil, http.StatusUnauthorized, "pela plataforma"},
		"o acesso acabou":             {cp.ErrNotFound, page, http.StatusForbidden, "não pode mais abrir"},
		"sem resposta":                {errDown, page, http.StatusServiceUnavailable, "Tente de novo"},
	} {
		h.err = c.err
		resp := h.ask(cookie, http.MethodGet, c.header)
		body, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != c.status || !strings.Contains(string(body), c.text) || strings.Contains(string(body), errDown.Error()) {
			t.Errorf("%s: %d %s", name, resp.StatusCode, body)
		}
		if c.status == http.StatusSeeOther && resp.Header.Get("Location") != "http://plataforma/api/v1/shared-sessions/shrabc/preview" {
			t.Errorf("destino: %s", resp.Header.Get("Location"))
		}
	}
	h.err = nil
	h.relay.err = errors.New("porta fechada")
	h.p.proxy = h.p.reverseProxy() // sem a conexão que já estava aberta
	resp := h.ask(cookie, http.MethodGet, nil)
	if body, _ := io.ReadAll(resp.Body); resp.StatusCode != http.StatusBadGateway || !strings.Contains(string(body), "não está no ar") {
		t.Errorf("sem a aplicação: %d %s", resp.StatusCode, body)
	}
	h.p.guests = nil
	if got := h.ask(cookie, http.MethodGet, nil).StatusCode; got != http.StatusNotFound {
		t.Errorf("sem quem confira: %d", got)
	}
}

// O link repassado depois de usado não abre, e quem já entrou pode voltar a ele no histórico.
func TestLinkDoConviteServeUmaVez(t *testing.T) {
	h := newGuestHarness(t, http.NotFoundHandler())
	link, _ := h.p.GuestLink(Visitor{"u-bia", "lgn-2"}, share, 3000)
	first := h.do(t, link)
	if first.StatusCode != http.StatusSeeOther {
		t.Fatalf("primeira vez: %d", first.StatusCode)
	}
	if resp := h.do(t, link); resp.StatusCode != http.StatusUnauthorized || len(resp.Cookies()) != 0 {
		t.Errorf("repassado: %d", resp.StatusCode)
	}
	if resp := h.do(t, link, first.Cookies()...); resp.StatusCode != http.StatusSeeOther || len(resp.Cookies()) != 0 {
		t.Errorf("de volta: %d", resp.StatusCode)
	}
	h.now = h.now.Add(2 * linkTTL)
	h.enterGuest(t)
	if len(h.p.spent) != 1 {
		t.Errorf("os links vencidos ficaram: %v", h.p.spent)
	}
	if _, err := h.p.GuestLink(Visitor{}, share, 0); err == nil {
		t.Error("porta inválida")
	}
}

func TestOutraPaginaNaoUsaOPreviewDoConvite(t *testing.T) {
	h := newGuestHarness(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) }))
	cookie := h.enterGuest(t)
	const neighbor = "http://sbx-x-3000.preview.localhost:8090"
	for name, c := range map[string]struct {
		header map[string]string
		ok     bool
	}{
		"a própria página":              {map[string]string{"Origin": "http://" + guestHost, "Sec-Fetch-Site": "cross-site"}, true},
		"um arquivo dela":               {map[string]string{"Sec-Fetch-Site": "same-origin", "Sec-Fetch-Mode": "no-cors"}, true},
		"endereço digitado":             {map[string]string{"Sec-Fetch-Site": "none", "Sec-Fetch-Mode": "navigate", "Sec-Fetch-Dest": "document"}, true},
		"link de outra página":          {map[string]string{"Sec-Fetch-Site": "same-site", "Sec-Fetch-Mode": "navigate", "Sec-Fetch-Dest": "document"}, true},
		"navegador que não diz":         {nil, true},
		"fetch de outro preview":        {map[string]string{"Origin": neighbor}, false},
		"imagem em outro preview":       {map[string]string{"Sec-Fetch-Site": "same-site", "Sec-Fetch-Mode": "no-cors", "Sec-Fetch-Dest": "image"}, false},
		"quadro em outro preview":       {map[string]string{"Sec-Fetch-Site": "same-site", "Sec-Fetch-Mode": "navigate", "Sec-Fetch-Dest": "iframe"}, false},
		"WebSocket de outro preview":    {map[string]string{"Origin": neighbor, "Upgrade": "websocket", "Connection": "Upgrade"}, false},
		"formulário com no-referrer":    {map[string]string{"Origin": "null", "Sec-Fetch-Site": "same-origin", "Sec-Fetch-Mode": "navigate", "Sec-Fetch-Dest": "document"}, true},
		"o mesmo, de outro preview":     {map[string]string{"Origin": "null", "Sec-Fetch-Site": "same-site", "Sec-Fetch-Mode": "navigate", "Sec-Fetch-Dest": "document"}, false},
		"formulário de uma página nula": {map[string]string{"Origin": "null", "Sec-Fetch-Mode": "navigate", "Sec-Fetch-Dest": "document"}, false},
	} {
		want := http.StatusForbidden
		if c.ok {
			want = http.StatusTeapot
		}
		if got := h.ask(cookie, http.MethodPost, c.header).StatusCode; got != want {
			t.Errorf("%s: %d", name, got)
		}
	}
}

// A página de um convite, ou de outra sandbox, não age no preview da própria pessoa. As portas
// da mesma sandbox continuam a se chamar.
func TestOutroPreviewNaoUsaODoDono(t *testing.T) {
	calls := 0
	h := newHarness(t, http.HandlerFunc(func(http.ResponseWriter, *http.Request) { calls++ }))
	cookie := h.enter(t, "u-ana", "sbx-a", 8090)
	const domain = ".preview.localhost:8090"
	for name, c := range map[string]struct {
		header map[string]string
		ok     bool
	}{
		"a própria página":                {map[string]string{"Origin": "http://sbx-a-8090" + domain}, true},
		"outra porta da sandbox":          {map[string]string{"Origin": "http://sbx-a-5173" + domain}, true},
		"quem não manda Origin":           {nil, true},
		"no-referrer na própria página":   {map[string]string{"Origin": "null", "Sec-Fetch-Site": "same-origin"}, true},
		"um convite":                      {map[string]string{"Origin": "http://" + guestHost}, false},
		"um convite, em maiúsculas":       {map[string]string{"Origin": "http://" + strings.ToUpper(guestHost)}, false},
		"WebSocket de um convite":         {map[string]string{"Origin": "http://" + guestHost, "Upgrade": "websocket", "Connection": "Upgrade"}, false},
		"outra sandbox":                   {map[string]string{"Origin": "http://sbx-b-8090" + domain}, false},
		"no-referrer em outro preview":    {map[string]string{"Origin": "null", "Sec-Fetch-Site": "same-site"}, false},
		"página nula, sem Sec-Fetch-Site": {map[string]string{"Origin": "null"}, false},
		"Origin que não é um endereço":    {map[string]string{"Origin": "http://%"}, false},
	} {
		calls = 0
		r := httptest.NewRequest(http.MethodPost, "http://sbx-a-8090"+domain+"/", nil)
		r.AddCookie(cookie)
		for k, v := range c.header {
			r.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		h.p.ServeHTTP(w, r)
		if refused := w.Code == http.StatusForbidden; refused == c.ok || (calls == 1) != c.ok {
			t.Errorf("%s: %d, %d pedidos à aplicação", name, w.Code, calls)
		}
	}
}

// A aplicação não recebe nada da plataforma, nem de onde a pessoa vem.
func TestOQueAAplicacaoRecebeDoConvidado(t *testing.T) {
	var seen http.Header
	h := newGuestHarness(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = r.Header.Clone()
		http.Redirect(w, r, "http://localhost:3000/entrar", http.StatusFound)
	}))
	cookie := h.enterGuest(t)
	header := map[string]string{
		"Origin": "http://" + guestHost, "Referer": "http://" + guestHost + "/lista?p=2", "X-Forwarded-For": "203.0.113.9", "X-Real-Ip": "203.0.113.9",
		"Cookie": "ra_session=a; __Host-ra_session=b; ra_oauth=c; __Host-ra_preview=d; app=1; " + cookie.Name + "=" + cookie.Value,
	}
	for _, name := range addressHeaders {
		header[name] = "203.0.113.9"
	}
	resp := h.ask(nil, http.MethodPost, header)
	for name, values := range seen {
		if strings.Contains(strings.Join(values, " "), "203.0.113.9") {
			t.Errorf("o endereço de rede vazou em %s", name)
		}
	}
	if got := resp.Header.Get("Location"); got != "http://"+guestHost+"/entrar" {
		t.Errorf("redirecionamento: %s", got)
	}
	for name, want := range map[string]string{"Origin": "http://localhost:3000", "Referer": "http://localhost:3000/lista?p=2", "X-Forwarded-Host": "localhost:3000", "X-Forwarded-For": "", "X-Real-Ip": "", "Cookie": "app=1"} {
		if got := seen.Get(name); got != want {
			t.Errorf("%s: %q", name, got)
		}
	}
	for name, values := range seen {
		if all := strings.Join(values, " "); strings.Contains(all, share) || strings.Contains(all, "sbx-a") {
			t.Errorf("o endereço vazou em %s: %s", name, all)
		}
	}
	// Atrás de quem termina o HTTPS, a origem combina com o X-Forwarded-Proto que a aplicação lê.
	h.ask(cookie, http.MethodPost, map[string]string{"Origin": "https://" + guestHost, "X-Forwarded-Proto": "https"})
	if got := seen.Get("Origin"); got != seen.Get("X-Forwarded-Proto")+"://localhost:3000" {
		t.Errorf("Origin %s com X-Forwarded-Proto %s", got, seen.Get("X-Forwarded-Proto"))
	}
	h.ask(cookie, http.MethodGet, map[string]string{"Referer": "https://agents.example.com/s/x"})
	if got := seen.Values("Referer"); len(got) != 0 {
		t.Errorf("a página de onde a pessoa veio: %v", got)
	}
}

// O que a aplicação responde vale só no endereço dela, no preview da dona e no do convidado.
func TestRespostaNaoAlcancaOutrosEnderecos(t *testing.T) {
	h := newGuestHarness(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/dicas" {
			w.Header().Set("Set-Cookie", "ra_session=x; Domain=preview.localhost")
			w.WriteHeader(http.StatusEarlyHints)
			w.Header().Del("Set-Cookie")
		}
		for _, c := range []string{"a=1; Path=/; Domain=preview.localhost; HttpOnly", "b=2;dOmAin = .localhost ;Secure", "c=domain=x", "ra_session=x; Path=/", " __Host-ra_preview =y; Secure"} {
			w.Header().Add("Set-Cookie", c)
		}
		w.Header().Set("Clear-Site-Data", `"cookies"`)
		w.Header().Set("Referrer-Policy", r.URL.Query().Get("politica"))
	}))
	owner, guest := h.enter(t, "u-ana", "sbx-a", 3000), h.enterGuest(t)
	for base, cookie := range map[string]*http.Cookie{"http://sbx-a-3000.preview.localhost:8090": owner, "http://" + guestHost: guest} {
		for path, policy := range map[string]string{"/": "same-origin", "/?politica=unsafe-url": "same-origin", "/?politica=no-referrer": "no-referrer", "/dicas": "same-origin"} {
			resp := h.do(t, base+path, cookie)
			if got := strings.Join(resp.Header.Values("Set-Cookie"), " | "); resp.StatusCode != http.StatusOK || got != "a=1; Path=/; HttpOnly | b=2;Secure | c=domain=x" {
				t.Errorf("%s: %d, cookies %q", base+path, resp.StatusCode, got)
			}
			if resp.Header.Get("Clear-Site-Data") != "" || resp.Header.Get("Referrer-Policy") != policy {
				t.Errorf("%s: %v", base+path, resp.Header)
			}
		}
	}
}

// Com HTTPS, um vizinho não consegue gravar um cookie com o nome que o preview lê.
func TestCookieDoPreviewComHTTPS(t *testing.T) {
	h := newHarness(t, http.NotFoundHandler())
	h.p = New(Config{Domain: "preview.example.com", Keys: agenttoken.Keys{Current: []byte("k")}, Secure: true}, h.relay, func(context.Context, Visitor, string) error { return nil })
	link, _ := h.p.Link(Visitor{"u-ana", "lgn-1"}, "sbx-a", 80)
	c := h.do(t, link).Cookies()[0]
	if c.Name != "__Host-ra_preview" || !c.Secure || c.Path != "/" || c.Domain != "" {
		t.Errorf("cookie: %+v", c)
	}
	planted := &http.Cookie{Name: webcookie.Preview, Value: c.Value}
	for cookie, want := range map[*http.Cookie]int{c: http.StatusNotFound, planted: http.StatusUnauthorized} {
		if got := h.do(t, "https://sbx-a-80.preview.example.com/", cookie).StatusCode; got != want {
			t.Errorf("%s: %d", cookie.Name, got)
		}
	}
}

// O fim do acesso derruba o WebSocket e aborta a resposta, também com o navegador que não lê.
func TestFimDoAcessoDerrubaOQueEstaAberto(t *testing.T) {
	stopped := make(chan struct{}, 1)
	app := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/ws" {
			c, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
			if err != nil {
				return
			}
			defer c.CloseNow()
			for {
				typ, data, err := c.Read(context.Background())
				if err != nil || c.Write(context.Background(), typ, data) != nil {
					stopped <- struct{}{}
					return
				}
			}
		}
		w.WriteHeader(http.StatusOK)
		chunk := make([]byte, 32<<10)
		for {
			if _, err := w.Write(chunk); err != nil {
				stopped <- struct{}{}
				return
			}
			if r.URL.Path == "/parada" {
				_ = http.NewResponseController(w).Flush()
				<-r.Context().Done()
				stopped <- struct{}{}
				return
			}
		}
	})
	for _, path := range []string{"/ws", "/parada", "/sem-ler"} {
		t.Run(path, func(t *testing.T) {
			h := newGuestHarness(t, app)
			cookie := h.enterGuest(t)
			served := make(chan struct{})
			front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				defer close(served)
				r.Host = guestHost
				h.p.ServeHTTP(w, r)
			}))
			defer front.Close()
			ctx, end := context.WithTimeout(context.Background(), 10*time.Second)
			defer end()
			var ended func() bool
			if path == "/ws" {
				c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(front.URL, "http")+path, &websocket.DialOptions{HTTPHeader: http.Header{"Cookie": {cookie.Name + "=" + cookie.Value}}})
				if err != nil {
					t.Fatal(err)
				}
				defer c.CloseNow()
				if err := c.Write(ctx, websocket.MessageText, []byte("oi")); err != nil {
					t.Fatal(err)
				}
				if _, _, err := c.Read(ctx); err != nil {
					t.Fatal(err)
				}
				ended = func() bool { _, _, err := c.Read(ctx); return err != nil && ctx.Err() == nil }
			} else {
				conn, err := net.Dial("tcp", strings.TrimPrefix(front.URL, "http://"))
				if err != nil {
					t.Fatal(err)
				}
				defer conn.Close()
				_, _ = io.WriteString(conn, "GET "+path+" HTTP/1.1\r\nHost: x\r\nCookie: "+cookie.Name+"="+cookie.Value+"\r\n\r\n")
				resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
				if err != nil || resp.StatusCode != http.StatusOK {
					t.Fatal(resp, err)
				}
				ended = func() bool {
					_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
					_, err := io.Copy(io.Discard, resp.Body)
					var late net.Error
					return err != nil && !(errors.As(err, &late) && late.Timeout()) // o fim nunca chega
				}
				if path == "/sem-ler" {
					time.Sleep(100 * time.Millisecond) // enche o que o navegador não lê
				}
			}
			h.cut()
			for what, done := range map[string]<-chan struct{}{"o pedido": served, "a aplicação": stopped} {
				select {
				case <-done:
				case <-ctx.Done():
					t.Fatalf("%s continua", what)
				}
			}
			if !ended() || h.inUse.Load() != 0 {
				t.Errorf("a pessoa não viu o fim, ou o pedido ficou: %d", h.inUse.Load())
			}
		})
	}
}
