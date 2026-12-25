package preview

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"html"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/webcookie"
)

// internalSuffix nomeia o destino de cada conexão no proxy: a sandbox e a porta
// vão no nome, para que conexões de sandboxes diferentes nunca se misturem no
// reaproveitamento do http.Transport.
const internalSuffix = ".preview.internal"

type targetKey struct{}

// dest é a porta da sandbox de um pedido. share é o convite por onde ele veio; vazio, é o
// dono.
type dest struct {
	sandbox string
	port    int
	share   string
}

// address é o começo do endereço por onde o pedido veio.
func (d dest) address() string { return cmp.Or(d.share, d.sandbox) }

// host nomeia o destino no transporte. As conexões de um convite não se misturam com as do
// dono.
func (d dest) host() string {
	name := hostFor(d.sandbox, d.port)
	if d.share != "" {
		name = d.share + "." + name
	}
	return name + internalSuffix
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
	if strings.HasPrefix(sandboxID, cp.ShareIDPrefix) {
		p.serveGuest(w, r, sandboxID, port)
		return
	}
	editor := strings.HasPrefix(sandboxID, cp.WebEditorPrefix)
	if editor && p.refuseEditor(w, r, port) {
		return
	}
	if p.neighbor(r, sandboxID) {
		Page(w, http.StatusForbidden, "A página de outro preview não pode usar esta aplicação.")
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
	if editor && (!ok || err != nil) {
		p.editorRefusal(w, r, sandboxID, err)
		return
	}
	if !ok {
		p.unknown(w, r, fmt.Sprintf(OpenPath, sandboxID, port), "Abra este endereço pela plataforma, no botão da porta na sandbox.")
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
	ctx, end := context.WithCancel(context.WithValue(r.Context(), targetKey{}, dest{sandbox: sandboxID, port: port}))
	var watching sync.WaitGroup
	watching.Go(func() { p.watch(ctx, end, until, wake, key) })
	defer watching.Wait()
	defer end()
	p.proxy.ServeHTTP(finalOnly{w}, r.WithContext(ctx))
}

// unknown trata quem chega sem um acesso que valha: a página vai a path, na plataforma, que
// confere a pessoa e devolve o link; o resto recebe a recusa.
func (p *Proxy) unknown(w http.ResponseWriter, r *http.Request, path, refusal string) {
	if p.navigation(r) {
		http.Redirect(w, r, strings.TrimRight(p.cfg.Platform, "/")+path, http.StatusSeeOther)
		return
	}
	Page(w, http.StatusUnauthorized, refusal)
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
	if _, inside := p.cookieVisitor(r, sandboxID, port); inside && ok && !p.unused(t) {
		http.Redirect(w, r, "/", http.StatusSeeOther) // voltou no histórico: já entrou
		return
	}
	if !ok || !p.spend(t) {
		Page(w, http.StatusUnauthorized, "O link do preview expirou ou já foi usado. Abra de novo pela plataforma.")
		return
	}
	t.Kind, t.Expires = kindCookie, p.now().Add(cookieTTL).Unix()
	http.SetCookie(w, &http.Cookie{
		Name: p.cookie, Value: p.sign(t), Path: "/", HttpOnly: true, Secure: p.cfg.Secure,
		SameSite: http.SameSiteLaxMode, MaxAge: int(cookieTTL.Seconds()),
	})
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer") // o token não vaza para a aplicação
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// cookieVisitor procura, entre os cookies do preview, um válido para este endereço.
// Sem HTTPS pode haver vários: outro endereço de preview pode plantar um no domínio pai,
// mas ele diz outra sandbox ou porta e não passa.
func (p *Proxy) cookieVisitor(r *http.Request, sandboxID string, port int) (Visitor, bool) {
	for _, c := range r.CookiesNamed(p.cookie) {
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
			r.SetURL(&url.URL{Scheme: "http", Host: d.host()})
			r.Out.Host = "localhost:" + strconv.Itoa(d.port)
			r.SetXForwarded()
			r.Out.Header.Set("X-Forwarded-Host", r.In.Host)
			stripCookies(r.Out)
			stripToken(r.Out)
			if d.share != "" {
				hideGuest(r)
			}
		},
		ModifyResponse: func(resp *http.Response) error {
			p.rewriteLocation(resp)
			cleanResponse(resp)
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			message := "Nada respondeu nesta porta da sandbox. Confira se a aplicação está rodando."
			switch d, _ := r.Context().Value(targetKey{}).(dest); {
			case d.share != "":
				message = "A aplicação não está no ar. Quando ela voltar, recarregue esta página."
			case d.editor():
				message = "O editor não respondeu. Recarregue esta página em instantes."
			}
			Page(w, http.StatusBadGateway, message)
		},
	}
}

// dialTarget abre a conexão pelo Relay, com a sandbox e a porta do nome interno.
func (p *Proxy) dialTarget(ctx context.Context, _, addr string) (net.Conn, error) {
	host, _, _ := net.SplitHostPort(addr)
	label, ok := strings.CutSuffix(host, internalSuffix)
	label = label[strings.LastIndexByte(label, '.')+1:] // sem o convite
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

// stripCookies tira os cookies da plataforma: a aplicação não precisa deles, e o do preview
// abriria a porta para quem o lesse.
func stripCookies(r *http.Request) {
	kept := []string{}
	for _, c := range r.Cookies() {
		if !webcookie.Platform(c.Name) {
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
		origin, _ := url.Parse(p.origin(d.address(), d.port))
		loc.Scheme, loc.Host = origin.Scheme, origin.Host
		resp.Header.Set("Location", loc.String())
	}
}

// cleanResponse tira da resposta o que alcançaria outros endereços: o cookie que valeria no
// domínio pai, o que se passa por um da plataforma, a ordem de apagar os dados do site, que
// tiraria a pessoa da plataforma, e o endereço do preview no Referer.
func cleanResponse(resp *http.Response) {
	h := resp.Header
	cookies := h.Values("Set-Cookie")
	h.Del("Set-Cookie")
	for _, c := range cookies {
		if c, ok := ownCookie(c); ok {
			h.Add("Set-Cookie", c)
		}
	}
	h.Del("Clear-Site-Data")
	if h.Get("Referrer-Policy") != "no-referrer" {
		h.Set("Referrer-Policy", "same-origin")
	}
	if d, _ := resp.Request.Context().Value(targetKey{}).(dest); d.share != "" || d.editor() && !editorAsset(resp) {
		h.Set("Cache-Control", "no-store") // não fica no navegador depois que o acesso acaba
	}
}

// ownCookie prende o cookie da aplicação ao endereço dela.
func ownCookie(raw string) (string, bool) {
	parts := strings.Split(raw, ";")
	name, _, _ := strings.Cut(parts[0], "=")
	if webcookie.Platform(strings.TrimSpace(name)) {
		return "", false
	}
	parts = slices.DeleteFunc(parts, func(part string) bool {
		attribute, _, _ := strings.Cut(part, "=")
		return strings.EqualFold(strings.TrimSpace(attribute), "Domain")
	})
	return strings.Join(parts, ";"), len(parts) > 0
}

// finalOnly não repassa as respostas intermediárias da aplicação (1xx), que passam por fora
// de cleanResponse.
type finalOnly struct{ http.ResponseWriter }

func (w finalOnly) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w finalOnly) WriteHeader(status int) {
	if status >= 200 || status == http.StatusSwitchingProtocols {
		w.ResponseWriter.WriteHeader(status)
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
