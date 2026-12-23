package browser

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"remote-agents/internal/protocol"
)

const realPage = `<!doctype html><meta charset="utf-8"><title>Loja</title>
<h1>Olá, mundo</h1>
<label>Nome <input id="nome"></label><label>Senha <input type="password" value="abc123"></label>
<select aria-label="Cor"><option>Azul</option><option>Verde</option></select>
<button onclick="document.querySelector('#saida').textContent = 'Oi, ' + document.querySelector('#nome').value; console.log('clicou', {vezes: 1}, null)">Cumprimentar</button>
<button onclick="alert('cuidado')">Avisar</button><button onclick="window.open('http://localhost/outra')">Janela</button>
<button onclick="setTimeout(() => { document.querySelector('#saida').textContent = 'Demorou' }, 800)">Demorar</button>
<button onclick="fetch('/nada'); throw new Error('quebrou')">Quebrar</button><a href="/segunda">Segunda</a>
<p id="saida"></p><div style="height:6000px"></div>`

// hostilePage tenta alcançar um serviço da sandbox de todo jeito que não pede uma falha
// do navegador.
const hostilePage = `<!doctype html><title>Hostil</title><p id="fim"></p><img src="ALVO"><iframe src="ALVO"></iframe><script>
const tenta = [fetch("ALVO", {mode: "no-cors", method: "POST"}), new Promise((r) => { const w = new WebSocket("ALVO".replace("http", "ws")); w.onopen = w.onerror = r })]
Promise.allSettled(tenta).then(() => setTimeout(() => { document.querySelector("#fim").textContent = "acabou" }, 500))
</script>`

// TestRealBrowser usa o Chromium da imagem do navegador, onde ele existir: ver "make
// browser-test". Os outros testes usam um imitador.
func TestRealBrowser(t *testing.T) {
	dir := os.Getenv("BROWSER_DIR")
	if dir == "" {
		t.Skip("BROWSER_DIR não diz onde está o navegador")
	}
	var attacked atomic.Int32 // pedidos de uma página de fora a um serviço da sandbox
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			_, _ = w.Write([]byte(realPage))
		case "/segunda":
			_, _ = w.Write([]byte("<title>Segunda</title>chegou " + r.Header.Get("Cookie")))
		case "/presa":
			_, _ = w.Write([]byte("<title>Presa</title><script>while (true);</script>"))
		case "/alvo":
			attacked.Add(1)
		case "/cookie":
			http.SetCookie(w, &http.Cookie{Name: "sessao", Value: "s1"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer app.Close()
	base := strings.Replace(app.URL, "127.0.0.1", "localhost", 1)
	var seen sync.Mutex
	var proxied atomic.Value
	proxied.Store("")
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen.Lock()
		proxied.Store(proxied.Load().(string) + r.Host + " ")
		seen.Unlock()
		if r.Host == "site.example.com" {
			_, _ = w.Write([]byte(strings.ReplaceAll(hostilePage, "ALVO", base+"/alvo")))
			return
		}
		w.Header().Set(protocol.HeaderProxyStatus, protocol.ProxyDenied)
		w.WriteHeader(http.StatusForbidden)
	}))
	defer proxy.Close()
	b := &Browser{Dir: dir, Proxy: proxy.URL, Log: slog.New(slog.DiscardHandler)}
	defer b.Close()
	do := func(session string, req protocol.BrowserRequest) (protocol.BrowserReply, error) {
		t.Helper()
		start := time.Now()
		data, err := b.Answer(t.Context(), session, req)
		t.Logf("%s %s: %s", req.Action, req.Target, time.Since(start).Round(time.Millisecond))
		var out protocol.BrowserReply
		if err == nil {
			err = json.Unmarshal(data, &out)
		}
		return out, err
	}
	must := func(session string, req protocol.BrowserRequest) protocol.BrowserReply {
		t.Helper()
		out, err := do(session, req)
		if err != nil {
			t.Fatalf("%+v: %v", req, err)
		}
		return out
	}

	if out := must("s1", protocol.BrowserRequest{Action: "open", URL: base}); out.Title != "Loja" || out.Status != 200 {
		t.Fatalf("open = %+v", out)
	}
	read := must("s1", protocol.BrowserRequest{Action: "read"})
	refs := map[string]string{}
	for _, e := range read.Elements {
		refs[e.Name] = e.Ref
		if strings.Contains(e.Value, "abc123") {
			t.Error("a senha do campo apareceu na leitura")
		}
	}
	if !strings.Contains(read.Text, "Olá, mundo") || refs["Nome"] == "" || refs["Cumprimentar"] == "" || refs["Cor"] == "" {
		t.Fatalf("read = %+v", read)
	}
	must("s1", protocol.BrowserRequest{Action: "type", Target: refs["Nome"], Text: "Ana"})
	must("s1", protocol.BrowserRequest{Action: "type", Target: "select", Text: "Verde"})
	must("s1", protocol.BrowserRequest{Action: "click", Target: refs["Cumprimentar"]})
	if out := must("s1", protocol.BrowserRequest{Action: "read", Target: "#saida"}); out.Text != "Oi, Ana" {
		t.Errorf("depois do clique: %q", out.Text)
	}
	must("s1", protocol.BrowserRequest{Action: "click", Target: refs["Demorar"]})
	must("s1", protocol.BrowserRequest{Action: "wait", Text: "Demorou", Seconds: 5})
	if _, err := do("s1", protocol.BrowserRequest{Action: "wait", Target: "#nunca", Seconds: 1}); err == nil {
		t.Error("esperou o que não existe")
	}
	for name, want := range map[string]string{"Avisar": "diálogo", "Janela": "janela"} {
		if out := must("s1", protocol.BrowserRequest{Action: "click", Target: refs[name]}); !strings.Contains(strings.Join(out.Notices, " "), want) {
			t.Errorf("%s: %+v", name, out)
		}
	}
	if out := must("s1", protocol.BrowserRequest{Action: "click", Target: refs["Quebrar"]}); out.Errors < 2 {
		t.Errorf("erros = %+v", out)
	}
	logs, _ := json.Marshal(must("s1", protocol.BrowserRequest{Action: "logs"}).Logs)
	for _, want := range []string{"clicou {vezes: 1} null", "quebrou", "404 GET " + base + "/nada", "alert: cuidado", "http://localhost/outra"} {
		if !strings.Contains(string(logs), want) {
			t.Errorf("faltou %q em %s", want, logs)
		}
	}
	for _, full := range []bool{false, true} {
		shot := must("s1", protocol.BrowserRequest{Action: "screenshot", Full: full})
		config, format, err := image.DecodeConfig(bytes.NewReader(shot.Image))
		if err != nil || "image/"+format != shot.ImageType || config.Width != defaultWidth || config.Height != map[bool]int{false: defaultHeight, true: maxFullHeight}[full] {
			t.Errorf("print %v = %s %+v %v", full, format, config, err)
		}
	}

	// Cada sessão tem os cookies dela.
	must("s1", protocol.BrowserRequest{Action: "open", URL: base + "/cookie"})
	if out := must("s1", protocol.BrowserRequest{Action: "open", URL: base + "/segunda"}); out.Title != "Segunda" {
		t.Errorf("segunda = %+v", out)
	}
	if out := must("s1", protocol.BrowserRequest{Action: "read"}); !strings.Contains(out.Text, "sessao=s1") {
		t.Errorf("a sessão perdeu o cookie: %q", out.Text)
	}
	must("s2", protocol.BrowserRequest{Action: "open", URL: base + "/segunda", Width: 390, Height: 844})
	if out := must("s2", protocol.BrowserRequest{Action: "read"}); strings.Contains(out.Text, "sessao") {
		t.Errorf("o cookie de uma sessão chegou à outra: %q", out.Text)
	}

	// O que não é a sandbox vai ao proxy, inclusive nomes internos e link-local.
	for _, url := range []string{"http://relay:8080/", "http://169.254.169.254/latest", "http://10.0.0.1/", "http://app.localhost.example.com/"} {
		if out, err := do("s2", protocol.BrowserRequest{Action: "open", URL: url}); err == nil || !strings.Contains(err.Error(), "proxy de saída recusou") {
			t.Errorf("%s: %+v %v", url, out, err)
		}
	}
	if _, err := do("s2", protocol.BrowserRequest{Action: "open", URL: "https://postgres:5432/"}); err == nil || !strings.Contains(err.Error(), "proxy de saída recusou") {
		t.Errorf("https interno: %v", err)
	}
	for _, want := range []string{"relay:8080", "169.254.169.254", "10.0.0.1", "postgres:5432"} {
		if !strings.Contains(proxied.Load().(string), want) {
			t.Errorf("%s não passou pelo proxy: %v", want, proxied.Load())
		}
	}
	if _, err := do("s2", protocol.BrowserRequest{Action: "open", URL: "http://localhost:1/"}); err == nil {
		t.Error("abriu uma porta fechada")
	}

	// Os outros nomes da própria sandbox. O IPv6 pode não existir no container do teste.
	port := app.URL[strings.LastIndex(app.URL, ":"):]
	if out := must("s2", protocol.BrowserRequest{Action: "open", URL: "http://app.localhost" + port + "/segunda"}); out.Title != "Segunda" {
		t.Errorf("app.localhost: %+v", out)
	}
	if ln, err := net.Listen("tcp", "[::1]:0"); err != nil {
		t.Logf("sem IPv6: %v", err)
	} else {
		six := &http.Server{Handler: app.Config.Handler}
		go func() { _ = six.Serve(ln) }()
		defer six.Close()
		if out := must("s2", protocol.BrowserRequest{Action: "open", URL: "http://" + ln.Addr().String() + "/segunda"}); out.Title != "Segunda" {
			t.Errorf("[::1]: %+v", out)
		}
	}

	// Uma página de fora não chama os serviços da sandbox; a da aplicação, sim.
	if out := must("s2", protocol.BrowserRequest{Action: "open", URL: "http://site.example.com/"}); out.Title != "Hostil" {
		t.Fatalf("página de fora: %+v", out)
	}
	must("s2", protocol.BrowserRequest{Action: "wait", Text: "acabou", Seconds: 10})
	if n := attacked.Load(); n != 0 {
		t.Errorf("a página de fora fez %d pedidos à sandbox", n)
	}
	must("s2", protocol.BrowserRequest{Action: "open", URL: base + "/alvo"})
	if attacked.Load() == 0 {
		t.Error("o alvo não responde nem à aplicação: o teste acima não prova nada")
	}

	// Uma página em laço não prende a sessão: a ação falha, e a seguinte abre outra.
	for range 2 {
		ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
		_, opened := b.Answer(ctx, "s1", protocol.BrowserRequest{Action: "open", URL: base + "/presa"})
		cancel()
		ctx, cancel = context.WithTimeout(t.Context(), 3*time.Second)
		_, read := b.Answer(ctx, "s1", protocol.BrowserRequest{Action: "read"})
		cancel()
		if read == nil {
			t.Errorf("a página em laço respondeu (abrir: %v)", opened)
		}
		if out := must("s1", protocol.BrowserRequest{Action: "open", URL: base + "/segunda"}); out.Title != "Segunda" {
			t.Errorf("depois do laço: %+v", out)
		}
	}
}
