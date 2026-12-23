package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/connections"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/scm"
	"remote-agents/internal/protocol"
)

// Do cadastro da chave ao git de uma sandbox: o segredo não volta, e o que a sandbox usa
// nunca passa por ela.
func TestRoboDoTimePorInstalacaoNaAPI(t *testing.T) {
	h, server, logs := codeHarness(t, true)
	ctx := context.Background()
	admin, mine := h.login(t, ops), h.login(t, ana)
	api := h.ts.URL + "/api/v1"
	install := cptest.AppInstall{Account: "acme", Permissions: scm.Permissions{"metadata": "read", "contents": "write"}, Repos: map[string]map[string]string{"acme/api": {"ana": "admin"}}}
	server.InstallApp(77, install)
	users, err := h.store.UpsertUser(ctx, cp.User{Subject: ana.Subject, Email: ana.Email, Name: ana.Name, Role: ana.Role})
	if err != nil {
		t.Fatal(err)
	}
	for _, err := range []error{
		h.store.SetOrganization(ctx, cp.Organization{Name: "Acme", Policy: cp.TeamPolicy{TeamAccounts: true}}),
		h.store.CreateTeam(ctx, cp.Team{ID: "web", Name: "Web"}),
		h.store.AddMember(ctx, "web", users.ID, cp.TeamMaintainer),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	key, _ := json.Marshal(cptest.AppPEM())
	status, body := do(t, admin, "POST", api+"/code-apps", `{"provider":"github","clientId":"`+cptest.OAuthClientID+`","clientSecret":"`+cptest.OAuthClientSecret+`","privateKey":`+string(key)+`}`, csrf)
	var app connections.App
	if err := json.Unmarshal([]byte(body), &app); err != nil || status != http.StatusCreated || !app.HasKey || strings.Contains(body, "PRIVATE") {
		t.Fatalf("cadastrar: %d %s", status, body)
	}
	status, body = do(t, mine, "POST", api+"/connection-authorizations", `{"appId":"`+app.ID+`","repositories":{"all":true,"only":[]}}`, csrf)
	var started connections.Started
	if err := json.Unmarshal([]byte(body), &started); err != nil || started.URL == "" {
		t.Fatalf("%d %s", status, body)
	}
	state, code := server.Approve(t, started.URL, "ana")
	h.goBack(t, mine, url.Values{"state": {state}, "code": {code}})

	if status, body = do(t, mine, "GET", api+"/teams/web/installations", "", nil); status != 200 || !strings.Contains(body, `"connected":true`) || !strings.Contains(body, `{"id":77,"account":"acme","suspended":false}`) {
		t.Errorf("instalações: %d %s", status, body)
	}
	if status, body = do(t, mine, "GET", api+"/teams/web/installations/77/repositories?appId="+app.ID, "", nil); status != 200 || !strings.Contains(body, `"items":["acme/api"]`) {
		t.Errorf("repositórios: %d %s", status, body)
	}
	if status, _ = do(t, mine, "GET", api+"/teams/web/installations/x/repositories?appId="+app.ID, "", nil); status != http.StatusUnprocessableEntity {
		t.Errorf("número inválido: %d", status)
	}
	request := `{"appId":"` + app.ID + `","installationId":77,"repositories":{"all":false,"only":["acme/api"]}`
	status, body = do(t, mine, "POST", api+"/teams/web/installations", request+`}`, csrf)
	var account cp.Connection
	if err := json.Unmarshal([]byte(body), &account); err != nil || status != http.StatusCreated || account.Username != "acme-agentes[bot]" || !strings.Contains(body, `"auth":"installation"`) {
		t.Fatalf("instalar: %d %s", status, body)
	}
	previous, _ := json.Marshal(account.Repositories)
	again := strings.Replace(request, `"only"`, `"previous":`+string(previous)+`,"only"`, 1) + `}`
	if status, body = do(t, mine, "PUT", api+"/teams/web/connections/"+account.ID+"/installation", again, csrf); status != 200 {
		t.Errorf("confirmar a instalação: %d %s", status, body)
	}

	sb := cp.Sandbox{ID: "sbx-1", OwnerID: users.ID, TeamID: "web", ConnectionID: account.ID, Blueprint: "linux-claude", RepoURL: server.URL + "/acme/api.git", State: cp.StateRunning}
	if err := h.store.CreateSandbox(ctx, sb, cp.Quota{}); err != nil {
		t.Fatal(err)
	}
	git := func() (int, string) {
		t.Helper()
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, h.ts.URL+protocol.PlatformGitPath+strings.TrimPrefix(server.URL, "https://")+"/acme/api.git/info/refs?service=git-upload-pack", nil)
		req.Header.Set("Authorization", "Bearer "+relayToken)
		req.Header.Set(protocol.SandboxHeader, sb.ID)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		out, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(out) + fmt.Sprint(resp.Header)
	}
	if status, body = git(); status != 200 || !strings.Contains(body, "refs de acme/api") {
		t.Fatalf("git: %d %s", status, body)
	}
	seen := body
	issued, _ := server.AppTokens()
	if len(issued) != 1 || issued[0].Repo != "acme/api" || fmt.Sprint(issued[0].Permissions) != "map[contents:read]" {
		t.Errorf("ler o repositório pede só leitura: %+v", issued)
	}
	install.Suspended = true
	server.InstallApp(77, install)
	if status, body = git(); status == 200 || !strings.Contains(body, "suspensa") {
		t.Errorf("suspensa, a sandbox lê o motivo: %d %s", status, body)
	}
	if status, body = git(); status != http.StatusForbidden || !strings.Contains(body, "suspensa") {
		t.Errorf("e continua parada: %d %s", status, body)
	}
	_, list := do(t, mine, "GET", api+"/teams/web/connections", "", nil)
	if !strings.Contains(list, `"reconnect":"suspended"`) {
		t.Errorf("na tela: %s", list)
	}
	for _, secret := range []string{"PRIVATE KEY", "ghs_", "ref-instalacao-"} {
		if strings.Contains(seen+body+list+logs.String(), secret) {
			t.Errorf("vazou %q", secret)
		}
	}
}
