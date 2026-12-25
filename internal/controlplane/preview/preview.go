// Package preview abre no navegador as portas das sandboxes (ADR 0010).
//
// Cada sandbox e porta tem um endereço próprio, <sandbox>-<porta>.<domínio>. A
// interface pede um link com um token de um minuto; no endereço de preview, o
// token vira um cookie só daquele endereço. O tráfego vai pelo Relay até a porta,
// dentro da sandbox: nada é publicado no nó. Quem recebeu um convite com o preview tem outro
// endereço, <convite>-<porta>.<domínio>: ver guest.go.
//
// Exemplo:
//
//	p := preview.New(preview.Config{Domain: "preview.localhost:8090", Keys: keys}, relay, check)
//	link, _ := p.Link(preview.Visitor{User: "u-ana", Login: "lgn-1"}, "sbx-a5vl", 8090) // http://sbx-a5vl-8090.preview.localhost:8090/__remote-agents/login?...
package preview

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"remote-agents/internal/agenttoken"
	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/webcookie"
	"remote-agents/internal/protocol"
)

const (
	// LoginPath troca o token do link pelo cookie do preview.
	LoginPath = "/__remote-agents/login"
	linkTTL   = time.Minute
	cookieTTL = 8 * time.Hour
	// checkTTL é por quanto tempo a conferência do dono vale sem consultar o banco:
	// uma página carrega centenas de arquivos.
	checkTTL = 30 * time.Second
	// retryWait é a espera, e o prazo, da segunda conferência de uma conexão aberta
	// quando a primeira não teve resposta.
	retryWait = 5 * time.Second
)

// ErrDisabled indica que a instalação não configurou o domínio de preview.
var ErrDisabled = errors.New("preview não configurado nesta instalação")

// Dialer abre uma conexão com a porta da sandbox (o Relay).
type Dialer interface {
	DialPort(ctx context.Context, sandboxID string, port int) (net.Conn, error)
}

// Visitor é quem abre um preview, e o login com que o abriu.
type Visitor struct{ User, Login string }

// Check confere que o login ainda vale (cp.ErrLoginEnded), que a sandbox é da pessoa e
// que está ligada.
type Check func(ctx context.Context, v Visitor, sandboxID string) error

// Config define o domínio dos endereços e a chave dos tokens.
type Config struct {
	// Domain é o sufixo dos endereços, com a porta quando não é a padrão
	// (ex.: "preview.empresa-dev.com" ou "preview.localhost:8090"). Vazio desliga.
	Domain string
	// Secure usa https nos links e marca o cookie como Secure.
	Secure bool
	// Keys assinam os tokens e os cookies.
	Keys agenttoken.Keys
	// Platform é o endereço público da plataforma. Com ele, quem abre o
	// endereço fixo de uma porta sem o cookie passa pela plataforma, que confere
	// quem é e devolve o link. Vazio, só o link da interface abre.
	Platform string
}

// OpenPath é a rota da plataforma que confere quem abre uma porta e redireciona
// ao link, com %s a sandbox e %d a porta.
const OpenPath = "/api/v1/sandboxes/%s/previews/%d"

// Proxy atende os endereços de preview.
type Proxy struct {
	cfg   Config
	dial  Dialer
	check Check
	now   func() time.Time
	after func(time.Duration) <-chan time.Time
	proxy http.Handler
	// guests confere quem usa o preview de um convite; nil não atende nenhum.
	guests Guests
	// editors confere quem usa um editor no navegador, pelo id dele.
	editors Check
	cookie  string

	mu      sync.Mutex
	checked map[visit]time.Time
	// spent são os links de uma vez só já usados, até vencerem.
	spent map[string]time.Time
	// wake se fecha quando tudo precisa ser conferido de novo, e outro toma o lugar dele.
	wake chan struct{}
}

// visit é o que uma conferência respondeu.
type visit struct {
	Visitor
	sandbox string
}

// New cria o proxy. Sem domínio, Enabled é falso e os links são recusados.
func New(cfg Config, dial Dialer, check Check) *Proxy {
	cfg.Domain = strings.ToLower(strings.TrimPrefix(cfg.Domain, "."))
	p := &Proxy{cfg: cfg, dial: dial, check: check, now: time.Now, after: time.After, cookie: webcookie.Name(webcookie.Preview, cfg.Secure), checked: map[visit]time.Time{}, spent: map[string]time.Time{}, wake: make(chan struct{})}
	p.proxy = p.reverseProxy()
	return p
}

// Enabled informa se o preview está configurado.
func (p *Proxy) Enabled() bool { return p != nil && p.cfg.Domain != "" && len(p.cfg.Keys.Current) > 0 }

// Matches informa se o pedido é para um endereço de preview.
func (p *Proxy) Matches(host string) bool {
	return p.Enabled() && strings.HasSuffix(strings.ToLower(host), "."+p.cfg.Domain)
}

// Link devolve o endereço que abre a porta no navegador, já com o token de um minuto.
func (p *Proxy) Link(v Visitor, sandboxID string, port int) (string, error) {
	return p.link(ticket{User: v.User, Login: v.Login, Sandbox: sandboxID, Port: port})
}

func (p *Proxy) link(t ticket) (string, error) {
	if !p.Enabled() {
		return "", ErrDisabled
	}
	if !protocol.ValidID(t.Sandbox) || !protocol.ValidPort(t.Port) {
		return "", fmt.Errorf("sandbox ou porta inválida")
	}
	t.Kind, t.Expires = kindLink, p.now().Add(linkTTL).Unix()
	return p.origin(t.Sandbox, t.Port) + LoginPath + "?t=" + p.sign(t), nil
}

// URL devolve o endereço fixo da porta, para mostrar ou guardar. Sem o cookie,
// ele passa pela plataforma, que só deixa entrar o dono.
func (p *Proxy) URL(sandboxID string, port int) (string, error) {
	if !p.Enabled() {
		return "", ErrDisabled
	}
	if !protocol.ValidID(sandboxID) || !protocol.ValidPort(port) {
		return "", fmt.Errorf("sandbox ou porta inválida")
	}
	return p.origin(sandboxID, port) + "/", nil
}

func (p *Proxy) origin(sandboxID string, port int) string {
	scheme := "http"
	if p.cfg.Secure {
		scheme = "https"
	}
	return scheme + "://" + hostFor(sandboxID, port) + "." + p.cfg.Domain
}

func hostFor(sandboxID string, port int) string { return sandboxID + "-" + strconv.Itoa(port) }

// target lê a sandbox e a porta do endereço (sbx-a5vl-8090.<domínio>).
func (p *Proxy) target(host string) (string, int, bool) {
	label, ok := strings.CutSuffix(strings.ToLower(host), "."+p.cfg.Domain)
	if !ok || strings.Contains(label, ".") {
		return "", 0, false
	}
	i := strings.LastIndexByte(label, '-')
	if i <= 0 {
		return "", 0, false
	}
	port, err := strconv.Atoi(label[i+1:])
	if err != nil || !protocol.ValidPort(port) || !protocol.ValidID(label[:i]) || strconv.Itoa(port) != label[i+1:] {
		return "", 0, false
	}
	return label[:i], port, true
}

// Recheck faz os previews abertos conferirem agora se podem continuar.
func (p *Proxy) Recheck() {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	clear(p.checked)
	close(p.wake)
	p.wake = make(chan struct{})
}

func (p *Proxy) woken() <-chan struct{} {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.wake
}

// allowed confere o login e o dono, com um cache curto só das respostas positivas, e diz até
// quando a resposta vale.
func (p *Proxy) allowed(ctx context.Context, key visit) (time.Time, error) {
	p.mu.Lock()
	until, ok := p.checked[key]
	wake := p.wake
	p.mu.Unlock()
	now := p.now()
	if ok && now.Before(until) {
		return until, nil
	}
	check := p.check
	if strings.HasPrefix(key.sandbox, cp.WebEditorPrefix) {
		check = p.editors
	}
	if err := check(ctx, key.Visitor, key.sandbox); err != nil {
		return time.Time{}, err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	for k, t := range p.checked {
		if p.now().After(t) {
			delete(p.checked, k)
		}
	}
	// Conta de antes da conferência: ela pode demorar.
	until = now.Add(checkTTL)
	if p.wake == wake { // senão, a resposta pode ser de antes de o login acabar
		p.checked[key] = until
	}
	return until, nil
}

// watch confere de novo, a cada vez que a resposta vence, se o pedido pode
// continuar, e o encerra com end se não puder. Um WebSocket fica aberto por horas, e
// só o começo dele passa por ServeHTTP. A recusa corta na hora; sem resposta, como
// no banco fora por instantes, confere mais uma vez antes de cortar. Volta quando ctx
// acaba.
func (p *Proxy) watch(ctx context.Context, end context.CancelFunc, until time.Time, wake <-chan struct{}, key visit) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-p.after(until.Sub(p.now())):
		case <-wake:
			wake = p.woken()
		}
		var err error
		if until, err = p.recheck(ctx, key); err != nil && !refused(err) {
			select {
			case <-ctx.Done():
				return
			case <-p.after(retryWait):
			}
			until, err = p.recheck(ctx, key)
		}
		if err != nil {
			end()
			return
		}
	}
}

// recheck é allowed com prazo: um banco que não responde não mantém a conexão aberta.
func (p *Proxy) recheck(ctx context.Context, key visit) (time.Time, error) {
	ctx, cancel := context.WithTimeout(ctx, retryWait)
	defer cancel()
	return p.allowed(ctx, key)
}

// refused diz se err é um não da conferência, e não a falta de resposta dela.
func refused(err error) bool {
	_, off := errors.AsType[*cp.PreviewOffError](err)
	return off || errors.Is(err, cp.ErrNotFound) || errors.Is(err, cp.ErrForbidden) || errors.Is(err, cp.ErrConflict) || errors.Is(err, cp.ErrLoginEnded)
}
