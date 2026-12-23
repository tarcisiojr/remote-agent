package api

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"remote-agents/internal/agenttoken"
	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/preview"
)

type appPort struct{ addr string }

func (a appPort) DialPort(ctx context.Context, _ string, _ int) (net.Conn, error) {
	return new(net.Dialer).DialContext(ctx, "tcp", a.addr)
}

// previewScene é a sessão compartilhada com a Bia, com uma aplicação na porta 3000, que
// responde "olá" e, em /longa, não termina.
func previewScene(t *testing.T) (*sharedScene, string) {
	t.Helper()
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "olá")
		if r.URL.Path == "/longa" {
			_ = http.NewResponseController(w).Flush()
			<-r.Context().Done()
		}
	}))
	t.Cleanup(app.Close)
	proxy := preview.New(preview.Config{Domain: "preview.localhost", Keys: agenttoken.Keys{Current: testKey}, Platform: "http://plataforma"},
		appPort{app.Listener.Addr().String()}, func(context.Context, preview.Visitor, string) error { return nil })
	s := newSharedSceneWith(t, proxy)
	s.sharing.UsePreview()
	s.live.ports.Store(&[]int{3000})
	return s, s.invite()
}

func (s *sharedScene) port(id string, port, want int) string {
	s.t.Helper()
	body, _ := json.Marshal(map[string]any{"shareId": id, "previewPort": port})
	return s.call(s.ana, http.MethodPut, "/sandboxes/sbx-1/sessions/s1/shares/access", string(body), want)
}

// visit pede o endereço de um preview, que no teste é outro nome do mesmo servidor.
func (s *sharedScene) visit(c *http.Client, address string, cookies ...*http.Cookie) *http.Response {
	s.t.Helper()
	u, err := url.Parse(address)
	if err != nil {
		s.t.Fatal(err)
	}
	req, _ := http.NewRequestWithContext(testContext(s.t), http.MethodGet, s.ts.URL+u.RequestURI(), nil)
	req.Host = u.Host
	req.Header.Set("Accept", "text/html")
	for _, cookie := range cookies {
		req.AddCookie(cookie)
	}
	resp, err := noRedirect(c).Do(req)
	if err != nil {
		s.t.Fatal(err)
	}
	s.t.Cleanup(func() { resp.Body.Close() })
	return resp
}

func TestPreviewDoConvitePelaAPI(t *testing.T) {
	s, id := previewScene(t)
	base := "/shared-sessions/" + id
	if got := s.call(s.bia, http.MethodPost, base+"/preview", "", http.StatusForbidden); !strings.Contains(got, "access_not_given") {
		t.Errorf("sem a permissão: %s", got)
	}
	if got := s.port(id, 3000, http.StatusForbidden); !strings.Contains(got, "access_not_offered") {
		t.Errorf("de fábrica: %s", got)
	}
	s.offer(cp.Sharing{Preview: new(true)})
	if got := s.port(id, 5173, http.StatusConflict); !strings.Contains(got, "port_closed") {
		t.Errorf("porta fechada: %s", got)
	}
	s.port(id, 3000, http.StatusNoContent)
	if got := s.call(s.bia, http.MethodGet, "/shared-sessions", "", http.StatusOK); !strings.Contains(got, `"previewPort":3000,"previewUp":true`) {
		t.Errorf("recebidas: %s", got)
	}
	if got := s.call(s.ana, http.MethodGet, "/sandboxes/sbx-1/sessions/s1/shares", "", http.StatusOK); !strings.Contains(got, `"ports":[3000]`) || !strings.Contains(got, `"previewPort":3000`) {
		t.Errorf("a dona vê: %s", got)
	}
	var link previewLinkView
	_ = json.Unmarshal([]byte(s.call(s.bia, http.MethodPost, base+"/preview", "", http.StatusOK)), &link)
	if !strings.HasPrefix(link.URL, "http://"+id+"-3000.preview.localhost") {
		t.Fatalf("link: %s", link.URL)
	}
	// O endereço fixo leva a Bia ao link e para as outras pessoas, sem dizer o que há.
	fixed := s.ts.URL + "/api/v1" + base + "/preview"
	resp := s.visit(s.bia, fixed)
	if at := resp.Header.Get("Location"); resp.StatusCode != http.StatusSeeOther || !strings.Contains(at, id+"-3000.preview.localhost") || at == link.URL {
		t.Errorf("endereço fixo: %d %s", resp.StatusCode, at)
	}
	for name, c := range map[string]*http.Client{"a dona": s.ana, "administrador": s.ops} {
		resp := s.visit(c, fixed)
		if body, _ := io.ReadAll(resp.Body); resp.StatusCode != http.StatusNotFound || !strings.Contains(string(body), "não está aberta para você") {
			t.Errorf("%s: %d %s", name, resp.StatusCode, body)
		}
		s.call(c, http.MethodPost, base+"/preview", "", http.StatusNotFound)
	}
	if resp := s.visit(&http.Client{}, fixed); resp.StatusCode != http.StatusSeeOther || strings.Contains(resp.Header.Get("Location"), id) {
		t.Errorf("sem entrar: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}

	// Entra, usa, e a permissão tirada corta a resposta em andamento.
	browser := &http.Client{}
	cookies := s.visit(browser, link.URL).Cookies()
	address := "http://" + id + "-3000.preview.localhost"
	if body, _ := io.ReadAll(s.visit(browser, address+"/", cookies...).Body); string(body) != "olá" {
		t.Errorf("aplicação: %s", body)
	}
	long := s.visit(browser, address+"/longa", cookies...)
	if _, err := io.ReadFull(long.Body, make([]byte, len("olá"))); err != nil {
		t.Fatal(err)
	}
	s.port(id, 0, http.StatusNoContent)
	ended := make(chan error, 1)
	go func() { _, err := io.Copy(io.Discard, long.Body); ended <- err }()
	select {
	case err := <-ended:
		if err == nil {
			t.Error("a resposta cortada pareceu inteira")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a resposta continua")
	}
	if resp := s.visit(browser, address+"/", cookies...); resp.StatusCode != http.StatusForbidden {
		t.Errorf("depois do fim: %d", resp.StatusCode)
	}
	audit := s.call(s.ops, http.MethodGet, "/audit", "", http.StatusOK)
	for _, want := range []string{"session.preview_open", "acesso=preview porta=3000", "session.access_off"} {
		if !strings.Contains(audit, want) {
			t.Errorf("auditoria sem %q: %s", want, audit)
		}
	}
	if strings.Contains(audit, "/longa") {
		t.Errorf("a auditoria diz o que foi visto: %s", audit)
	}
}

// O login encerrado corta o preview do convite: a página volta à plataforma.
func TestSairDaPlataformaFechaOPreviewDoConvite(t *testing.T) {
	s, id := previewScene(t)
	s.offer(cp.Sharing{Preview: new(true)})
	s.port(id, 3000, http.StatusNoContent)
	var link previewLinkView
	_ = json.Unmarshal([]byte(s.call(s.bia, http.MethodPost, "/shared-sessions/"+id+"/preview", "", http.StatusOK)), &link)
	browser, address := &http.Client{}, "http://"+id+"-3000.preview.localhost/"
	cookies := s.visit(browser, link.URL).Cookies()
	if resp := s.visit(browser, address, cookies...); resp.StatusCode != http.StatusOK {
		t.Fatalf("com o login: %d", resp.StatusCode)
	}
	if status, body := do(t, s.bia, http.MethodPost, s.ts.URL+"/api/auth/logout", "", csrf); status >= 300 {
		t.Fatalf("sair: %d %s", status, body)
	}
	if resp := s.visit(browser, address, cookies...); resp.StatusCode != http.StatusSeeOther || !strings.HasSuffix(resp.Header.Get("Location"), "/shared-sessions/"+id+"/preview") {
		t.Errorf("depois de sair: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
}

// Com HTTPS, o cookie do login não pode vir de um endereço vizinho.
func TestCookieDaPlataformaComHTTPS(t *testing.T) {
	h := newHarnessWith(t, Config{PublicURL: "/", SecureCookies: true})
	resp, err := noRedirect(&http.Client{}).Get(h.ts.URL + "/api/auth/login")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	c := resp.Cookies()
	if len(c) != 1 || c[0].Name != "__Host-ra_oauth" || !c[0].Secure || c[0].Path != "/" || c[0].Domain != "" {
		t.Fatalf("cookie: %+v", c)
	}
}

// Com HTTPS, entrar, usar e sair passam pelo cookie com o prefixo. O sem prefixo, que um
// vizinho pode plantar, não entra: ao entrar, o login dele acaba e ele é apagado.
func TestLoginComHTTPS(t *testing.T) {
	h := newHarnessWith(t, Config{PublicURL: "/", SecureCookies: true})
	h.authn.Identity = ana
	ask := func(method, path string, cookies ...string) *http.Response {
		t.Helper()
		req, _ := http.NewRequestWithContext(testContext(t), method, h.ts.URL+path, nil)
		req.Header.Set("X-Requested-With", "teste")
		req.Header.Set("Cookie", strings.Join(cookies, "; "))
		resp, err := noRedirect(&http.Client{}).Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp
	}
	given := func(resp *http.Response, name string) *http.Cookie {
		t.Helper()
		for _, c := range resp.Cookies() {
			if c.Name == name {
				return c
			}
		}
		t.Fatalf("%s não veio: %d %v", name, resp.StatusCode, resp.Cookies())
		return nil
	}
	signIn := func(extra ...string) *http.Response {
		t.Helper()
		start := ask(http.MethodGet, "/api/auth/login")
		state := given(start, "__Host-ra_oauth")
		return ask(http.MethodGet, start.Header.Get("Location"), append(extra, state.Name+"="+state.Value)...)
	}
	me := func(cookie string) int { t.Helper(); return ask(http.MethodGet, "/api/v1/me", cookie).StatusCode }

	first := given(signIn(), "__Host-ra_session").Value
	if got := me("__Host-ra_session=" + first); got != http.StatusOK {
		t.Fatalf("com o login: %d", got)
	}
	if got := me("ra_session=" + first); got != http.StatusUnauthorized {
		t.Errorf("sem o prefixo: %d", got)
	}
	// Dois cookies antigos: um plantado, sem login, e o do login de antes da atualização.
	again := signIn("ra_session=plantado", "ra_session="+first)
	if old := given(again, "ra_session"); old.Value != "" || old.MaxAge >= 0 {
		t.Errorf("o cookie antigo ficou: %+v", old)
	}
	if got := me("__Host-ra_session=" + first); got != http.StatusUnauthorized {
		t.Errorf("o login antigo continua: %d", got)
	}
	session := "__Host-ra_session=" + given(again, "__Host-ra_session").Value
	if got := me(session); got != http.StatusOK {
		t.Errorf("o login novo: %d", got)
	}
	if out := ask(http.MethodPost, "/api/auth/logout", session); out.StatusCode != http.StatusOK || given(out, "__Host-ra_session").Value != "" {
		t.Errorf("sair: %d", out.StatusCode)
	}
	if got := me(session); got != http.StatusUnauthorized {
		t.Errorf("depois de sair: %d", got)
	}
}
