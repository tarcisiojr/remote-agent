package api

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"remote-agents/internal/agenttoken"
	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/auth"
	"remote-agents/internal/controlplane/automation"
	"remote-agents/internal/controlplane/connections"
	"remote-agents/internal/controlplane/github"
	"remote-agents/internal/controlplane/gitlab"
	"remote-agents/internal/controlplane/mcpservers"
	"remote-agents/internal/controlplane/memstore"
	"remote-agents/internal/controlplane/scm"
	"remote-agents/internal/controlplane/secrets"
	"remote-agents/internal/controlplane/variables"
	"remote-agents/internal/controlplane/webeditor"
)

// fakeGitLabUsers são as pessoas de cada token que o GitLab simulado aceita.
var fakeGitLabUsers = map[string]string{"bom": "ana", "bom-pessoal": "ana-pessoal"}

const fakeBoard = `{"id":5,"name":"Sprint","lists":[{"label":{"name":"Fila"}}]}`

// fakeGitLabAPI registra os MRs e comentários, com o usuário do token.
type fakeGitLabAPI struct {
	mu     sync.Mutex
	calls  []string
	bodies []string // textos de MR e de comentário, também os do GitHub
}

// record guarda o corpo do pedido e o devolve para ser lido de novo.
func (f *fakeGitLabAPI) record(r *http.Request) {
	data, _ := io.ReadAll(r.Body)
	r.Body = io.NopCloser(bytes.NewReader(data))
	var body struct{ Body, Description string }
	_ = json.Unmarshal(data, &body)
	f.mu.Lock()
	defer f.mu.Unlock()
	if text := body.Body + body.Description; text != "" {
		f.bodies = append(f.bodies, text)
	}
}

func (f *fakeGitLabAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	username, ok := fakeGitLabUsers[strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")]
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	f.record(r)
	f.mu.Lock()
	f.calls = append(f.calls, username+" "+r.Method+" "+r.URL.EscapedPath())
	f.mu.Unlock()
	switch {
	case r.URL.Path == "/api/v4/user":
		_ = json.NewEncoder(w).Encode(map[string]string{"username": username})
	case r.URL.Path == "/api/v4/projects":
		_, _ = w.Write([]byte(`[{"path_with_namespace":"acme/api"},{"path_with_namespace":"outro/x"}]`))
	case strings.HasSuffix(r.URL.Path, "/boards"):
		_, _ = w.Write([]byte("[" + fakeBoard + "]"))
	case strings.HasSuffix(r.URL.Path, "/boards/5"):
		_, _ = w.Write([]byte(fakeBoard))
	case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/issues"):
		_, _ = w.Write([]byte(`[]`))
	case strings.HasSuffix(r.URL.Path, "/uploads"):
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"url":"/uploads/0123456789abcdef0123456789abcdef/print.png"}`))
	case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/merge_requests/9"):
		_, _ = w.Write([]byte(`{"iid":9,"title":"Muda a loja","state":"opened","web_url":"https://gitlab/mr/9","source_branch":"agent/x","source_project_id":1,"target_project_id":1}`))
	case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/merge_requests") && strings.HasPrefix(r.URL.Query().Get("source_branch"), cp.SplitBranches):
		_, _ = w.Write([]byte(`[]`))
	case r.Method == http.MethodGet && r.URL.Path == "/api/v4/projects/acme/dividida":
		_, _ = w.Write([]byte(`{"default_branch":"main"}`))
	case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/merge_requests"):
		_, _ = w.Write([]byte(`[{"iid":9,"title":"Muda a loja","web_url":"https://gitlab/mr/9","source_branch":"agent/x","source_project_id":1,"target_project_id":1}]`))
	case strings.HasSuffix(r.URL.Path, "/merge_requests"):
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{"iid": 3, "web_url": "https://gitlab/mr/3"})
	default:
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{}`))
	}
}

// fakeGitHubAPI imita um Enterprise Server que aceita só o token "gh-bom".
func fakeGitHubAPI(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != "Bearer gh-bom" {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	switch r.Method + " " + r.URL.Path {
	case "GET /api/v3/user":
		_ = json.NewEncoder(w).Encode(map[string]string{"login": "ana-gh"})
	case "GET /api/v3/repos/dono/api/issues/5":
		_, _ = w.Write([]byte(`{"title":"Bug","body":"Corrija o login","state":"open","user":{"login":"visitante"},"comments":1}`))
	case "GET /api/v3/repos/dono/api/issues/5/comments":
		_, _ = w.Write([]byte(`[{"user":{"login":"ana-gh"},"body":"Use o Postgres"}]`))
	case "POST /api/v3/repos/dono/api/issues/5/comments", "PATCH /api/v3/repos/dono/api/issues/5":
		_, _ = w.Write([]byte(`{}`))
	case "POST /api/graphql":
		body, _ := io.ReadAll(r.Body)
		if strings.Contains(string(body), "mutation") {
			_, _ = w.Write([]byte(`{"data":{}}`))
			return
		}
		_, _ = w.Write([]byte(`{"data":{"repository":{"issue":{"projectItems":{"nodes":[{"id":"i","project":{"id":"p","title":"Sprint","field":{"id":"f","options":[{"id":"o","name":"Em revisão"}]}}}]}}}}}`))
	case "POST /api/v3/repos/dono/api/issues", "POST /api/v3/repos/dono/api/pulls":
		w.WriteHeader(http.StatusUnprocessableEntity)
		_, _ = w.Write([]byte(`{"message":"Validation Failed"}`))
	case "GET /api/v3/repos/empresa/api":
		_, _ = w.Write([]byte(`{"default_branch":"main"}`))
	case "GET /api/v3/repos/empresa/api/pulls":
		_, _ = w.Write([]byte(`[]`))
	case "POST /api/v3/repos/empresa/api/pulls":
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{"number": 7, "html_url": "https://github/pull/7"})
	default:
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"message":"Not Found"}`))
	}
}

// fakeSessionCmds simula o Relay para a automação.
type fakeSessionCmds struct {
	mu       sync.Mutex
	created  []string
	inputs   []string
	trailers [][]string
}

func (f *fakeSessionCmds) CreateSession(_ context.Context, sbx, name string, _ cp.AgentLaunch, trailers []string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.created = append(f.created, sbx+"/"+name)
	f.trailers = append(f.trailers, trailers)
	return name, nil
}

func (f *fakeSessionCmds) SendInput(_ context.Context, sbx, session, text string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.inputs = append(f.inputs, sbx+"/"+session+":"+text)
	return nil
}

type liveStore struct{ store cp.Store }

func (l liveStore) List(ctx context.Context) ([]cp.LiveSandbox, error) {
	sbs, _ := l.store.ListSandboxes(ctx, cp.Everything)
	out := []cp.LiveSandbox{}
	for _, s := range sbs {
		if s.State == cp.StateRunning {
			out = append(out, cp.LiveSandbox{ID: s.ID})
		}
	}
	return out, nil
}

type fullHarness struct {
	harness
	rotations *scm.Rotations
	gl        *httptest.Server
	gh        *httptest.Server
	sessions  *fakeSessionCmds
	auto      *automation.Service
	secrets   *secrets.Store
	lab       *fakeGitLabAPI
	logs      *strings.Builder
	mcp       *mcpservers.Service
	mcpNet    *mcpNet
	webEditor *webeditor.Service
}

// connect conecta uma conta pela API, liberada para todos os repositórios se o
// corpo não disser quais, e devolve o id dela.
func connect(t *testing.T, h harness, c *http.Client, body string) string {
	t.Helper()
	if !strings.Contains(body, "repositories") {
		body = strings.TrimSuffix(body, "}") + `,"repositories":` + allRepos + "}"
	}
	status, got := do(t, c, http.MethodPost, h.ts.URL+"/api/v1/connections", body, csrf)
	var conn cp.Connection
	if err := json.Unmarshal([]byte(got), &conn); err != nil || status != http.StatusCreated {
		t.Fatalf("conectar: %d %s", status, got)
	}
	return conn.ID
}

// putAccount grava uma conta e o token direto no banco e no cofre.
func (h fullHarness) putAccount(t *testing.T, c cp.Connection, token string) {
	t.Helper()
	ctx := context.Background()
	if err := errors.Join(h.store.CreateConnection(ctx, c, 0), h.secrets.SetConnectionToken(ctx, c, token)); err != nil {
		t.Fatal(err)
	}
}

// exampleHost leva ao servidor de teste o que vai a git.example.com: só um endereço https
// passa pelas rotas.
type exampleHost struct{ *httptest.Server }

func (e exampleHost) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Host == "git.example.com" {
		r = r.Clone(r.Context())
		r.URL.Scheme, r.URL.Host = "http", strings.TrimPrefix(e.URL, "http://")
	}
	return e.Client().Transport.RoundTrip(r)
}

func newFullHarness(t *testing.T) fullHarness {
	t.Helper()
	logs := &strings.Builder{} // slog não escreve em paralelo
	log := slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	store := memstore.New()
	sec := secrets.NewStore(secrets.NewMemory())
	lab := &fakeGitLabAPI{}
	glServer := httptest.NewServer(lab)
	t.Cleanup(glServer.Close)
	gl := gitlab.NewWithHTTP(&http.Client{Transport: exampleHost{glServer}})
	ghServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lab.record(r)
		fakeGitHubAPI(w, r)
	}))
	t.Cleanup(ghServer.Close)
	registry := scm.Registry{gitlab.Provider(glServer.URL, gl), github.Provider(ghServer.URL, github.NewWithHTTP(ghServer.Client()))}
	services := testServices(cp.Config{AgentKeys: agenttoken.Keys{Current: testKey}, SCM: registry, Preview: true, WebEditorImage: "editor:1"}, store, liveStore{store: store}, sec)
	svc := services.Sandboxes
	sessions := &fakeSessionCmds{}
	auto := automation.New(automation.Deps{
		Keys: agenttoken.Keys{Current: testKey}, Sandboxes: svc, Blueprints: services.Blueprints.Library, Store: store, Sessions: sessions, Accounts: svc.Accounts(), SCM: registry, Log: log, Playbooks: services.Profiles,
	})
	auto.PollInterval = 5 * time.Millisecond
	authn := auth.NewDev("/api/auth/callback")
	relay := &fakeRelay{}
	rotations := scm.NewRotations()
	servers, reach := testMCP(t, store, sec, svc)
	srv := New(Config{PublicURL: "/", AllowedOrigins: []string{"http://localhost:5173"}, GitTransport: rotations.Transport(nil)}, services, authn, relay, log,
		&Integrations{Secrets: sec, Connections: connections.New(store, sec, registry, svc, log)},
		&AutomationRoutes{Automation: auto, HookBaseURL: "https://agents.empresa"},
		AgentTools{Token: relayToken}, &VariableRoutes{Variables: variables.New(store, sec, svc)},
		&MCPServerRoutes{Servers: servers, Token: relayToken},
	)
	ts := httptest.NewServer(handler(t, srv))
	t.Cleanup(ts.Close)
	return fullHarness{harness: harness{ts: ts, svc: svc, blueprints: services.Blueprints, memories: services.Memories, store: store, relay: relay, authn: authn}, gl: glServer, gh: ghServer, sessions: sessions, auto: auto, secrets: sec, lab: lab, logs: logs, rotations: rotations, mcp: servers, mcpNet: reach, webEditor: services.WebEditor}
}

func TestSegredosPelaAPI(t *testing.T) {
	h := newFullHarness(t)
	c := h.login(t, ana)
	status, _ := do(t, c, http.MethodPut, h.ts.URL+"/api/v1/secrets/NPM_TOKEN", `{"value":"segredo"}`, csrf)
	if status != http.StatusNoContent {
		t.Fatalf("put: %d", status)
	}
	status, body := do(t, c, http.MethodGet, h.ts.URL+"/api/v1/secrets", "", nil)
	if status != 200 || !strings.Contains(body, "NPM_TOKEN") || strings.Contains(body, "segredo") {
		t.Fatalf("a lista traz só os nomes, nunca os valores: %d %s", status, body)
	}
	status, _ = do(t, c, http.MethodPut, h.ts.URL+"/api/v1/secrets/AGENTD_TOKEN", `{"value":"x"}`, csrf)
	if status != http.StatusUnprocessableEntity {
		t.Fatalf("nome reservado: %d", status)
	}
	status, _ = do(t, c, http.MethodDelete, h.ts.URL+"/api/v1/secrets/NPM_TOKEN", "", csrf)
	if status != http.StatusNoContent {
		t.Fatalf("delete: %d", status)
	}
	status, _ = do(t, c, http.MethodDelete, h.ts.URL+"/api/v1/secrets/NPM_TOKEN", "", csrf)
	if status != http.StatusNotFound {
		t.Fatalf("delete de novo: %d", status)
	}
}

func TestConexaoComGitLabEMR(t *testing.T) {
	h := newFullHarness(t)
	c := h.login(t, ana)

	id := connect(t, h.harness, c, `{"provider":"gitlab","token":"bom"}`)

	// Sandbox com repositório do mesmo GitLab → MR.
	repo := h.gl.URL + "/grupo/api.git"
	_, body := do(t, c, http.MethodPost, h.ts.URL+"/api/v1/sandboxes", `{"blueprint":"linux-claude"}`, csrf)
	var plain cp.Sandbox
	_ = json.Unmarshal([]byte(body), &plain)
	h.svc.Wait()
	status, _ := do(t, c, http.MethodPost, h.ts.URL+"/api/v1/sandboxes/"+plain.ID+"/merge-requests",
		`{"sourceBranch":"a","targetBranch":"main","title":"t"}`, csrf)
	if status != http.StatusUnprocessableEntity {
		t.Fatalf("sandbox sem repositório: %d", status)
	}

	sb := cp.Sandbox{ID: "sbx-mr", OwnerID: "", Blueprint: "linux-claude", RepoURL: repo, State: cp.StateRunning}
	me, _ := h.store.ListSandboxes(context.Background(), cp.Everything)
	sb.OwnerID = me[0].OwnerID
	_ = h.store.CreateSandbox(context.Background(), sb, cp.Quota{})
	status, body = do(t, c, http.MethodPost, h.ts.URL+"/api/v1/sandboxes/sbx-mr/merge-requests",
		`{"sourceBranch":"agent/x","targetBranch":"main","title":"Corrige"}`, csrf)
	if status != http.StatusCreated || !strings.Contains(body, "https://gitlab/mr/3") {
		t.Fatalf("MR: %d %s", status, body)
	}
	status, _ = do(t, c, http.MethodPost, h.ts.URL+"/api/v1/sandboxes/sbx-mr/merge-requests", `{"title":"x"}`, csrf)
	if status != http.StatusUnprocessableEntity {
		t.Fatalf("MR sem branches: %d", status)
	}

	status, _ = do(t, c, http.MethodDelete, h.ts.URL+"/api/v1/connections/"+id, "", csrf)
	if status != http.StatusOK {
		t.Fatalf("desconectar: %d", status)
	}
	status, _ = do(t, c, http.MethodPost, h.ts.URL+"/api/v1/sandboxes/sbx-mr/merge-requests",
		`{"sourceBranch":"agent/x","targetBranch":"main","title":"Corrige"}`, csrf)
	if status != http.StatusPreconditionFailed {
		t.Fatalf("sem GitLab conectado: %d", status)
	}
}

func TestConexaoComGitHubEPR(t *testing.T) {
	h := newFullHarness(t)
	c := h.login(t, ana)
	ctx := context.Background()
	// As duas contas ficam conectadas ao mesmo tempo.
	connect(t, h.harness, c, `{"provider":"gitlab","token":"bom"}`)
	conn := h.ts.URL + "/api/v1/connections/" + connect(t, h.harness, c, `{"provider":"github","token":"gh-bom"}`)

	_, body := do(t, c, http.MethodGet, h.ts.URL+"/api/v1/me", "", nil)
	var me struct{ ID string }
	_ = json.Unmarshal([]byte(body), &me)
	for id, repo := range map[string]string{
		"sbx-gh": h.gh.URL + "/empresa/api.git", "sbx-gl": h.gl.URL + "/grupo/api.git", "sbx-404": h.gh.URL + "/empresa/outro",
		"sbx-sem-projeto": h.gh.URL + "/sozinho", "sbx-sem-uso": h.gh.URL + "/empresa/api", "sbx-outro": "https://bitbucket.org/a/b",
	} {
		_ = h.store.CreateSandbox(ctx, cp.Sandbox{ID: id, OwnerID: me.ID, Blueprint: "linux-claude", RepoURL: repo, State: cp.StateRunning}, cp.Quota{})
	}
	const pr = `{"sourceBranch":"agent/x","targetBranch":"main","title":"Corrige"}`
	open := func(id string) (int, string) {
		return do(t, c, http.MethodPost, h.ts.URL+"/api/v1/sandboxes/"+id+"/merge-requests", pr, csrf)
	}
	for id, want := range map[string]struct {
		status int
		body   string
	}{
		"sbx-gh":          {http.StatusCreated, "https://github/pull/7"},
		"sbx-gl":          {http.StatusCreated, "https://gitlab/mr/3"},
		"sbx-404":         {http.StatusBadGateway, "github_error"},
		"sbx-sem-projeto": {http.StatusUnprocessableEntity, "sem grupo/projeto"},
		"sbx-outro":       {http.StatusPreconditionFailed, "bitbucket.org"},
	} {
		if status, body := open(id); status != want.status || !strings.Contains(body, want.body) {
			t.Errorf("%s: %d %s", id, status, body)
		}
	}

	if status, _ := do(t, c, http.MethodDelete, conn, "", csrf); status != http.StatusOK {
		t.Fatalf("desconectar: %d", status)
	}
	// Com só o GitLab conectado, o PR não pode sair com a credencial dele.
	// A sandbox que já usou a conta pede outra; a que nunca usou, para conectar.
	for id, code := range map[string]string{"sbx-gh": "connection_gone", "sbx-404": "connection_gone", "sbx-sem-uso": "github_not_connected"} {
		if status, body := open(id); status != http.StatusPreconditionFailed || !strings.Contains(body, code) {
			t.Fatalf("%s sem GitHub conectado: %d %s", id, status, body)
		}
	}

	audit, _ := h.store.PageAudit(ctx, cp.PageQuery{Limit: 50})
	actions := map[string]bool{}
	for _, e := range audit {
		actions[e.Action] = true
		if strings.Contains(e.Target+e.Detail, "gh-bom") {
			t.Fatalf("o token vazou na auditoria: %+v", e)
		}
	}
	for _, want := range []string{"connection.create", "connection.delete", "pull_request.create", "merge_request.create"} {
		if !actions[want] {
			t.Errorf("faltou %s na auditoria: %v", want, actions)
		}
	}
}

func hook(t *testing.T, url, secret, body string) (int, string) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, url, strings.NewReader(body))
	req.Header.Set("X-Gitlab-Token", secret)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(data)
}

func TestGatilhoEWebhookDePontaAPonta(t *testing.T) {
	h := newFullHarness(t)
	c := h.login(t, ana)
	connect(t, h.harness, c, `{"provider":"gitlab","token":"bom"}`)

	repo := h.gl.URL + "/grupo/api.git"
	status, body := do(t, c, http.MethodPost, h.ts.URL+"/api/v1/triggers",
		`{"repoUrl":"`+strings.Replace(repo, "http://", "https://", 1)+`","blueprint":"linux-claude"}`, csrf)
	if status != http.StatusCreated {
		t.Fatalf("criar gatilho: %d %s", status, body)
	}
	var created struct {
		ID         string `json:"id"`
		Secret     string `json:"secret"`
		WebhookURL string `json:"webhookUrl"`
	}
	_ = json.Unmarshal([]byte(body), &created)
	if created.Secret == "" || created.WebhookURL != "https://agents.empresa/api/hooks/gitlab/"+created.ID {
		t.Fatalf("gatilho criado: %+v", created)
	}
	_, list := do(t, c, http.MethodGet, h.ts.URL+"/api/v1/triggers", "", nil)
	if strings.Contains(list, created.Secret) {
		t.Fatal("o segredo não pode aparecer de novo na listagem")
	}
	webhookURL := h.ts.URL + "/api/v1/triggers/" + created.ID + "/webhook"
	if s, b := do(t, c, http.MethodGet, webhookURL, "", nil); s != http.StatusOK || !strings.Contains(b, created.Secret) {
		t.Fatalf("o dono deveria rever o segredo: %d", s)
	}
	if s, b := do(t, http.DefaultClient, http.MethodGet, webhookURL, "", nil); s != http.StatusUnauthorized || strings.Contains(b, created.Secret) {
		t.Fatalf("segredo sem login: %d", s)
	}

	hookURL := h.ts.URL + "/api/hooks/gitlab/" + created.ID
	for _, secret := range []string{"", "errado"} {
		if s, _ := hook(t, hookURL, secret, "{}"); s != http.StatusUnauthorized {
			t.Fatalf("segredo %q: %d", secret, s)
		}
	}
	if s, _ := hook(t, hookURL, created.Secret, "{"); s != http.StatusBadRequest {
		t.Fatalf("JSON inválido: %d", s)
	}
	if s, b := hook(t, hookURL, created.Secret, `{"object_kind":"push"}`); s != http.StatusAccepted || !strings.Contains(b, "ignorado") {
		t.Fatalf("evento ignorado: %d %s", s, b)
	}

	project := strings.TrimPrefix(strings.Replace(repo, "http://", "", 1), strings.TrimPrefix(h.gl.URL, "http://")+"/")
	project = strings.TrimSuffix(project, ".git")
	issue := `{"object_kind":"issue","user":{"username":"ana"},"project":{"path_with_namespace":"` + project + `"},
		"object_attributes":{"iid":11,"title":"Bug","description":"d","url":"u","action":"open"},"labels":[{"title":"agent"}]}`
	s, b := hook(t, hookURL, created.Secret, issue)
	if s != http.StatusAccepted || !strings.Contains(b, "tarefa iniciada") {
		t.Fatalf("issue: %d %s", s, b)
	}
	h.auto.Wait()
	h.svc.Wait()
	if s, b := hook(t, hookURL, created.Secret, issue); s != http.StatusAccepted || !strings.Contains(b, "já tem uma tarefa") {
		t.Fatalf("issue repetida: %d %s", s, b)
	}
	noLabel := strings.Replace(issue, `"agent"`, `"bug"`, 1)
	if _, b := hook(t, hookURL, created.Secret, noLabel); !strings.Contains(b, "ignorado") {
		t.Fatalf("issue sem a label: %s", b)
	}

	_, tasks := do(t, c, http.MethodGet, h.ts.URL+"/api/v1/tasks", "", nil)
	if !strings.Contains(tasks, `"state":"running"`) || !strings.Contains(tasks, "agent/issue-11") {
		t.Fatalf("tarefas: %s", tasks)
	}

	note := `{"object_kind":"note","project":{"path_with_namespace":"` + project + `"},"user":{"username":"ana"},
		"object_attributes":{"note":"/agent adicione testes","noteable_type":"MergeRequest"},
		"merge_request":{"iid":3,"source_branch":"agent/issue-11"}}`
	if s, b := hook(t, hookURL, created.Secret, note); s != http.StatusAccepted || !strings.Contains(b, "ok") {
		t.Fatalf("nota: %d %s", s, b)
	}
	intruder := strings.Replace(note, `"username":"ana"`, `"username":"intruso"`, 1)
	if _, b := hook(t, hookURL, created.Secret, intruder); !strings.Contains(b, "não autorizado") {
		t.Fatalf("autor não autorizado: %s", b)
	}
	h.auto.Wait()
	h.sessions.mu.Lock()
	inputs := append([]string{}, h.sessions.inputs...)
	h.sessions.mu.Unlock()
	if len(inputs) != 1 || !strings.Contains(inputs[0], "adicione testes") {
		t.Fatalf("instruções entregues: %v", inputs)
	}

	listen := h.ts.URL + "/api/v1/triggers/" + created.ID
	if s, b := do(t, c, http.MethodPatch, listen, `{"listen":"mention","mention":"@agente"}`, csrf); s != http.StatusOK || !strings.Contains(b, `"mention":"@agente"`) {
		t.Fatalf("o que aciona: %d %s", s, b)
	}
	if s, _ := do(t, c, http.MethodPatch, listen, `{"listen":"x"}`, csrf); s != http.StatusUnprocessableEntity {
		t.Fatalf("opção desconhecida: %d", s)
	}
	if _, b := hook(t, hookURL, created.Secret, note); !strings.Contains(b, "não começa com @agente") {
		t.Fatalf("sem a marca: %s", b)
	}

	status, _ = do(t, c, http.MethodDelete, h.ts.URL+"/api/v1/triggers/"+created.ID, "", csrf)
	if status != http.StatusNoContent {
		t.Fatalf("apagar gatilho: %d", status)
	}
	status, _ = do(t, c, http.MethodPost, h.ts.URL+"/api/v1/triggers", `{"blueprint":"linux-claude"}`, csrf)
	if status != http.StatusUnprocessableEntity {
		t.Fatalf("gatilho inválido: %d", status)
	}
}

func TestWebhookDoGitHubDePontaAPonta(t *testing.T) {
	h := newFullHarness(t)
	c := h.login(t, ana)
	conn := connect(t, h.harness, c, `{"provider":"github","token":"gh-bom"}`)
	_, body := do(t, c, http.MethodPost, h.ts.URL+"/api/v1/triggers", `{"repoUrl":"`+strings.Replace(h.gh.URL, "http:", "https:", 1)+`/dono/api","blueprint":"linux-claude"}`, csrf)
	var tr struct{ ID, OwnerID, Provider, Secret, WebhookURL string }
	_ = json.Unmarshal([]byte(body), &tr)
	if tr.Provider != "github" || tr.WebhookURL != "https://agents.empresa/api/hooks/github/"+tr.ID {
		t.Fatalf("gatilho: %s", body)
	}
	send := func(event, body, secret string) (int, string) {
		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write([]byte(body))
		req, _ := http.NewRequest(http.MethodPost, h.ts.URL+"/api/hooks/github/"+tr.ID, strings.NewReader(body))
		req.Header.Set("X-GitHub-Event", event)
		req.Header.Set("Content-Type", "application/json")
		if strings.HasPrefix(body, "payload=") {
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		req.Header.Set("X-Hub-Signature-256", "sha256="+hex.EncodeToString(mac.Sum(nil)))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		data, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(data)
	}
	issue := func(project, label, sender string) string {
		return `{"action":"labeled","repository":{"full_name":"` + project + `"},"sender":{"login":"` + sender + `"},"label":{"name":"` + label + `"},"issue":{"number":5,"title":"Bug"}}`
	}
	review := func(project, fork string) string {
		return `{"action":"created","repository":{"full_name":"` + project + `"},"pull_request":{"number":8,"head":{"ref":"agent/issue-5","repo":{"full_name":"` + fork + `"}}},
			"comment":{"body":"/agent corrija","path":"a.go","line":2,"user":{"login":"ana-gh"}}}`
	}
	closePR := func(project, branch, sender string, merged bool) string {
		return fmt.Sprintf(`{"action":"closed","repository":{"full_name":%[1]q},"sender":{"login":%[3]q},"pull_request":{"number":8,"merged":%[4]t,"head":{"ref":%[2]q,"repo":{"full_name":"dono/api"}}}}`,
			project, branch, sender, merged)
	}
	for _, s := range []struct {
		name, event, body string
		status            int
		want              string
	}{
		{"ping", "ping", `{}`, 202, "ignorado"},
		{"corpo inválido", "issues", `payload=x`, 400, "invalid_request"},
		{"formulário torto", "issues", `payload=%zz`, 400, "invalid_request"},
		{"formulário", "issues", "payload=" + url.QueryEscape(issue("dono/api", "agent", "visitante")), 202, "não autorizado"},
		{"grande demais", "issues", strings.Repeat("x", maxWebhookBody+1), 413, "too_large"},
		{"outra label", "issues", issue("dono/api", "bug", "ana-gh"), 202, "ignorado"},
		{"outro repositório", "issues", issue("dono/outro", "agent", "ana-gh"), 202, "ignorado"},
		{"label de visitante", "issues", issue("dono/api", "agent", "visitante"), 202, "não autorizado"},
		{"label do dono", "issues", issue("dono/api", "Agent", "ana-gh"), 202, "tarefa iniciada"},
		{"revisão em fork", "pull_request_review_comment", review("dono/api", "visitante/api"), 202, "ignorado"},
		{"revisão em outro", "pull_request_review_comment", review("dono/outro", "dono/outro"), 202, "ignorado"},
		{"revisão do dono", "pull_request_review_comment", review("dono/api", "dono/api"), 202, "ok"},
		{"merge de outro branch", "pull_request", closePR("dono/api", "x", "ana-gh", true), 202, "ignorado"},
		{"merge em outro repositório", "pull_request", closePR("dono/outro", "agent/issue-5", "ana-gh", true), 202, "ignorado"},
		{"recusa de visitante", "pull_request", closePR("dono/api", "agent/issue-5", "visitante", false), 202, "não pode acionar"},
		{"merge", "pull_request", closePR("dono/api", "agent/issue-5", "bia", true), 202, "tarefa concluída"},
	} {
		status, got := send(s.event, s.body, tr.Secret)
		if status != s.status || !strings.Contains(got, s.want) {
			t.Errorf("%s: %d %s", s.name, status, got)
		}
		h.auto.Wait()
		h.svc.Wait()
	}
	tasks, _ := h.store.ListTasks(context.Background(), tr.OwnerID)
	tools := connectTools(t, h.ts.URL, tasks[0].SandboxID)
	if out, failed := callTool(t, tools, "comment_issue", map[string]any{"text": "Feito"}); failed || !strings.Contains(out, "issue") {
		t.Errorf("comentar: %s", out)
	}
	if out, failed := callTool(t, tools, "get_ticket", map[string]any{}); failed || !strings.Contains(out, `\"authorInstructs\":false`) ||
		!strings.Contains(out, `\"author\":\"ana-gh\",\"body\":\"Use o Postgres\",\"instructs\":true`) || !strings.Contains(out, "Corrija o login") {
		t.Errorf("ler a issue: %s", out)
	}
	if out, failed := callTool(t, tools, "ask_human", map[string]any{"question": "Pode mudar a API?", "options": []string{"Sim"}}); failed || !strings.Contains(out, "issue") {
		t.Errorf("perguntar na issue: %s", out)
	}
	if out, failed := callTool(t, tools, "request_secret", map[string]any{"name": "STRIPE_KEY", "reason": "Testes de pagamento"}); failed || !strings.Contains(out, "issue") {
		t.Errorf("pedir variável na issue: %s", out)
	}
	h.svc.UseEnv(&envSink{})
	if err := h.secrets.SetEnv(context.Background(), tr.OwnerID, "JA_TEM", "segredo"); err != nil {
		t.Fatal(err)
	}
	if out, failed := callTool(t, tools, "request_secret", map[string]any{"name": "JA_TEM", "reason": "Deploy"}); failed || !strings.Contains(out, "pedida") || strings.Contains(out, "segredo") {
		t.Errorf("a tarefa não a recebe sem o dono liberar: %s", out)
	}
	task, err := h.store.FindTaskByIssue(context.Background(), tr.ID, 5)
	if err == nil {
		err = h.store.ReleaseVariable(context.Background(), task.SandboxID, "JA_TEM", true)
	}
	if err != nil {
		t.Fatal(err)
	}
	if out, failed := callTool(t, tools, "request_secret", map[string]any{"name": "JA_TEM", "reason": "Deploy"}); failed || !strings.Contains(out, "entregue") || strings.Contains(out, "segredo") {
		t.Errorf("variável que já existia: %s", out)
	}
	if out, failed := callTool(t, tools, "update_issue", map[string]any{"state": "closed"}); failed {
		t.Errorf("fechar: %s", out)
	}
	if out, failed := callTool(t, tools, "move_issue", map[string]any{"column": "em revisão"}); failed || !strings.Contains(out, "Sprint") {
		t.Errorf("mover: %s", out)
	}
	if out, failed := callTool(t, tools, "move_issue", map[string]any{"column": "Feito"}); !failed || !strings.Contains(out, "as colunas são: Em revisão") {
		t.Errorf("coluna que não existe: %s", out)
	}
	status, perms := do(t, c, http.MethodGet, h.ts.URL+"/api/v1/connections/"+conn+"/permissions", "", nil)
	if status != http.StatusOK || !strings.Contains(perms, `"kind":"fine-grained"`) ||
		!strings.Contains(perms, `{"key":"issues","state":"granted","detail":"Leitura e escrita em dono/api."}`) ||
		!strings.Contains(perms, `{"key":"contents","state":"missing","detail":"Falta leitura e escrita em dono/api."}`) {
		t.Errorf("permissões: %d %s", status, perms)
	}
	for name, args := range map[string]map[string]any{"comment_issue": {"text": ""}, "update_issue": {"state": "x"}, "move_issue": {"column": " "}} {
		if out, failed := callTool(t, tools, name, args); !failed || !strings.Contains(out, "entrada inválida") {
			t.Errorf("%s: %s", name, out)
		}
	}
	if out, failed := callTool(t, tools, "read_ci_failure", map[string]any{}); !failed || !strings.Contains(out, "não há falha do CI") {
		t.Errorf("sem falha do CI: %s", out)
	}
	if _, err := h.store.PutFix(context.Background(), cp.ChangeFix{ID: "fix-1", TaskID: tasks[0].ID, IID: 8, Branch: tasks[0].Branch, State: cp.FixStopped, Attempts: 2, FixData: cp.FixData{Detail: "a mesma falha voltou"}}); err != nil {
		t.Fatal(err)
	}
	if status, list := do(t, c, http.MethodGet, h.ts.URL+"/api/v1/tasks", "", nil); status != http.StatusOK ||
		!strings.Contains(list, `"fix":{"attempts":2,"detail":"a mesma falha voltou","jobs":[],"limit":2,"number":8,"state":"stopped"`) {
		t.Errorf("tarefa com o CI: %d %s", status, list)
	}
	path := h.ts.URL + "/api/v1/triggers/" + tr.ID
	if status, out := do(t, c, http.MethodPatch, path, `{"fix":{"attempts":3}}`, map[string]string{"X-Requested-With": "remote-agents"}); status != http.StatusOK || !strings.Contains(out, `"fix":{"attempts":3}`) {
		t.Errorf("ligar a correção: %d %s", status, out)
	}
	if status, out := do(t, c, http.MethodPatch, path, `{"fixOff":true}`, map[string]string{"X-Requested-With": "remote-agents"}); status != http.StatusOK || !strings.Contains(out, `"fix":null`) {
		t.Errorf("desligar a correção: %d %s", status, out)
	}
	if status, _ := send("ping", `{}`, "errado"); status != http.StatusUnauthorized {
		t.Errorf("assinatura errada: %d", status)
	}
	if len(h.sessions.inputs) != 1 || !strings.Contains(h.sessions.inputs[0], "no PR #8, sobre a.go:2: corrija") {
		t.Fatalf("instruções: %v", h.sessions.inputs)
	}
}

// envSink aceita as variáveis entregues às sandboxes ligadas.
type envSink struct{}

func (envSink) SetEnv(context.Context, string, string, string) error { return nil }
func (envSink) RefreshEnv(context.Context, string) error             { return cp.ErrVariablesOutdated }
func (envSink) UnsetEnv(context.Context, string, string) error       { return nil }
func (envSink) NoteSession(context.Context, string, string, string, string) error {
	return nil
}

// O token de quem pergunta não é testado nos repositórios dos gatilhos dos
// colegas: aqueles agem com a conta de quem os criou.
func TestPermissoesSoDosProprios(t *testing.T) {
	h := newFullHarness(t)
	ctx := context.Background()
	c := h.login(t, ana)
	_, body := do(t, c, http.MethodGet, h.ts.URL+"/api/v1/me", "", nil)
	var me struct{ ID string }
	_ = json.Unmarshal([]byte(body), &me)
	other, _ := h.store.UpsertUser(ctx, cp.User{Subject: "colega", Email: "colega@x.com", Name: "Colega", Role: cp.RoleDev})
	steps := []error{
		h.store.CreateTeam(ctx, cp.Team{ID: "web", Name: "Web", Policy: cp.Unrestricted}),
		h.store.AddMember(ctx, "web", me.ID, cp.TeamMember), h.store.AddMember(ctx, "web", other.ID, cp.TeamMember),
		h.store.CreateTrigger(ctx, cp.Trigger{ID: "trg-colega", Provider: scm.GitHub, OwnerID: other.ID, TeamID: "web", RepoURL: h.gh.URL + "/dono/api"}),
	}
	if err := errors.Join(steps...); err != nil {
		t.Fatal(err)
	}
	h.putAccount(t, cp.Connection{ID: "con-gh", OwnerID: me.ID, Provider: scm.GitHub, Name: "GitHub", BaseURL: h.gh.URL, Username: "ana-gh", Repositories: cp.AllRepos}, "gh-bom")
	url := h.ts.URL + "/api/v1/connections/con-gh/permissions"
	if status, perms := do(t, c, http.MethodGet, url, "", nil); status != http.StatusOK || strings.Contains(perms, "dono/api") {
		t.Errorf("só com o gatilho do colega: %d %s", status, perms)
	}
	if err := h.store.CreateTrigger(ctx, cp.Trigger{ID: "trg-meu", Provider: scm.GitHub, OwnerID: me.ID, RepoURL: h.gh.URL + "/dono/api"}); err != nil {
		t.Fatal(err)
	}
	if status, perms := do(t, c, http.MethodGet, url, "", nil); status != http.StatusOK || !strings.Contains(perms, "dono/api") {
		t.Errorf("com um próprio: %d %s", status, perms)
	}
}
