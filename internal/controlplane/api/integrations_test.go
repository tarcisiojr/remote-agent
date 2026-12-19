package api

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"remote-agents/internal/agenttoken"
	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/auth"
	"remote-agents/internal/controlplane/gitlab"
	"remote-agents/internal/controlplane/memstore"
	"remote-agents/internal/controlplane/secrets"
)

// fakeGitLabAPI aceita o token "bom" e registra os MRs e comentários.
type fakeGitLabAPI struct {
	mu    sync.Mutex
	calls []string
}

func (f *fakeGitLabAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("PRIVATE-TOKEN") != "bom" {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	f.mu.Lock()
	f.calls = append(f.calls, r.Method+" "+r.URL.Path)
	f.mu.Unlock()
	switch {
	case r.URL.Path == "/api/v4/user":
		_ = json.NewEncoder(w).Encode(map[string]string{"username": "ana"})
	case strings.HasSuffix(r.URL.Path, "/merge_requests"):
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{"iid": 3, "web_url": "https://gitlab/mr/3"})
	default:
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{}`))
	}
}

// fakeSessionCmds simula o Relay para a automação.
type fakeSessionCmds struct {
	mu      sync.Mutex
	created []string
	inputs  []string
}

func (f *fakeSessionCmds) CreateSession(_ context.Context, sbx, name, _ string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.created = append(f.created, sbx+"/"+name)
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
	sbs, _ := l.store.ListSandboxes(ctx, "")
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
	gl       *httptest.Server
	sessions *fakeSessionCmds
	auto     *cp.Automation
}

func newFullHarness(t *testing.T) fullHarness {
	t.Helper()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	store := memstore.New()
	sec := secrets.NewStore(secrets.NewMemory())
	svc := cp.NewService(cp.Config{AgentKey: []byte(strings.Repeat("k", agenttoken.MinKeySize))}, store, nopProvider{},
		liveStore{store: store}, sec, []cp.Blueprint{{ID: "linux-claude", Name: "Linux", SessionInit: "claude", Source: cp.BlueprintBuiltin}}, log)
	glServer := httptest.NewServer(&fakeGitLabAPI{})
	t.Cleanup(glServer.Close)
	gl := gitlab.NewWithHTTP(glServer.Client())
	sessions := &fakeSessionCmds{}
	auto := cp.NewAutomation(svc, store, sessions, sec, gl, log)
	auto.PollInterval = 5 * time.Millisecond
	authn := auth.NewDev("/api/auth/callback")
	relay := &fakeRelay{}
	srv := New(Config{PublicURL: "/", AllowedOrigins: []string{"http://localhost:5173"}}, svc, store, authn, relay, log,
		&Integrations{Secrets: sec, GitLab: gl, DefaultGitLab: glServer.URL},
		&AutomationRoutes{Automation: auto, HookBaseURL: "https://agents.empresa"},
	)
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return fullHarness{harness: harness{ts: ts, svc: svc, store: store, relay: relay, authn: authn}, gl: glServer, sessions: sessions, auto: auto}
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
	if status != http.StatusBadRequest {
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

	status, body := do(t, c, http.MethodGet, h.ts.URL+"/api/v1/integrations/gitlab", "", nil)
	if status != 200 || !strings.Contains(body, `"configured":false`) {
		t.Fatalf("antes: %d %s", status, body)
	}
	status, _ = do(t, c, http.MethodPut, h.ts.URL+"/api/v1/integrations/gitlab", `{"token":"ruim"}`, csrf)
	if status != http.StatusBadRequest {
		t.Fatalf("token recusado: %d", status)
	}
	status, _ = do(t, c, http.MethodPut, h.ts.URL+"/api/v1/integrations/gitlab", `{"baseUrl":"ftp://x","token":"bom"}`, csrf)
	if status != http.StatusBadRequest {
		t.Fatalf("URL inválida: %d", status)
	}
	status, body = do(t, c, http.MethodPut, h.ts.URL+"/api/v1/integrations/gitlab", `{"token":"bom"}`, csrf)
	if status != 200 || !strings.Contains(body, `"username":"ana"`) || strings.Contains(body, "bom") {
		t.Fatalf("conectar: %d %s", status, body)
	}

	// Sandbox com repositório do mesmo GitLab → MR.
	repo := h.gl.URL + "/grupo/api.git"
	_, body = do(t, c, http.MethodPost, h.ts.URL+"/api/v1/sandboxes", `{"blueprint":"linux-claude"}`, csrf)
	var plain cp.Sandbox
	_ = json.Unmarshal([]byte(body), &plain)
	h.svc.Wait()
	status, _ = do(t, c, http.MethodPost, h.ts.URL+"/api/v1/sandboxes/"+plain.ID+"/merge-requests",
		`{"sourceBranch":"a","targetBranch":"main","title":"t"}`, csrf)
	if status != http.StatusBadRequest {
		t.Fatalf("sandbox sem repositório: %d", status)
	}

	sb := cp.Sandbox{ID: "sbx-mr", OwnerID: "", Blueprint: "linux-claude", RepoURL: repo, State: cp.StateRunning}
	me, _ := h.store.ListSandboxes(context.Background(), "")
	sb.OwnerID = me[0].OwnerID
	_ = h.store.CreateSandbox(context.Background(), sb)
	status, body = do(t, c, http.MethodPost, h.ts.URL+"/api/v1/sandboxes/sbx-mr/merge-requests",
		`{"sourceBranch":"agent/x","targetBranch":"main","title":"Corrige"}`, csrf)
	if status != http.StatusCreated || !strings.Contains(body, "https://gitlab/mr/3") {
		t.Fatalf("MR: %d %s", status, body)
	}
	status, _ = do(t, c, http.MethodPost, h.ts.URL+"/api/v1/sandboxes/sbx-mr/merge-requests", `{"title":"x"}`, csrf)
	if status != http.StatusBadRequest {
		t.Fatalf("MR sem branches: %d", status)
	}

	status, _ = do(t, c, http.MethodDelete, h.ts.URL+"/api/v1/integrations/gitlab", "", csrf)
	if status != http.StatusNoContent {
		t.Fatalf("desconectar: %d", status)
	}
	status, _ = do(t, c, http.MethodPost, h.ts.URL+"/api/v1/sandboxes/sbx-mr/merge-requests",
		`{"sourceBranch":"agent/x","targetBranch":"main","title":"Corrige"}`, csrf)
	if status != http.StatusPreconditionFailed {
		t.Fatalf("sem GitLab conectado: %d", status)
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
	_, _ = do(t, c, http.MethodPut, h.ts.URL+"/api/v1/integrations/gitlab", `{"token":"bom"}`, csrf)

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

	hookURL := h.ts.URL + "/api/hooks/gitlab/" + created.ID
	if s, _ := hook(t, hookURL, "errado", "{}"); s != http.StatusUnauthorized {
		t.Fatalf("segredo errado: %d", s)
	}
	if s, _ := hook(t, hookURL, created.Secret, "{"); s != http.StatusBadRequest {
		t.Fatalf("JSON inválido: %d", s)
	}
	if s, b := hook(t, hookURL, created.Secret, `{"object_kind":"push"}`); s != http.StatusAccepted || !strings.Contains(b, "ignorado") {
		t.Fatalf("evento ignorado: %d %s", s, b)
	}

	project := strings.TrimPrefix(strings.Replace(repo, "http://", "", 1), strings.TrimPrefix(h.gl.URL, "http://")+"/")
	project = strings.TrimSuffix(project, ".git")
	issue := `{"object_kind":"issue","project":{"path_with_namespace":"` + project + `"},
		"object_attributes":{"iid":11,"title":"Bug","description":"d","url":"u","action":"open"},"labels":[{"title":"agent"}]}`
	s, b := hook(t, hookURL, created.Secret, issue)
	if s != http.StatusAccepted || !strings.Contains(b, "tarefa iniciada") {
		t.Fatalf("issue: %d %s", s, b)
	}
	h.auto.Wait()
	h.svc.Wait()
	if s, b := hook(t, hookURL, created.Secret, issue); s != http.StatusAccepted || !strings.Contains(b, "já em andamento") {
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
	h.sessions.mu.Lock()
	inputs := append([]string{}, h.sessions.inputs...)
	h.sessions.mu.Unlock()
	if len(inputs) != 1 || !strings.HasSuffix(inputs[0], "issue-11:adicione testes") {
		t.Fatalf("instruções entregues: %v", inputs)
	}

	status, _ = do(t, c, http.MethodDelete, h.ts.URL+"/api/v1/triggers/"+created.ID, "", csrf)
	if status != http.StatusNoContent {
		t.Fatalf("apagar gatilho: %d", status)
	}
	status, _ = do(t, c, http.MethodPost, h.ts.URL+"/api/v1/triggers", `{"blueprint":"linux-claude"}`, csrf)
	if status != http.StatusBadRequest {
		t.Fatalf("gatilho inválido: %d", status)
	}
}
