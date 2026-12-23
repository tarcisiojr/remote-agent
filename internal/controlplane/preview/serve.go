package preview

import (
	"context"
	"errors"
	"fmt"
	"html"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	cp "remote-agents/internal/controlplane"
)

// internalSuffix nomeia o destino de cada conexão no proxy: a sandbox e a porta
// vão no nome, para que conexões de sandboxes diferentes nunca se misturem no
// reaproveitamento do http.Transport.
const internalSuffix = ".preview.internal"

type targetKey struct{}

// dest é a porta da sandbox de um pedido.
type dest struct {
	sandbox string
	port    int
}

// ServeHTTP atende um endereço de preview: troca o token pelo cookie, confere o
// dono e repassa o pedido à porta da sandbox.
func (p *Proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	sandboxID, port, ok := p.target(r.Host)
	if !ok {
		Page(w, http.StatusNotFound, "Endereço de preview inválido.")
		return
	}
	if r.URL.Path == LoginPath {
		p.login(w, r, sandboxID, port)
		return
	}
	visitor, ok := p.cookieVisitor(r, sandboxID, port)
	wake, key := p.woken(), visit{visitor, sandboxID} // antes de conferir: o que mudar depois acorda watch
	var until time.Time
	var err error
	if ok {
		until, err = p.allowed(r.Context(), key)
		ok = !errors.Is(err, cp.ErrLoginEnded)
	}
	if !ok && p.navigation(r) {
		http.Redirect(w, r, strings.TrimRight(p.cfg.Platform, "/")+fmt.Sprintf(OpenPath, sandboxID, port), http.StatusSeeOther)
		return
	}
	if !ok {
		Page(w, http.StatusUnauthorized, "Abra este endereço pela plataforma, no botão da porta na sandbox.")
		return
	}
	var off *cp.PreviewOffError
	if errors.As(err, &off) {
		Page(w, http.StatusForbidden, "Aqui, "+off.Error()+".")
		return
	}
	if err != nil {
		Page(w, http.StatusForbidden, "A sandbox não está ligada ou não é sua.")
		return
	}
	ctx, end := context.WithCancel(context.WithValue(r.Context(), targetKey{}, dest{sandboxID, port}))
	var watching sync.WaitGroup
	watching.Go(func() { p.watch(ctx, end, until, wake, key) })
	defer watching.Wait()
	defer end()
	p.proxy.ServeHTTP(w, r.WithContext(ctx))
}

// navigation diz se o pedido é a abertura de uma página, que pode ir à
// plataforma buscar o acesso; os demais (fetch, imagens) só recebem a recusa.
func (p *Proxy) navigation(r *http.Request) bool {
	if p.cfg.Platform == "" || r.Method != http.MethodGet {
		return false
	}
	if mode := r.Header.Get("Sec-Fetch-Mode"); mode != "" {
		return mode == "navigate"
	}
	return strings.Contains(r.Header.Get("Accept"), "text/html")
}

// login troca o token do link pelo cookie deste endereço e segue para a página.
func (p *Proxy) login(w http.ResponseWriter, r *http.Request, sandboxID string, port int) {
	t, ok := p.open(r.URL.Query().Get("t"), kindLink, sandboxID, port)
	if !ok {
		Page(w, http.StatusUnauthorized, "O link do preview expirou. Abra de novo pela plataforma.")
		return
	}
	t.Kind, t.Expires = kindCookie, p.now().Add(cookieTTL).Unix()
	http.SetCookie(w, &http.Cookie{
		Name: cookieName, Value: p.sign(t), Path: "/", HttpOnly: true, Secure: p.cfg.Secure,
		SameSite: http.SameSiteLaxMode, MaxAge: int(cookieTTL.Seconds()),
	})
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer") // o token não vaza para a aplicação
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// cookieVisitor procura, entre os cookies do preview, um válido para este endereço.
// Pode haver vários: outro endereço de preview pode plantar um no domínio pai,
// mas ele diz outra sandbox ou porta e não passa.
func (p *Proxy) cookieVisitor(r *http.Request, sandboxID string, port int) (Visitor, bool) {
	for _, c := range r.CookiesNamed(cookieName) {
		if t, ok := p.open(c.Value, kindCookie, sandboxID, port); ok {
			return Visitor{t.User, t.Login}, true
		}
	}
	return Visitor{}, false
}

// reverseProxy repassa à porta como se o pedido viesse do próprio notebook:
// Host localhost:<porta>, sem o cookie do preview.
func (p *Proxy) reverseProxy() http.Handler {
	transport := &http.Transport{
		DialContext:         p.dialTarget,
		MaxIdleConnsPerHost: 8,
		IdleConnTimeout:     time.Minute,
	}
	return &httputil.ReverseProxy{
		Transport:     transport,
		FlushInterval: -1, // eventos do servidor e hot reload chegam na hora
		Rewrite: func(r *httputil.ProxyRequest) {
			d := r.In.Context().Value(targetKey{}).(dest)
			r.SetURL(&url.URL{Scheme: "http", Host: hostFor(d.sandbox, d.port) + internalSuffix})
			r.Out.Host = "localhost:" + strconv.Itoa(d.port)
			r.SetXForwarded()
			r.Out.Header.Set("X-Forwarded-Host", r.In.Host)
			stripCookie(r.Out)
			stripToken(r.Out)
		},
		ModifyResponse: func(resp *http.Response) error {
			p.rewriteLocation(resp)
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			Page(w, http.StatusBadGateway, "Nada respondeu nesta porta da sandbox. Confira se a aplicação está rodando.")
		},
	}
}

// dialTarget abre a conexão pelo Relay, com a sandbox e a porta do nome interno.
func (p *Proxy) dialTarget(ctx context.Context, _, addr string) (net.Conn, error) {
	host, _, _ := net.SplitHostPort(addr)
	label, ok := strings.CutSuffix(host, internalSuffix)
	i := strings.LastIndexByte(label, '-')
	if !ok || i <= 0 {
		return nil, errors.New("destino de preview inválido")
	}
	port, err := strconv.Atoi(label[i+1:])
	if err != nil {
		return nil, err
	}
	return p.dial.DialPort(ctx, label[:i], port)
}

// stripCookie tira o cookie do preview: a aplicação não precisa dele, e ele
// abriria a porta para quem o lesse.
func stripCookie(r *http.Request) {
	kept := []string{}
	for _, c := range r.Cookies() {
		if c.Name != cookieName {
			kept = append(kept, c.String())
		}
	}
	r.Header.Del("Cookie")
	if len(kept) > 0 {
		r.Header.Set("Cookie", strings.Join(kept, "; "))
	}
}

// stripToken tira um token de API da plataforma que veio no pedido: com ele, o
// programa da sandbox agiria como a pessoa. Outro Authorization é da aplicação.
func stripToken(r *http.Request) {
	values := r.Header.Values("Authorization")
	r.Header.Del("Authorization")
	for _, v := range values {
		if _, ok := cp.APITokenFrom(v); !ok {
			r.Header.Add("Authorization", v)
		}
	}
}

// rewriteLocation traduz um redirecionamento para localhost:<porta> no endereço
// de preview, que é o que o navegador alcança.
func (p *Proxy) rewriteLocation(resp *http.Response) {
	loc, err := url.Parse(resp.Header.Get("Location"))
	if err != nil || loc.Host == "" {
		return
	}
	d, ok := resp.Request.Context().Value(targetKey{}).(dest)
	if !ok {
		return
	}
	switch loc.Host {
	case "localhost:" + strconv.Itoa(d.port), "127.0.0.1:" + strconv.Itoa(d.port):
		origin, _ := url.Parse(p.origin(d.sandbox, d.port))
		loc.Scheme, loc.Host = origin.Scheme, origin.Host
		resp.Header.Set("Location", loc.String())
	}
}

// Page responde uma página curta, sem nada da aplicação.
func Page(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy", "default-src 'none'")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(`<!doctype html><html lang="pt-BR"><meta charset="utf-8"><meta name="viewport" content="width=device-width"><title>Preview</title><p style="font:16px system-ui;margin:2rem">` + html.EscapeString(message) + `</p></html>`))
}
