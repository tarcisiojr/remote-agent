package preview

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strconv"
	"strings"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/ids"
)

// Este arquivo atende o preview de um convite (ADR 0050): o endereço é de uma pessoa e de uma
// porta, outra origem que não a do dono. Ninguém guarda a conferência aqui: cada pedido
// vive no contexto de Guest, que quem cuida dos convites encerra na hora.

// Guest é o acesso de um pedido ao preview de um convite. O contexto acaba com ele, e Leave
// diz que o pedido terminou.
type Guest struct {
	context.Context
	SandboxID string
	Leave     func()
}

// Guests confere quem chegou ao endereço de um convite. cp.ErrLoginEnded é o login que
// acabou, e cp.ErrNotFound, o acesso que não há; outro erro, não deu para saber.
type Guests func(ctx context.Context, v Visitor, shareID string, port int) (Guest, error)

// GuestOpenPath é a rota da plataforma que confere quem abre o preview de um convite, com %s
// o convite.
const GuestOpenPath = "/api/v1/shared-sessions/%s/preview"

// UseGuests liga os previews dos convites. Chame antes de atender.
func (p *Proxy) UseGuests(guests Guests) { p.guests = guests }

// GuestLink devolve o endereço que abre o preview do convite. Ele serve uma vez, em até um
// minuto, a quem o usar primeiro: o navegador da pessoa o gasta assim que o recebe.
func (p *Proxy) GuestLink(v Visitor, shareID string, port int) (string, error) {
	return p.link(ticket{User: v.User, Login: v.Login, Sandbox: shareID, Port: port, Once: ids.Hex(16)})
}

// unused diz se o link ainda pode ser usado.
func (p *Proxy) unused(t ticket) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	_, used := p.spent[t.Once]
	return !used
}

// spend usa o link. Falso é o que já tinha sido usado.
func (p *Proxy) spend(t ticket) bool {
	if t.Once == "" {
		return true
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	now := p.now()
	for id, until := range p.spent {
		if now.After(until) {
			delete(p.spent, id)
		}
	}
	if _, used := p.spent[t.Once]; used {
		return false
	}
	p.spent[t.Once] = time.Unix(t.Expires, 0)
	return true
}

func (p *Proxy) serveGuest(w http.ResponseWriter, r *http.Request, shareID string, port int) {
	if p.guests == nil {
		Page(w, http.StatusNotFound, "Endereço de preview inválido.")
		return
	}
	if foreign(r) {
		Page(w, http.StatusForbidden, "Outra página não pode usar esta aplicação. Abra o endereço numa aba.")
		return
	}
	visitor, ok := p.cookieVisitor(r, shareID, port)
	var visit Guest
	err := cp.ErrLoginEnded
	if ok {
		visit, err = p.guests(r.Context(), visitor, shareID, port)
	}
	switch {
	case errors.Is(err, cp.ErrLoginEnded):
		p.unknown(w, r, fmt.Sprintf(GuestOpenPath, shareID), "Abra a aplicação pela plataforma, na sessão compartilhada com você.")
		return
	case errors.Is(err, cp.ErrNotFound):
		Page(w, http.StatusForbidden, "Você não pode mais abrir esta aplicação. O prazo acabou, ou quem compartilhou a sessão encerrou o acesso.")
		return
	case err != nil:
		Page(w, http.StatusServiceUnavailable, "Não foi possível confirmar o seu acesso. Tente de novo em instantes.")
		return
	}
	defer visit.Leave()
	ctx, end := context.WithCancel(context.WithValue(r.Context(), targetKey{}, dest{sandbox: visit.SandboxID, port: port, share: shareID}))
	defer end()
	stop := context.AfterFunc(visit, func() {
		end()
		// Interrompe também a escrita que espera por um navegador que não lê.
		_ = http.NewResponseController(w).SetWriteDeadline(time.Now())
	})
	defer func() {
		if !stop() { // o navegador não toma um pedaço pela resposta inteira
			panic(http.ErrAbortHandler)
		}
	}()
	p.proxy.ServeHTTP(finalOnly{w}, r.WithContext(ctx))
}

// foreign diz se o pedido partiu de uma página de outro endereço. Os previews são vizinhos,
// e o cookie iria junto: sem isto, a página de um usaria a aplicação de outro. Abrir numa aba
// pode, de qualquer lugar.
func foreign(r *http.Request) bool {
	switch origin := r.Header.Get("Origin"); origin {
	case "":
	case "null":
		return hiddenOrigin(r)
	default:
		return !ownURL(origin, r.Host)
	}
	switch r.Header.Get("Sec-Fetch-Site") {
	case "", "same-origin", "none":
		return false
	}
	return r.Header.Get("Sec-Fetch-Mode") != "navigate" || r.Header.Get("Sec-Fetch-Dest") != "document"
}

// neighbor diz se o pedido partiu da página de outro preview: o de outra sandbox ou o de um
// convite, que agiria com o cookie do dono. As portas da mesma sandbox podem se chamar.
func (p *Proxy) neighbor(r *http.Request, sandboxID string) bool {
	origin := r.Header.Get("Origin")
	if origin == "null" {
		return hiddenOrigin(r)
	}
	u, err := url.Parse(origin)
	if err != nil {
		return true
	}
	from, _, ok := p.target(u.Host)
	return ok && from != sandboxID
}

// hiddenOrigin diz se um pedido com Origin: null pode ter vindo de outra página. O navegador
// manda null até para o próprio endereço, com Referrer-Policy: no-referrer, e aí só
// Sec-Fetch-Site, que uma página não escreve, diz de onde ele partiu.
func hiddenOrigin(r *http.Request) bool { return r.Header.Get("Sec-Fetch-Site") != "same-origin" }

func ownURL(raw, host string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Host != "" && strings.EqualFold(u.Host, host)
}

// addressHeaders são os cabeçalhos em que os proxies e as CDNs põem o endereço de quem
// acessa, ou o que ele pediu.
var addressHeaders = []string{
	"X-Forwarded-For", "X-Original-Forwarded-For", "X-Real-Ip", "X-Client-Ip", "X-Cluster-Client-Ip",
	"X-Envoy-External-Address", "X-Original-Host", "X-Original-Url", "True-Client-Ip", "Cf-Connecting-Ip",
	"Cf-Connecting-Ipv6", "Cf-Pseudo-Ipv4", "Cf-Ipcountry", "Fastly-Client-Ip", "Fly-Client-Ip",
	"X-Azure-Clientip", "X-Azure-Socketip",
}

// hideGuest tira do pedido o que diz de onde a pessoa vem e por qual convite. A aplicação se
// vê em localhost também na origem, para que a comparação dela com o Host dê certo.
func hideGuest(r *httputil.ProxyRequest) {
	h := r.Out.Header
	local := "localhost:" + strconv.Itoa(r.In.Context().Value(targetKey{}).(dest).port)
	h.Set("X-Forwarded-Host", local)
	for _, name := range addressHeaders {
		h.Del(name)
	}
	for _, name := range []string{"Origin", "Referer"} {
		value := h.Get(name)
		if value == "" {
			continue
		}
		if !ownURL(value, r.In.Host) {
			h.Del(name)
			continue
		}
		u, _ := url.Parse(value)
		u.Scheme, u.Host = h.Get("X-Forwarded-Proto"), local
		h.Set(name, u.String())
	}
}
