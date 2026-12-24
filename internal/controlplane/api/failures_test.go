package api

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"remote-agents/internal/agenttoken"
	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/access"
	"remote-agents/internal/controlplane/auth"
	"remote-agents/internal/controlplane/automation"
	"remote-agents/internal/controlplane/chat"
	"remote-agents/internal/controlplane/connections"
	"remote-agents/internal/controlplane/github"
	"remote-agents/internal/controlplane/gitlab"
	"remote-agents/internal/controlplane/images"
	"remote-agents/internal/controlplane/memstore"
	"remote-agents/internal/controlplane/scm"
	"remote-agents/internal/controlplane/secrets"
	"remote-agents/internal/controlplane/slack"
	"remote-agents/internal/controlplane/storetest"
	"remote-agents/internal/controlplane/teams"
	"remote-agents/internal/controlplane/variables"
	"remote-agents/internal/protocol"
)

// faultyKV é um cofre que pode cair.
type faultyKV struct {
	secrets.KV
	down bool
}

var errVaultDown = errors.New("cofre fora do ar")

func (f *faultyKV) Read(ctx context.Context, path string) (map[string]string, error) {
	if f.down {
		return nil, errVaultDown
	}
	return f.KV.Read(ctx, path)
}

func (f *faultyKV) Delete(ctx context.Context, path string) error {
	if f.down {
		return errVaultDown
	}
	return f.KV.Delete(ctx, path)
}

func (f *faultyKV) Write(ctx context.Context, path string, data map[string]string) error {
	if f.down {
		return errVaultDown
	}
	return f.KV.Write(ctx, path, data)
}

// brokenSessions é um Relay que recusa tudo.
type brokenSessions struct {
	fakeRelay
	err error // vazio, o Relay está fora do ar
}

func (b *brokenSessions) CreateSession(context.Context, string, string, cp.AgentLaunch, []string) (string, error) {
	return "", cmp.Or(b.err, errors.New("relay fora do ar"))
}

func (*brokenSessions) SendInput(context.Context, string, string, string) error {
	return errors.New("relay fora do ar")
}

type faultyHarness struct {
	harness
	db    *storetest.Faulty
	vault *faultyKV
	auto  *automation.Service
	// broken é o Relay, que recusa tudo.
	broken *brokenSessions
	gl     *httptest.Server
}

func newFaultyHarness(t *testing.T) faultyHarness {
	t.Helper()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	store := memstore.New()
	store.SSOIssuer = storetest.SSOIssuer
	db := storetest.NewFaulty(store)
	vault := &faultyKV{KV: secrets.NewMemory()}
	sec := secrets.NewStore(vault)
	glServer := httptest.NewServer(&fakeGitLabAPI{})
	t.Cleanup(glServer.Close)
	gl := gitlab.NewWithHTTP(glServer.Client())
	ghServer := httptest.NewServer(http.HandlerFunc(fakeGitHubAPI))
	t.Cleanup(ghServer.Close)
	registry := scm.Registry{gitlab.Provider(glServer.URL, gl), github.Provider(ghServer.URL, github.NewWithHTTP(ghServer.Client()))}
	services := testServices(cp.Config{AgentKeys: agenttoken.Keys{Current: testKey}, MaxPerUser: 50, SCM: registry}, db, liveStore{store: store}, sec)
	svc := services.Sandboxes
	accounts := connections.New(db, sec, registry, svc, log)
	vars := variables.New(db, sec, svc)
	services.Teams = teams.New(db, svc, accounts, vars)
	relay := &brokenSessions{}
	auto := automation.New(automation.Deps{
		Keys: agenttoken.Keys{Current: testKey}, Sandboxes: svc, Blueprints: services.Blueprints.Library, Store: db, Sessions: relay, Accounts: svc.Accounts(), SCM: registry, Log: log,
	})
	auto.PollInterval, auto.ReadyTimeout = time.Millisecond, time.Second
	authn := auth.NewDev("/api/auth/callback")
	servers, _ := testMCP(t, db, sec, svc)
	srv := New(Config{PublicURL: "/"}, services, authn, relay, log, Themes{}, AgentTools{Token: relayToken},
		&Integrations{Secrets: sec, Connections: accounts}, &VariableRoutes{Variables: vars}, &MCPServerRoutes{Servers: servers, Token: relayToken}, &AutomationRoutes{Automation: auto},
		&LoginRoutes{Logins: access.New(svc, db, sec), Secret: sec.LoginSecret},
		&NetworkRoutes{Network: testNetwork(db, svc, services.Blueprints.Library, log), Token: relayToken}, &ImageRoutes{Images: svc.Images().(*images.Service)},
		&ChatRoutes{Chat: chat.New(chat.Deps{
			Store: db, Vault: sec, Platform: svc, Live: liveStore{store: db}, Log: log, Now: time.Now,
			Providers: []chat.Provider{slack.New("http://127.0.0.1:1", chat.NewClient(nil))},
		})})
	ts := httptest.NewServer(handler(t, srv))
	t.Cleanup(ts.Close)
	h := faultyHarness{harness: harness{ts: ts, svc: svc, blueprints: services.Blueprints, memories: services.Memories, store: store, authn: authn}, db: db, vault: vault, auto: auto, broken: relay, gl: glServer}
	egressSync(t, h.harness, relayToken, `{"base":["pypi.org"],"identifies":true}`)
	return h
}

func TestBancoForaDoArRespondeErroSemVazarDetalhes(t *testing.T) {
	h := newFaultyHarness(t)
	c := h.login(t, ops)
	_, body := do(t, c, http.MethodPost, h.ts.URL+"/api/v1/sandboxes", `{"blueprint":"linux-claude"}`, csrf)
	var sb cp.Sandbox
	_ = json.Unmarshal([]byte(body), &sb)
	h.svc.Wait()
	_, body = do(t, c, http.MethodPost, h.ts.URL+"/api/v1/triggers", `{"repoUrl":"https://gitlab.com/g/p","blueprint":"linux-claude"}`, csrf)
	var trigger cp.Trigger
	_ = json.Unmarshal([]byte(body), &trigger)

	_, body = do(t, c, http.MethodPost, h.ts.URL+"/api/v1/memories", `{"title":"n","summary":"s","content":"c"}`, csrf)
	var note cp.Memory
	_ = json.Unmarshal([]byte(body), &note)
	_, body = do(t, c, http.MethodPost, h.ts.URL+"/api/v1/teams", `{"name":"Web"}`, csrf)
	var team cp.Team
	_ = json.Unmarshal([]byte(body), &team)
	opsUser, _ := h.store.UpsertUser(context.Background(), cp.User{Subject: ops.Subject, Email: ops.Email, Name: ops.Name, Role: ops.Role})
	members := "/api/v1/teams/" + team.ID + "/members"
	if status, body := do(t, c, http.MethodPost, h.ts.URL+members, `{"email":"ops@x.com","role":"member"}`, csrf); status != http.StatusCreated {
		t.Fatalf("membro: %d %s", status, body)
	}

	connect(t, h.harness, c, `{"provider":"gitlab","token":"bom"}`)
	_, body = do(t, c, http.MethodPost, h.ts.URL+"/api/v1/sandboxes", `{"blueprint":"linux-claude","repoUrl":"`+strings.Replace(h.gl.URL, "http:", "https:", 1)+`/g/p"}`, csrf)
	var withRepo cp.Sandbox
	_ = json.Unmarshal([]byte(body), &withRepo)
	h.svc.Wait()
	repoSandbox, other := withRepo.ID, connect(t, h.harness, c, `{"provider":"gitlab","token":"bom"}`)

	for _, rc := range []struct{ fail, method, path, body string }{
		{"ListBlueprints", "GET", "/api/v1/blueprints", ""},
		{"ListSandboxes", "GET", "/api/v1/sandboxes", ""},
		{"PageAudit", "GET", "/api/v1/audit", ""},
		{"ListBlueprints", "POST", "/api/v1/sandboxes/" + sb.ID + "/sessions", `{"name":"a"}`},
		{"ActiveTheme", "GET", "/api/theme.css", ""},
		{"ActiveTheme", "GET", "/api/branding", ""},
		{"ListThemes", "GET", "/api/v1/themes", ""},
		{"ListTriggers", "GET", "/api/v1/triggers", ""},
		{"PageTasks", "GET", "/api/v1/tasks", ""},
		{"SetTriggerUsers", "PATCH", "/api/v1/triggers/" + trigger.ID, `{"allowedUsers":["bia"]}`},
		{"SetTriggerInstructions", "PATCH", "/api/v1/triggers/" + trigger.ID, `{"instructions":"x"}`},
		{"ListMemories", "GET", "/api/v1/memories", ""},
		{"GetMemory", "GET", "/api/v1/memories/" + note.ID, ""},
		{"ListMemories", "POST", "/api/v1/memories", `{"title":"t","summary":"s","content":"c"}`},
		{"CreateMemory", "POST", "/api/v1/memories", `{"title":"t","summary":"s","content":"c"}`},
		{"MemoryEnabled", "GET", "/api/v1/memory-settings", ""},
		{"SetMemoryEnabled", "PUT", "/api/v1/memory-settings", `{"enabled":true}`},
		{"DeleteMemory", "DELETE", "/api/v1/memories/" + note.ID, ""},
		{"UpdateMemory", "PUT", "/api/v1/memories/" + note.ID, `{"title":"n","summary":"s","content":"c"}`},
		{"ListTriggers", "GET", "/api/v1/schedules", ""},
		{"SetSandboxTitle", "PATCH", "/api/v1/sandboxes/" + sb.ID, `{"title":"x"}`},
		{"ListTasks", "GET", "/api/v1/sandboxes/" + sb.ID + "?_expand=links,activity", ""},
		{"ListLinks", "GET", "/api/v1/sandboxes/" + sb.ID + "?_expand=links,activity", ""},
		{"TargetAudit", "GET", "/api/v1/sandboxes/" + sb.ID + "?_expand=links,activity", ""},
		{"Limits", "GET", "/api/v1/limits", ""},
		{"Limits", "POST", "/api/v1/sandboxes", `{"blueprint":"linux-claude"}`},
		{"SetLimits", "DELETE", "/api/v1/limits", ""},
		{"DataRetention", "GET", "/api/v1/retention", ""},
		{"CountExpired", "POST", "/api/v1/retention/preview", `{"auditDays":0,"taskDays":0,"usageDays":400}`},
		{"SetDataRetention", "PUT", "/api/v1/retention", `{"auditDays":0,"taskDays":0,"usageDays":400,"revision":0}`},
		{"PageAudit", "GET", "/api/v1/audit/export?format=csv", ""},
		{"DeleteTrigger", "DELETE", "/api/v1/triggers/" + trigger.ID, ""},
		{"LocalLogin", "GET", "/api/auth/options", ""},
		{"ListLoginProviders", "GET", "/api/auth/options", ""},
		{"LocalLogin", "GET", "/api/v1/access", ""},
		{"ListLoginProviders", "GET", "/api/v1/access/providers", ""},
		{"ListLoginProviders", "PUT", "/api/v1/access/providers/x", `{"name":"Empresa","kind":"oidc","issuerUrl":"https://idp.example.com","clientId":"c","allowed":["example.com"]}`},
		{"PutLoginProvider", "POST", "/api/v1/access/providers", `{"name":"Empresa","clientSecret":"s","kind":"oidc","issuerUrl":"https://idp.example.com","clientId":"c","allowed":["example.com"]}`},
		{"ListLoginProviders", "GET", "/api/v1/access/groups/idp-x", ""},
		{"Directory", "GET", "/api/v1/access/scim/sso", ""},
		{"ListLoginProviders", "GET", "/api/v1/access/people", ""},
		{"DeleteDirectoryToken", "DELETE", "/api/v1/access/scim/sso/tokens/x", ""},
		{"LoginGroups", "GET", "/api/v1/access/groups/sso", ""},
		{"PutLoginGroups", "PUT", "/api/v1/access/groups/sso", `{"claim":"groups","links":[]}`},
		{"SetLocalLogin", "PATCH", "/api/v1/access", `{"local":true}`},
		{"ListNetworkRules", "GET", "/api/v1/network/hosts", ""},
		{"PutNetworkRule", "POST", "/api/v1/network/hosts", `{"host":"api.example.com"}`},
		{"ListNetworkBlocks", "GET", "/api/v1/network/blocks", ""},
		{"NetworkIdentity", "GET", "/api/v1/network/identity", ""},
		{"NetworkRequests", "GET", "/api/v1/network/requests", ""},
		{"NetworkGrants", "GET", "/api/v1/network/grants", ""},
		{"ImageExceptions", "GET", "/api/v1/image-exceptions", ""},
		{"CreateImageException", "POST", "/api/v1/image-exceptions", `{"scope":"organization","kind":"vulnerability","vulnId":"CVE-2099-0001","package":"tmux","reason":"não é alcançável","days":30}`},
		{"RevokeImageException", "DELETE", "/api/v1/image-exceptions/exc-x", ""},
		{"ImageScans", "GET", "/api/v1/image-security", ""},
		{"ImageScans", "GET", "/api/v1/blueprints/linux-claude", ""},
		{"ImageScans", "GET", "/api/v1/blueprints/linux-claude/versions/0/findings", ""},
		{"ListTeams", "GET", "/api/v1/blueprints", ""},
		{"ListBlueprints", "POST", "/api/v1/image-security/signing-key/rotate", `{}`},
		{"CustomAgents", "GET", "/api/v1/agents", ""},
		{"ListConnections", "GET", "/api/v1/connections", ""},
		{"GetConnection", "GET", "/api/v1/connections/con-x/usage", ""},
		{"SetSandboxConnection", "PATCH", "/api/v1/sandboxes/" + repoSandbox, `{"connectionId":"` + other + `"}`},
		{"Organization", "GET", "/api/v1/organization", ""},
		{"SetOrganization", "PUT", "/api/v1/organization", `{"name":"Acme"}`},
		{"ListTeams", "GET", "/api/v1/teams", ""},
		{"CreateTeam", "POST", "/api/v1/teams", `{"name":"Dados"}`},
		{"GetTeam", "GET", "/api/v1/teams/" + team.ID, ""},
		{"UpdateTeam", "PUT", "/api/v1/teams/" + team.ID, `{"name":"Web"}`},
		{"DeleteTeam", "DELETE", "/api/v1/teams/" + team.ID, ""},
		{"ListMembers", "GET", members, ""},
		{"ListUsers", "POST", members, `{"email":"ops@x.com","role":"member"}`},
		{"AddMember", "POST", members, `{"email":"ops@x.com","role":"member"}`},
		{"ListMembers", "PUT", members + "/" + opsUser.ID, `{"role":"member"}`},
		{"SetMemberRole", "PUT", members + "/" + opsUser.ID, `{"role":"maintainer"}`},
		{"RemoveMember", "DELETE", members + "/" + opsUser.ID, ""},
	} {
		h.db.Fail(rc.fail)
		status, body := do(t, c, rc.method, h.ts.URL+rc.path, rc.body, csrf)
		if status != http.StatusInternalServerError || strings.Contains(body, "falha simulada") {
			t.Errorf("%s %s: %d %s", rc.method, rc.path, status, body)
		}
	}
	// O proxy de saída fica com a última lista que recebeu.
	h.db.Fail("ListNetworkRules")
	if status, allow := egressSync(t, h.harness, relayToken, `{"base":["pypi.org"]}`); status != http.StatusInternalServerError || allow != nil {
		t.Errorf("%s: %d %v", protocol.EgressPolicyPath, status, allow)
	}
	for _, method := range []string{"UpsertUser", "RenewWebLogin"} {
		h.db.Fail(method)
		if status, _ := do(t, c, http.MethodGet, h.ts.URL+"/api/auth/login", "", nil); status != http.StatusInternalServerError {
			t.Errorf("login com falha em %s: %d", method, status)
		}
	}
	h.db.Fail()
	if status, body := do(t, c, http.MethodPost, h.ts.URL+"/api/v1/sandboxes/"+sb.ID+"/sessions", `{"name":"a"}`, csrf); status != http.StatusBadGateway {
		t.Errorf("Relay fora do ar: %d %s", status, body)
	}
	h.broken.err = cp.ErrSandboxOutdated
	if status, body := do(t, c, http.MethodPost, h.ts.URL+"/api/v1/sandboxes/"+sb.ID+"/sessions", `{"name":"a"}`, csrf); status != http.StatusConflict || !strings.Contains(body, "crie uma sandbox nova") {
		t.Errorf("sandbox que não separa os agentes: %d %s", status, body)
	}
}

func TestCorpoInvalidoERecursoInexistente(t *testing.T) {
	h := newFaultyHarness(t)
	c := h.login(t, ops)
	for _, rc := range []struct {
		method, path, body string
		want               int
	}{
		{"POST", "/api/v1/triggers", `{`, 400},
		{"GET", "/api/v1/triggers/x/webhook", "", 404},
		{"PATCH", "/api/v1/triggers/x", `{`, 400},
		{"PATCH", "/api/v1/triggers/x", `{}`, 404},
		{"POST", "/api/v1/memories", `{`, 400},
		{"PUT", "/api/v1/memory-settings", `{`, 400},
		{"GET", "/api/v1/memories/mem-x", "", 404},
		{"DELETE", "/api/v1/memories/mem-x", "", 404},
		{"POST", "/api/v1/triggers", `{"repoUrl":"x"}`, 422},
		{"PUT", "/api/v1/secrets/A", `{`, 400},
		{"POST", "/api/v1/connections", `{`, 400},
		{"PATCH", "/api/v1/connections/x", `{`, 400},
		{"POST", "/api/v1/sandboxes/sbx-x/merge-requests", `{`, 400},
		{"POST", "/api/v1/sandboxes/sbx-x/merge-requests", `{"sourceBranch":"a","targetBranch":"b","title":"t"}`, 404},
		{"POST", "/api/v1/sandboxes/sbx-x/sessions", `{"name":"a"}`, 404},
		{"GET", "/api/v1/themes/thm-x/theme.css", "", 404},
		{"PATCH", "/api/v1/access", `{`, 400},
		{"PATCH", "/api/v1/access", `{}`, 422},
		{"POST", "/api/v1/access/providers", `{`, 400},
		{"POST", "/api/v1/access/people", `{`, 400},
		{"PUT", "/api/v1/access/people/x", `{`, 400},
		{"PUT", "/api/v1/me/password", `{`, 400},
		{"PUT", "/api/v1/access/providers/x", `{"name":"Empresa","kind":"oidc","issuerUrl":"https://idp.example.com","clientId":"c","allowed":["example.com"]}`, 404},
		{"POST", "/api/v1/network/hosts", `{`, 400},
	} {
		if status, body := do(t, c, rc.method, h.ts.URL+rc.path, rc.body, csrf); status != rc.want {
			t.Errorf("%s %s: %d, esperado %d: %s", rc.method, rc.path, status, rc.want, body)
		}
	}
}

func TestCofreForaDoAr(t *testing.T) {
	h := newFaultyHarness(t)
	c := h.login(t, ana)
	conn := connect(t, h.harness, c, `{"provider":"gitlab","token":"bom"}`)
	_, body := do(t, c, http.MethodPost, h.ts.URL+"/api/v1/sandboxes", `{"blueprint":"linux-claude","repoUrl":"`+strings.Replace(h.gl.URL, "http:", "https:", 1)+`/a/b"}`, csrf)
	var sb cp.Sandbox
	_ = json.Unmarshal([]byte(body), &sb)
	h.svc.Wait() // a criação ainda lê o cofre
	h.vault.down = true
	for _, rc := range []struct{ method, path, body string }{
		{"GET", "/api/v1/secrets", ""},
		{"PUT", "/api/v1/secrets/NPM_TOKEN", `{"value":"x"}`},
		{"POST", "/api/v1/connections", `{"provider":"gitlab","token":"bom","repositories":` + allRepos + `}`},
		{"PATCH", "/api/v1/connections/" + conn, `{"token":"bom"}`},
		{"DELETE", "/api/v1/connections/" + conn, ""},
		{"GET", "/api/v1/connections/" + conn + "/permissions", ""},
		{"POST", "/api/v1/sandboxes/" + sb.ID + "/merge-requests", `{"sourceBranch":"a","targetBranch":"b","title":"t"}`},
	} {
		if status, body := do(t, c, rc.method, h.ts.URL+rc.path, rc.body, csrf); status != http.StatusBadGateway {
			t.Errorf("%s %s: %d %s", rc.method, rc.path, status, body)
		}
	}
}

func TestWebhookComFalhas(t *testing.T) {
	h := newFaultyHarness(t)
	c := h.login(t, ana)
	connect(t, h.harness, c, `{"provider":"gitlab","token":"bom"}`)
	_, body := do(t, c, http.MethodPost, h.ts.URL+"/api/v1/triggers", `{"repoUrl":"`+strings.Replace(h.gl.URL, "http:", "https:", 1)+`/grupo/api","blueprint":"linux-claude"}`, csrf)
	var tr struct{ ID, Secret string }
	_ = json.Unmarshal([]byte(body), &tr)
	url := h.ts.URL + "/api/hooks/gitlab/" + tr.ID

	if status, _ := hook(t, url, tr.Secret, strings.Repeat("x", maxWebhookBody+1)); status != http.StatusRequestEntityTooLarge {
		t.Errorf("corpo grande demais: %d", status)
	}
	issue := `{"object_kind":"issue","user":{"username":"ana"},"project":{"path_with_namespace":"grupo/api"},"labels":[{"title":"agent"}],
		"object_attributes":{"iid":7,"title":"x","action":"open"}}`
	h.db.Fail("CreateTask")
	if status, _ := hook(t, url, tr.Secret, issue); status != http.StatusInternalServerError {
		t.Errorf("banco fora do ar: %d", status)
	}
	h.db.Fail()

	trigger, err := h.store.GetTrigger(context.Background(), tr.ID)
	if err != nil {
		t.Fatal(err)
	}
	task := cp.Task{ID: "t1", TriggerID: tr.ID, OwnerID: trigger.OwnerID, Project: "grupo/api", IssueIID: 7, Branch: "agent/issue-7", SandboxID: "sbx-x", State: cp.TaskRunning}
	if err := h.store.CreateTask(context.Background(), task); err != nil {
		t.Fatal(err)
	}
	note := `{"object_kind":"note","user":{"username":"ana"},"project":{"path_with_namespace":"grupo/api"},
		"object_attributes":{"note":"/agent continue","noteable_type":"MergeRequest"},"merge_request":{"iid":3,"source_branch":"agent/issue-7"}}`
	if status, body := hook(t, url, tr.Secret, note); status != http.StatusAccepted || !strings.Contains(body, "ok") {
		t.Errorf("a entrega segue em segundo plano: %d %s", status, body)
	}
}
