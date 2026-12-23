package api

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"remote-agents/internal/agenttoken"
	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/auth"
	"remote-agents/internal/controlplane/connections"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/github"
	"remote-agents/internal/controlplane/gitlab"
	"remote-agents/internal/controlplane/memstore"
	"remote-agents/internal/controlplane/scm"
	"remote-agents/internal/controlplane/secrets"
)

// oauthHarness é a API com um GitLab simulado que autoriza contas.
func oauthHarness(t *testing.T) (harness, *cptest.OAuthServer, *strings.Builder) {
	t.Helper()
	return codeHarness(t, false)
}

func codeHarness(t *testing.T, onGitHub bool) (harness, *cptest.OAuthServer, *strings.Builder) {
	t.Helper()
	logs := &strings.Builder{}
	log := slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	server, store, vault := cptest.NewOAuthServer(t, onGitHub), memstore.New(), secrets.NewStore(secrets.NewMemory())
	refs := scm.NewReferences()
	registry := scm.Registry{gitlab.Provider(server.URL, gitlab.NewWithHTTP(server.Client()))}
	if onGitHub {
		hub := github.NewWithHTTP(server.Client())
		registry = scm.Registry{github.WithInstallations(github.Provider(server.URL, hub), hub, refs)}
	}
	services := testServices(cp.Config{AgentKeys: agenttoken.Keys{Current: testKey}, SCM: registry}, store, liveStore{store: store}, vault)
	accounts := connections.New(store, vault, registry, services.Sandboxes, log)
	accounts.UseReferences(refs)
	services.Sandboxes.UseConnectionTokens(accounts)
	accounts.UseOAuth(connections.OAuthDeps{Callback: cptest.OAuthCallback, Rotations: scm.NewRotations(), Notify: func(string, string) {}, Now: time.Now})
	authn := auth.NewDev("/api/auth/callback")
	srv := New(Config{PublicURL: "/", GitTransport: server.Client().Transport}, services, authn, &fakeRelay{}, log, &Integrations{Secrets: vault, Connections: accounts}, AgentTools{Token: relayToken})
	ts := httptest.NewServer(handler(t, srv))
	t.Cleanup(ts.Close)
	return harness{ts: ts, svc: services.Sandboxes, store: store, authn: authn}, server, logs
}

// goBack é o navegador voltando do servidor; devolve para onde a plataforma o manda.
func (h harness) goBack(t *testing.T, c *http.Client, query url.Values) url.Values {
	t.Helper()
	stay := *c
	stay.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := stay.Get(h.ts.URL + ConnectionReturnPath + "?" + query.Encode())
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	to, err := url.Parse(resp.Header.Get("Location"))
	if err != nil || resp.StatusCode != http.StatusFound || to.Host != "" || to.Path != "/" {
		t.Fatalf("volta: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
	for _, value := range []string{query.Get("code"), query.Get("state")} {
		if value != "" && strings.Contains(string(body)+to.String(), value) {
			t.Errorf("a volta repete o que veio na URL: %s %s", to, body)
		}
	}
	return to.Query()
}

func TestConectarPelaAplicacaoNaAPI(t *testing.T) {
	h, server, logs := oauthHarness(t)
	admin, mine, other := h.login(t, ops), h.login(t, ana), h.login(t, bia)
	api := h.ts.URL + "/api/v1"
	status, body := do(t, admin, "POST", api+"/code-apps", `{"provider":"gitlab","clientId":"`+cptest.OAuthClientID+`","clientSecret":"`+cptest.OAuthClientSecret+`"}`, csrf)
	var app connections.App
	if err := json.Unmarshal([]byte(body), &app); err != nil || status != http.StatusCreated || strings.Contains(body, cptest.OAuthClientSecret) {
		t.Fatalf("cadastrar: %d %s", status, body)
	}
	if status, body = do(t, admin, "GET", api+"/code-apps", "", nil); status != 200 || !strings.Contains(body, `"callbackUrl":"`+cptest.OAuthCallback) || strings.Contains(body, cptest.OAuthClientSecret) {
		t.Errorf("lista: %d %s", status, body)
	}
	if _, body = do(t, mine, "GET", api+"/connections/servers", "", nil); !strings.Contains(body, app.ID) || strings.Contains(body, cptest.OAuthClientID) {
		t.Errorf("servidores: %s", body)
	}

	begin := func(c *http.Client, request, username string) url.Values {
		t.Helper()
		status, body := do(t, c, "POST", api+"/connection-authorizations", request, csrf)
		var started connections.Started
		if err := json.Unmarshal([]byte(body), &started); err != nil || status != http.StatusCreated {
			t.Fatalf("começar: %d %s", status, body)
		}
		state, code := server.Approve(t, started.URL, username)
		return url.Values{"state": {state}, "code": {code}}
	}
	fresh := `{"appId":"` + app.ID + `","repositories":` + allRepos + `}`

	// Quem abre o link de outra pessoa, ou sem login, não conecta nada.
	back := begin(mine, fresh, "ana")
	if to := h.goBack(t, http.DefaultClient, back); to.Get("connection_error") != "session" {
		t.Errorf("sem login: %v", to)
	}
	if to := h.goBack(t, other, back); to.Get("connection_error") != "other" {
		t.Errorf("outra pessoa: %v", to)
	}
	if to := h.goBack(t, mine, back); to.Get("connection_error") != "expired" {
		t.Errorf("já gasta: %v", to)
	}

	back = begin(mine, fresh, "ana")
	back.Set("next", "https://malicioso.example.com") // nada na URL muda para onde se volta
	// Renovar o login em outra aba troca o cookie, e a autorização continua.
	h.authn.Identity = ana
	if resp, err := mine.Get(h.ts.URL + "/api/auth/login"); err != nil {
		t.Fatal(err)
	} else {
		resp.Body.Close()
	}
	id := h.goBack(t, mine, back).Get("connection")
	var got connections.Authorization
	if status, body = do(t, mine, "GET", api+"/connection-authorizations/"+id, "", nil); json.Unmarshal([]byte(body), &got) != nil || status != 200 || got.State != connections.AuthorizationConnected {
		t.Fatalf("resultado: %d %s", status, body)
	}
	for _, step := range []struct{ method, path string }{{"GET", ""}, {"POST", "/confirm"}, {"DELETE", ""}} {
		if status, body := do(t, other, step.method, api+"/connection-authorizations/"+id+step.path, "", csrf); status != http.StatusGone || !strings.Contains(body, "authorization_expired") {
			t.Errorf("%s%s por outra pessoa: %d %s", step.method, step.path, status, body)
		}
	}

	again := `{"connectionId":"` + got.Connection.ID + `"}`
	id = h.goBack(t, mine, begin(mine, again, "bia")).Get("connection")
	if status, body = do(t, mine, "POST", api+"/connection-authorizations/"+id+"/confirm", "", csrf); status != 200 || !strings.Contains(body, `"username":"bia"`) {
		t.Errorf("confirmar: %d %s", status, body)
	}
	id = h.goBack(t, mine, begin(mine, again, "ana")).Get("connection")
	if status, body = do(t, mine, "DELETE", api+"/connection-authorizations/"+id, "", csrf); status != http.StatusNoContent {
		t.Errorf("desistir: %d %s", status, body)
	}
	if status, body = do(t, mine, "DELETE", api+"/connections/"+got.Connection.ID, "", csrf); status != 200 || !strings.Contains(body, `"revocation":"revoked"`) {
		t.Errorf("apagar: %d %s", status, body)
	}

	if status, body = do(t, admin, "PATCH", api+"/code-apps/"+app.ID, `{"clientSecret":"novo"}`, csrf); status != 200 || strings.Contains(body, "novo") {
		t.Errorf("trocar o segredo: %d %s", status, body)
	}
	if status, body = do(t, admin, "DELETE", api+"/code-apps/"+app.ID, "", csrf); status != http.StatusNoContent {
		t.Errorf("apagar a aplicação: %d %s", status, body)
	}
	for _, secret := range []string{back.Get("state"), back.Get("code"), "acesso-", "renovacao-", cptest.OAuthClientSecret} {
		if strings.Contains(logs.String(), secret) {
			t.Errorf("os registros têm %q", secret)
		}
	}
}
