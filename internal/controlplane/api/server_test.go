package api

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"remote-agents/internal/agenttoken"
	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/access"
	"remote-agents/internal/controlplane/auth"
	"remote-agents/internal/controlplane/blueprints"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/editor"
	"remote-agents/internal/controlplane/images"
	"remote-agents/internal/controlplane/memory"
	"remote-agents/internal/controlplane/memstore"
	"remote-agents/internal/controlplane/network"
	"remote-agents/internal/controlplane/profiles"
	"remote-agents/internal/controlplane/provider"
	"remote-agents/internal/controlplane/recordings"
	"remote-agents/internal/controlplane/scim"
	"remote-agents/internal/controlplane/secrets"
	"remote-agents/internal/controlplane/sharing"
	"remote-agents/internal/controlplane/splits"
	"remote-agents/internal/controlplane/storetest"
	"remote-agents/internal/controlplane/teams"
	"remote-agents/internal/controlplane/themes"
	"remote-agents/internal/controlplane/tokens"
	"remote-agents/internal/controlplane/webcookie"
	"remote-agents/internal/controlplane/webhooks"
	"remote-agents/internal/protocol"
)

type nopProvider struct{}

func (nopProvider) InstantCopy() bool { return false }

func (nopProvider) Create(_ context.Context, s provider.Spec) (string, error) {
	return "ref-" + s.SandboxID, nil
}
func (n nopProvider) Recreate(ctx context.Context, s provider.Spec) (string, error) {
	return n.Create(ctx, s)
}
func (nopProvider) VolumeExists(context.Context, string) (bool, error) { return true, nil }
func (nopProvider) Stopped(context.Context, string) (bool, error)      { return false, nil }
func (nopProvider) Find(_ context.Context, id string) (string, error)  { return "ref-" + id, nil }
func (nopProvider) Start(context.Context, string, provider.Size) error { return nil }
func (nopProvider) Stop(context.Context, string) error                 { return nil }
func (nopProvider) Delete(context.Context, string) error               { return nil }
func (nopProvider) DeleteVolume(context.Context, string) error         { return nil }
func (nopProvider) Running(context.Context, string) (bool, error)      { return true, nil }
func (nopProvider) CopyVolume(context.Context, string, string, string) error {
	return nil
}

func (nopProvider) VolumeSize(context.Context, string, string) (int64, error) { return 0, nil }
func (nopProvider) SavedLogins(context.Context, string, string) ([]protocol.SavedLogin, error) {
	return nil, nil
}
func (nopProvider) EraseLogin(context.Context, string, string, protocol.SavedLogin) error { return nil }
func (nopProvider) SnapshotVolume(context.Context, string, string, string) error          { return nil }

// fakeRelay registra o que chegou "ao Relay".
type fakeRelay struct {
	driving func(name string) // o nome de quem conduz
	mu      sync.Mutex
	paths   []string
	created []string
	refuse  error            // o que a abertura de uma sessão responde
	serve   http.HandlerFunc // atende no lugar da resposta de sempre
	answer  int              // o status do que é repassado; zero é um que só o teste usa
	// watch abre a tela para quem acompanha; nil é o Relay fora do ar.
	watch func(ctx context.Context, sandboxID, session string) (*websocket.Conn, error)
}

func (f *fakeRelay) CreateSession(_ context.Context, sbx, name string, launch cp.AgentLaunch, _ []string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.refuse != nil {
		return "", f.refuse
	}
	f.created = append(f.created, sbx+"|"+name+"|"+launch.Command)
	if name == "" {
		name = "s1"
	}
	return name, nil
}

func (f *fakeRelay) Drive(ctx context.Context, sandboxID, session, _, driver string) (*websocket.Conn, error) {
	f.mu.Lock()
	note := f.driving
	f.mu.Unlock()
	if note != nil {
		note(driver)
	}
	return f.Watch(ctx, sandboxID, session)
}

func (f *fakeRelay) Watch(ctx context.Context, sandboxID, session string) (*websocket.Conn, error) {
	f.mu.Lock()
	watch := f.watch
	f.mu.Unlock()
	if watch == nil {
		return nil, errors.New("relay fora do ar")
	}
	return watch(ctx, sandboxID, session)
}

func (f *fakeRelay) SendInput(context.Context, string, string, string) error { return nil }

func (f *fakeRelay) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.paths = append(f.paths, r.Method+" "+r.URL.Path)
	f.mu.Unlock()
	if f.serve != nil {
		f.serve(w, r)
		return
	}
	w.WriteHeader(cmp.Or(f.answer, http.StatusTeapot))
}

type harness struct {
	sharing    *sharing.Service
	logins     *LoginRoutes
	ts         *httptest.Server
	svc        *cp.Service
	blueprints *blueprints.Service
	memories   *memory.Service
	store      *memstore.Store
	relay      *fakeRelay
	authn      *auth.Dev
}

var testKey = []byte(strings.Repeat("k", agenttoken.MinKeySize))

// testServices monta os serviços do domínio com um blueprint no catálogo.
func testServices(cfg cp.Config, db cp.Store, live cp.LiveSource, users cp.UserSecrets) Services {
	return testServicesOn(nopProvider{}, cfg, db, live, users)
}

func testServicesOn(prov provider.Provider, cfg cp.Config, db cp.Store, live cp.LiveSource, users cp.UserSecrets) Services {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	library := blueprints.NewLibrary(db, []cp.Blueprint{{ID: "linux-claude", Name: "Linux", SessionInit: "claude", Source: cp.BlueprintBuiltin}}, log)
	svc := cp.NewService(cfg, db, prov, live, users, library, log)
	svc.UseImages(images.New(images.Deps{Store: db, Library: library, Policies: svc, Keys: secrets.NewStore(secrets.NewMemory()), Provider: prov, Audit: svc, Log: log}))
	sender, _ := webhooks.NewSender("", "")
	typist, _ := live.(cp.Typist)          // só os testes das sugestões digitam
	files, _ := live.(cp.AttachmentSource) // e só os dos anexos os têm
	shares := sharing.New(db, svc, live, typist, files, log)
	screens, _ := live.(interface {
		Screen(ctx context.Context, sandboxID, session string) (*websocket.Conn, error)
	}) // só os testes das gravações a abrem
	recorder := recordings.New(recordings.Deps{
		Store: db, Platform: svc, Live: live, Tell: shares.TellRecording, Keys: secrets.NewStore(secrets.NewMemory()), Log: log, Now: time.Now,
		Open: func(ctx context.Context, sandboxID, session string) (recordings.Screen, error) {
			return screens.Screen(ctx, sandboxID, session)
		},
	})
	shares.UseRecordings(recorder.Active)
	svc.UseRecordings(recorder.Learn)
	svc.UseSharing(shares.EndSession)
	groups := teams.New(db, svc, cptest.NoAccounts{})
	groups.AccessChanged, groups.Leaving = func(ctx context.Context) { shares.Recheck(ctx); recorder.Recheck(ctx) }, shares.Leaving
	return Services{
		Sharing: shares, Recordings: recorder,
		Splits:    splits.New(splits.Deps{Store: db, Sandboxes: svc, Blueprints: library, Sessions: &fakeSessionCmds{}, Log: log, Now: time.Now, SessionLink: func(id string) string { return "[Sessão](https://agentes.example.com/" + id + ")" }}),
		WebEditor: fakeWebEditors(cfg, svc, access.NewSessions(db, svc, log).Check, log),
		Editor:    editor.New(svc, echoSandbox{}, access.NewSessions(db, svc, log).Check, log),
		Sandboxes: svc, Blueprints: blueprints.New(cfg, library, db, prov, svc, users, log),
		Memories: memory.New(db, svc), Profiles: profiles.New(db, svc, library, nopApplier{}, log), Sessions: access.NewSessions(db, svc, log), Groups: access.NewGroups(db, svc, groups), Directory: scim.New(db, svc, log), Themes: themes.New(db, svc, log), Teams: groups, Tokens: tokens.New(db, svc, log),
		Webhooks: webhooks.New(db, secrets.NewStore(secrets.NewMemory()), svc, sender, nil, log),
	}
}

func newHarness(t *testing.T) harness {
	t.Helper()
	return newHarnessWith(t, Config{PublicURL: "/", AllowedOrigins: []string{"http://localhost:5173"}})
}

func newHarnessWith(t *testing.T, cfg Config) harness {
	t.Helper()
	return newHarnessLive(t, cfg, nil)
}

// newHarnessLive monta o harness com uma fonte das sandboxes ligadas no Relay.
func newHarnessLive(t *testing.T, cfg Config, live cp.LiveSource) harness {
	t.Helper()
	return newHarnessOn(t, cfg, cp.Config{AgentKeys: agenttoken.Keys{Current: testKey}}, live)
}

// newHarnessOn é newHarnessLive com outra instalação.
func newHarnessOn(t *testing.T, cfg Config, platform cp.Config, live cp.LiveSource) harness {
	t.Helper()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	store := memstore.New()
	store.SSOIssuer = storetest.SSOIssuer
	services := testServices(platform, store, live, nil)
	svc := services.Sandboxes
	relay := &fakeRelay{}
	authn := auth.NewDev("/api/auth/callback")
	vault := secrets.NewStore(secrets.NewMemory())
	logins := &LoginRoutes{Logins: access.New(svc, store, vault), Secret: vault.LoginSecret}
	srv := New(cfg, services, authn, relay, log, Themes{}, AgentTools{Token: relayToken}, logins,
		&NetworkRoutes{Network: testNetwork(store, svc, services.Blueprints.Library, log), Token: relayToken}, &ImageRoutes{Images: svc.Images().(*images.Service)})
	ts := httptest.NewServer(handler(t, srv))
	t.Cleanup(ts.Close)
	cutOff := func(ctx context.Context, id string) { services.Sharing.Recheck(ctx); svc.CutOffPerson(ctx, id) }
	logins.Logins.CutOff, services.Sessions.CutOff = cutOff, cutOff
	logins.Logins.LoginsEnded = services.Sessions.Recheck
	services.Directory.CutOff, services.Directory.LoginsEnded = cutOff, services.Sessions.Recheck
	services.Directory.Follow, services.Groups.KeptAdmin, services.Groups.Behind = services.Groups.Sync, services.Directory.KeptAdmin, services.Directory.Behind
	services.Sessions.Ended = func(ctx context.Context) { cfg.Preview.Recheck(); services.Sharing.Recheck(ctx) }
	h := harness{sharing: services.Sharing, logins: logins, ts: ts, svc: svc, blueprints: services.Blueprints, memories: services.Memories, store: store, relay: relay, authn: authn}
	egressSync(t, h, relayToken, `{"base":["pypi.org"],"identifies":true}`)
	return h
}

// testNetwork é a rede com as listas por blueprint ligadas e a identificação conferida.
func testNetwork(store cp.Store, svc *cp.Service, library *blueprints.Library, log *slog.Logger) *network.Service {
	n := network.New(store, svc, log)
	n.Blueprints, n.AllBlueprints = library.UserBlueprint, library.All
	n.Identify(func(context.Context) ([]provider.Endpoint, error) {
		return []provider.Endpoint{{IPs: []string{"10.0.0.5"}, Build: true}}, nil
	})
	_ = store.SetNetworkIdentity(context.Background(), cp.NetworkIdentity{State: cp.IdentityOK, CheckedAt: time.Now()})
	svc.UseNetwork(n)
	return n
}

// client faz login (modo dev) e devolve um http.Client com o cookie de sessão.
func (h harness) login(t *testing.T, id auth.Identity) *http.Client {
	t.Helper()
	h.authn.Identity = id
	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar}
	resp, err := c.Get(h.ts.URL + "/api/auth/login")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK { // segue até "/" (404 do mux vira 404); aceitamos qualquer destino final
		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("login terminou com %d", resp.StatusCode)
		}
	}
	return c
}

var ana = auth.Identity{Subject: "ana", Email: "ana@x.com", Name: "Ana", Role: cp.RoleDev}
var bia = auth.Identity{Subject: "bia", Email: "bia@x.com", Name: "Bia", Role: cp.RoleDev}
var ops = auth.Identity{Subject: "ops", Email: "ops@x.com", Name: "Ops", Role: cp.RoleAdmin}

func do(t *testing.T, c *http.Client, method, url, body string, headers map[string]string) (int, string) {
	t.Helper()
	req, _ := http.NewRequest(method, url, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(data)
}

var csrf = map[string]string{"X-Requested-With": "teste"}

func TestSemLoginRecebe401(t *testing.T) {
	h := newHarness(t)
	status, body := do(t, http.DefaultClient, http.MethodGet, h.ts.URL+"/api/v1/me", "", nil)
	if status != http.StatusUnauthorized || !strings.Contains(body, "unauthenticated") {
		t.Fatalf("%d %s", status, body)
	}
	jar, _ := cookiejar.New(nil)
	u, _ := url.Parse(h.ts.URL)
	jar.SetCookies(u, []*http.Cookie{{Name: webcookie.Session, Value: "inventado"}})
	status, _ = do(t, &http.Client{Jar: jar}, http.MethodGet, h.ts.URL+"/api/v1/me", "", nil)
	if status != http.StatusUnauthorized {
		t.Fatalf("sessão inválida: %d", status)
	}
}

func TestLoginEMe(t *testing.T) {
	h := newHarness(t)
	c := h.login(t, ana)
	status, body := do(t, c, http.MethodGet, h.ts.URL+"/api/v1/me", "", nil)
	if status != http.StatusOK || !strings.Contains(body, `"email":"ana@x.com"`) || !strings.Contains(body, `"role":"dev"`) {
		t.Fatalf("%d %s", status, body)
	}
	audit, _ := h.store.PageAudit(context.Background(), cp.PageQuery{Limit: 5})
	if len(audit) == 0 || audit[0].Action != "auth.login" {
		t.Fatalf("login deveria ser auditado: %+v", audit)
	}
	resp, err := http.Get(h.ts.URL + "/api/healthz")
	if err != nil || resp.StatusCode != 200 || resp.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("healthz/cabeçalhos: %v %v", resp, err)
	}
}

// finalURL segue os redirecionamentos e devolve onde o navegador parou.
func finalURL(t *testing.T, c *http.Client, url string) string {
	t.Helper()
	resp, err := c.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp.Request.URL.RequestURI()
}

func TestCallbackRecusaEstadoInvalido(t *testing.T) {
	h := newHarness(t)
	if got := finalURL(t, http.DefaultClient, h.ts.URL+"/api/auth/callback?code=dev&state=x"); got != "/?login_error=expired" {
		t.Fatalf("sem cookie de estado: %s", got)
	}
	// Estado certo, código recusado pelo provedor.
	jar, _ := cookiejar.New(nil)
	u, _ := url.Parse(h.ts.URL)
	jar.SetCookies(u, []*http.Cookie{{Name: webcookie.OAuth, Value: "st.nonce."}})
	if got := finalURL(t, &http.Client{Jar: jar}, h.ts.URL+"/api/auth/callback?code=errado&state=st"); got != "/?login_error=failed" {
		t.Fatalf("código recusado: %s", got)
	}
	if got := finalURL(t, http.DefaultClient, h.ts.URL+"/api/auth/login?provider=idp-x"); got != "/?login_error=unavailable" {
		t.Fatalf("provedor desconhecido: %s", got)
	}
}

func TestMutacoesExigemCabecalhoCSRF(t *testing.T) {
	h := newHarness(t)
	c := h.login(t, ana)
	status, body := do(t, c, http.MethodPost, h.ts.URL+"/api/v1/sandboxes", `{"blueprint":"linux-claude"}`, nil)
	if status != http.StatusForbidden || !strings.Contains(body, "csrf") {
		t.Fatalf("%d %s", status, body)
	}
	status, _ = do(t, c, http.MethodPost, h.ts.URL+"/api/auth/logout", "", nil)
	if status != http.StatusForbidden {
		t.Fatalf("logout sem CSRF: %d", status)
	}
}

func TestCicloDeVidaPelaAPI(t *testing.T) {
	h := newHarness(t)
	c := h.login(t, ana)

	status, body := do(t, c, http.MethodGet, h.ts.URL+"/api/v1/blueprints", "", nil)
	if status != 200 || !strings.Contains(body, "linux-claude") {
		t.Fatalf("blueprints: %d %s", status, body)
	}
	status, body = do(t, c, http.MethodPost, h.ts.URL+"/api/v1/sandboxes", `{"blueprint":"linux-claude"}`, csrf)
	if status != http.StatusAccepted {
		t.Fatalf("criar: %d %s", status, body)
	}
	var sb cp.Sandbox
	_ = json.Unmarshal([]byte(body), &sb)
	h.svc.Wait()

	status, body = do(t, c, http.MethodGet, h.ts.URL+"/api/v1/sandboxes", "", nil)
	if status != 200 || !strings.Contains(body, `"state":"running"`) {
		t.Fatalf("listar: %d %s", status, body)
	}
	for _, step := range []struct{ path, want string }{{"/suspend", "suspending"}, {"/resume", "resuming"}} {
		status, body = do(t, c, http.MethodPost, h.ts.URL+"/api/v1/sandboxes/"+sb.ID+step.path, "", csrf)
		if status != http.StatusAccepted || !strings.Contains(body, step.want) {
			t.Fatalf("%s: %d %s", step.path, status, body)
		}
		h.svc.Wait()
	}
	status, body = do(t, c, http.MethodPost, h.ts.URL+"/api/v1/sandboxes/"+sb.ID+"/resume", "", csrf)
	if status != http.StatusConflict || !strings.Contains(body, "invalid_state") {
		t.Fatalf("retomar rodando: %d %s", status, body)
	}
	status, _ = do(t, c, http.MethodDelete, h.ts.URL+"/api/v1/sandboxes/"+sb.ID, "", csrf)
	if status != http.StatusAccepted {
		t.Fatalf("apagar: %d", status)
	}
	h.svc.Wait()
}

func TestEntradasInvalidas(t *testing.T) {
	h := newHarness(t)
	c := h.login(t, ana)
	for body, expected := range map[string]int{
		`{"blueprint":"nao-existe"}`: 422, `{nao é json`: 400, `{"blueprint":"linux-claude","extra":1}`: 400,
	} {
		status, resp := do(t, c, http.MethodPost, h.ts.URL+"/api/v1/sandboxes", body, csrf)
		if status != expected {
			t.Errorf("%s: %d %s", body, status, resp)
		}
	}
	status, _ := do(t, c, http.MethodDelete, h.ts.URL+"/api/v1/sandboxes/nao-existe", "", csrf)
	if status != http.StatusNotFound {
		t.Fatalf("apagar inexistente: %d", status)
	}
}

func TestPosseERepasseAoRelay(t *testing.T) {
	h := newHarness(t)
	anaC := h.login(t, ana)
	_, body := do(t, anaC, http.MethodPost, h.ts.URL+"/api/v1/sandboxes", `{"blueprint":"linux-claude"}`, csrf)
	var sb cp.Sandbox
	_ = json.Unmarshal([]byte(body), &sb)

	h.svc.Wait()

	status, body := do(t, anaC, http.MethodPost, h.ts.URL+"/api/v1/sandboxes/"+sb.ID+"/sessions", `{"name":"fix"}`, csrf)
	if status != http.StatusCreated || !strings.Contains(body, `"name":"fix"`) {
		t.Fatalf("dona deveria criar a sessão: %d %s", status, body)
	}
	if got := h.relay.created; len(got) != 1 || got[0] != sb.ID+"|fix|claude" {
		t.Fatalf("a sessão deveria rodar o agente do blueprint: %v", got)
	}
	// O navegador não escolhe o comando da sessão (sem shell na sandbox).
	status, _ = do(t, anaC, http.MethodPost, h.ts.URL+"/api/v1/sandboxes/"+sb.ID+"/sessions", `{"name":"x","command":"bash"}`, csrf)
	if status != http.StatusBadRequest {
		t.Fatalf("comando vindo do navegador deveria ser recusado: %d", status)
	}
	status, _ = do(t, anaC, http.MethodPost, h.ts.URL+"/api/v1/sandboxes/"+sb.ID+"/uploads?name=a.png", "x", csrf)
	if status != http.StatusTeapot {
		t.Fatalf("upload: %d", status)
	}

	biaC := h.login(t, bia)
	status, _ = do(t, biaC, http.MethodPost, h.ts.URL+"/api/v1/sandboxes/"+sb.ID+"/sessions", `{}`, csrf)
	if status != http.StatusNotFound {
		t.Fatalf("outra pessoa não pode usar a sandbox: %d", status)
	}

	// WebSocket de origem não permitida é recusado antes do Relay.
	status, _ = do(t, anaC, http.MethodGet, h.ts.URL+"/api/v1/sandboxes/"+sb.ID+"/sessions/s1/terminal", "",
		map[string]string{"Upgrade": "websocket", "Connection": "Upgrade", "Origin": "https://evil.example"})
	if status != http.StatusForbidden {
		t.Fatalf("origem não permitida: %d", status)
	}
	// Suspensa: o Relay não é chamado.
	_, _ = do(t, anaC, http.MethodPost, h.ts.URL+"/api/v1/sandboxes/"+sb.ID+"/suspend", "", csrf)
	h.svc.Wait()
	status, _ = do(t, anaC, http.MethodPost, h.ts.URL+"/api/v1/sandboxes/"+sb.ID+"/sessions", `{}`, csrf)
	if status != http.StatusConflict {
		t.Fatalf("sandbox suspensa: %d", status)
	}
	h.relay.mu.Lock()
	defer h.relay.mu.Unlock()
	if len(h.relay.paths) != 1 {
		t.Fatalf("Relay deveria ter recebido só o upload pelo repasse: %v", h.relay.paths)
	}
	audit, _ := h.store.PageAudit(context.Background(), cp.PageQuery{Limit: 10})
	actions := []string{}
	for _, a := range audit {
		actions = append(actions, a.Action)
	}
	if !strings.Contains(strings.Join(actions, ","), "attachment.upload") || !strings.Contains(strings.Join(actions, ","), "session.create") {
		t.Fatalf("auditoria: %v", actions)
	}
}

func TestBlueprintSalvoPelaAPI(t *testing.T) {
	h := newHarness(t)
	anaC := h.login(t, ana)
	_, body := do(t, anaC, http.MethodPost, h.ts.URL+"/api/v1/sandboxes", `{"blueprint":"linux-claude"}`, csrf)
	var sb cp.Sandbox
	_ = json.Unmarshal([]byte(body), &sb)
	h.svc.Wait()

	url := h.ts.URL + "/api/v1/sandboxes/" + sb.ID + "/blueprints"
	if status, _ := do(t, anaC, http.MethodPost, url, `{"name":" "}`, csrf); status != http.StatusUnprocessableEntity {
		t.Fatalf("sem nome: %d", status)
	}
	if status, _ := do(t, anaC, http.MethodPost, url, `{`, csrf); status != http.StatusBadRequest {
		t.Fatalf("JSON inválido: %d", status)
	}
	status, body := do(t, anaC, http.MethodPost, url, `{"name":"API pronta"}`, csrf)
	var bp cp.Blueprint
	_ = json.Unmarshal([]byte(body), &bp)
	if status != http.StatusCreated || bp.Source != cp.BlueprintSnapshot {
		t.Fatalf("salvar: %d %s", status, body)
	}
	del := h.ts.URL + "/api/v1/blueprints/" + bp.ID
	if status, _ := do(t, h.login(t, bia), http.MethodDelete, del, "", csrf); status != http.StatusNotFound {
		t.Fatalf("quem não criou não apaga: %d", status)
	}
	if status, _ := do(t, anaC, http.MethodDelete, del, "", csrf); status != http.StatusNoContent {
		t.Fatalf("apagar: %d", status)
	}
}

func TestAuditoriaSoParaAdmin(t *testing.T) {
	h := newHarness(t)
	status, _ := do(t, h.login(t, ana), http.MethodGet, h.ts.URL+"/api/v1/audit", "", nil)
	if status != http.StatusForbidden {
		t.Fatalf("dev: %d", status)
	}
	status, body := do(t, h.login(t, ops), http.MethodGet, h.ts.URL+"/api/v1/audit", "", nil)
	if status != http.StatusOK || !strings.Contains(body, "auth.login") {
		t.Fatalf("admin: %d %s", status, body)
	}
}

func TestLogout(t *testing.T) {
	h := newHarness(t)
	c := h.login(t, ana)
	status, body := do(t, c, http.MethodPost, h.ts.URL+"/api/auth/logout", "", csrf)
	if status != http.StatusOK || !strings.Contains(body, "logoutUrl") {
		t.Fatalf("%d %s", status, body)
	}
	status, _ = do(t, c, http.MethodGet, h.ts.URL+"/api/v1/me", "", nil)
	if status != http.StatusUnauthorized {
		t.Fatalf("depois do logout: %d", status)
	}
}

func TestErrosDeDominio(t *testing.T) {
	cases := map[error]int{
		cp.ErrNotFound: 404, cp.ErrForbidden: 403, cp.ErrInvalidInput: 422,
		cp.ErrInvalidTransition: 409, cp.ErrConflict: 409, io.EOF: 500,
	}
	for err, want := range cases {
		rec := httptest.NewRecorder()
		writeDomainError(rec, err)
		if rec.Code != want {
			t.Errorf("%v → %d, esperado %d", err, rec.Code, want)
		}
	}
}
