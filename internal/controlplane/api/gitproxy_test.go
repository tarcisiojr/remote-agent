package api

import (
	"context"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/secrets"
	"remote-agents/internal/protocol"
)

func runGit(t *testing.T, dir string, args ...string) (string, error) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1", "GIT_TERMINAL_PROMPT=0",
		"GIT_AUTHOR_NAME=a", "GIT_AUTHOR_EMAIL=a@x.com", "GIT_COMMITTER_NAME=a", "GIT_COMMITTER_EMAIL=a@x.com")
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func mustGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	if out, err := runGit(t, dir, args...); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

// gitServer é um servidor git de verdade, em que só "publico/lib" dispensa a
// credencial. Devolve também as credenciais que recebeu por repositório.
func gitServer(t *testing.T) (*httptest.Server, func() string) {
	t.Helper()
	path, err := exec.Command("git", "--exec-path").Output()
	if err != nil {
		t.Skip("git indisponível")
	}
	root := t.TempDir()
	for _, repo := range []string{"grupo/api", "grupo/outro", "publico/lib"} {
		bare := filepath.Join(root, repo+".git")
		mustGit(t, root, "init", "-q", "--bare", "-b", "main", bare)
		mustGit(t, bare, "config", "http.receivepack", "true")
		work := t.TempDir()
		mustGit(t, work, "init", "-q", "-b", "main")
		mustGit(t, work, "commit", "-q", "--allow-empty", "-m", "início")
		mustGit(t, work, "push", "-q", bare, "main")
	}
	backend := &cgi.Handler{
		Path: filepath.Join(strings.TrimSpace(string(path)), "git-http-backend"),
		Env:  []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1"},
	}
	var mu sync.Mutex
	var seen []string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, pass, ok := r.BasicAuth()
		mu.Lock()
		seen = append(seen, user+":"+pass+"@"+r.URL.Path)
		mu.Unlock()
		if r.Header.Get(protocol.SandboxHeader) != "" || r.Header.Get("Cookie") != "" {
			t.Error("cabeçalho interno chegou ao servidor git")
		}
		if !strings.HasPrefix(r.URL.Path, "/publico/") && (!ok || pass != "bom") {
			w.Header().Set("WWW-Authenticate", "Basic")
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		backend.ServeHTTP(w, r)
	}))
	t.Cleanup(ts.Close)
	return ts, func() string { mu.Lock(); defer mu.Unlock(); return strings.Join(seen, "\n") }
}

func TestGitDaSandboxUsaACredencialSoNoRepositorioDela(t *testing.T) {
	h := newFullHarness(t)
	h.login(t, ana)
	server, seen := gitServer(t)
	ctx := context.Background()
	users, err := h.store.UpsertUser(ctx, cp.User{Subject: ana.Subject, Email: ana.Email, Name: ana.Name, Role: ana.Role})
	if err != nil {
		t.Fatal(err)
	}
	connect := func(token string) {
		if err := h.secrets.SetCredential(ctx, secrets.GitLab, users.ID, cp.GitCredential{BaseURL: server.URL, Token: token}, "ana"); err != nil {
			t.Fatal(err)
		}
	}
	connect("bom")
	for id, sb := range map[string]cp.Sandbox{
		"sbx-git":      {RepoURL: server.URL + "/grupo/api.git", State: cp.StateProvisioning},
		"sbx-suspensa": {RepoURL: server.URL + "/grupo/api.git", State: cp.StateSuspended},
		"sbx-sem-repo": {State: cp.StateRunning},
	} {
		sb.ID, sb.OwnerID, sb.Blueprint = id, users.ID, "linux-claude"
		_ = h.store.CreateSandbox(ctx, sb, 0)
	}
	host := strings.TrimPrefix(server.URL, "http://")
	git := func(sandbox, dir string, args ...string) (string, error) {
		return runGit(t, dir, append([]string{
			"-c", "http.extraHeader=Authorization: Bearer " + relayToken,
			"-c", "http.extraHeader=" + protocol.SandboxHeader + ": " + sandbox,
			"-c", "http.extraHeader=Cookie: x=1",
		}, args...)...)
	}
	base := h.ts.URL + protocol.PlatformGitPath + host

	work := filepath.Join(t.TempDir(), "api")
	if out, err := git("sbx-git", ".", "clone", "-q", base+"/grupo/api", work); err != nil {
		t.Fatalf("clone: %s", out)
	}
	mustGit(t, work, "commit", "-q", "--allow-empty", "-m", "mudança")
	if out, err := git("sbx-git", work, "push", "-q", "origin", "HEAD:agent/x"); err != nil {
		t.Fatalf("push: %s", out)
	}
	if !strings.Contains(seen(), "oauth2:bom@/grupo/api/git-receive-pack") {
		t.Fatalf("o push deveria usar a credencial:\n%s", seen())
	}
	if out, err := git("sbx-git", work, "ls-remote", base+"/publico/lib.git"); err != nil {
		t.Fatalf("leitura pública: %s", out)
	}
	if !strings.Contains(seen(), ":@/publico/lib.git/info/refs") {
		t.Fatalf("a leitura de outro repositório deveria ser anônima:\n%s", seen())
	}

	for name, c := range map[string]struct {
		sandbox, want string
		args          []string
	}{
		"ler outro privado":   {"sbx-git", "só tem acesso ao repositório dela", []string{"ls-remote", base + "/grupo/outro"}},
		"publicar em outro":   {"sbx-git", "só publica no repositório dela", []string{"push", base + "/publico/lib.git", "HEAD:x"}},
		"outro servidor":      {"sbx-git", "servidor diferente", []string{"ls-remote", h.ts.URL + protocol.PlatformGitPath + "evil.com/grupo/api"}},
		"sandbox suspensa":    {"sbx-suspensa", "suspensa", []string{"ls-remote", base + "/grupo/api"}},
		"sem repositório":     {"sbx-sem-repo", "nenhuma conta", []string{"ls-remote", base + "/grupo/api"}},
		"sandbox inexistente": {"sbx-nada", "403", []string{"ls-remote", base + "/grupo/api"}},
	} {
		if out, err := git(c.sandbox, work, c.args...); err == nil || !strings.Contains(out, c.want) {
			t.Errorf("%s: %v %s", name, err, out)
		}
	}
	if strings.Contains(seen(), "bom@/grupo/outro") || strings.Contains(seen(), "bom@/publico") {
		t.Fatalf("a credencial foi a outro repositório:\n%s", seen())
	}
	if audit, _ := h.store.PageAudit(ctx, cp.PageQuery{Limit: 50}); len(audit) == 0 || audit[0].Action != "git.push" || audit[0].Target != "sbx-git" {
		t.Errorf("o push deveria ir para a auditoria: %+v", audit)
	}

	connect("revogado")
	if out, err := git("sbx-git", work, "fetch", "origin"); err == nil || !strings.Contains(out, "confira o token") {
		t.Errorf("token revogado: %s", out)
	}
	server.Close()
	if out, err := git("sbx-git", work, "fetch", "origin"); err == nil || !strings.Contains(out, "não respondeu") {
		t.Errorf("servidor fora do ar: %s", out)
	}
}

func TestRepasseDoGitRecusaOutrasRotas(t *testing.T) {
	access := cp.GitAccess{RepoURL: "https://gitlab.com/grupo/api.git", BaseURL: "https://gitlab.com"}
	for _, c := range []struct{ method, path string }{
		{"GET", "/api/v4/user"},
		{"GET", "/grupo/api/info/refs"},
		{"GET", "/grupo/api/info/refs?service=git-upload-archive"},
		{"POST", "/grupo/api/info/refs?service=git-upload-pack"},
		{"GET", "/grupo/api/git-upload-pack"},
		{"GET", "/grupo/../api/info/refs?service=git-upload-pack"},
		{"GET", "/grupo/%2e%2e/api/info/refs?service=git-upload-pack"},
		{"GET", "/grupo/api%3Fx=/info/refs?service=git-upload-pack"},
		{"GET", "//api/info/refs?service=git-upload-pack"},
		{"POST", "/grupo/api-outro/git-receive-pack"},
		{"POST", "/api/git-receive-pack"},
	} {
		r := httptest.NewRequest(c.method, "http://cp"+protocol.PlatformGitPath+"gitlab.com"+c.path, nil)
		if call, err := parseGitCall(r, access); err == nil {
			t.Errorf("%s %s deveria ser recusado: %+v", c.method, c.path, call)
		}
	}
	r := httptest.NewRequest("GET", "http://cp"+protocol.PlatformGitPath+"GitLab.com:443/Grupo/api/info/refs?service=git-upload-pack&x=1", nil)
	call, err := parseGitCall(r, access)
	if err != nil || !call.own || call.push || call.target.String() != "https://gitlab.com/Grupo/api/info/refs?service=git-upload-pack" {
		t.Fatalf("%+v %v", call, err)
	}
}

func TestAgenteAbreMergeRequest(t *testing.T) {
	h := newFullHarness(t)
	c := h.login(t, ana)
	if status, body := do(t, c, http.MethodPut, h.ts.URL+"/api/v1/integrations/gitlab", `{"token":"bom"}`, csrf); status != http.StatusOK {
		t.Fatalf("conectar: %d %s", status, body)
	}
	sb := newSandbox(t, h.harness, c)
	ctx := context.Background()
	_ = h.store.CreateSandbox(ctx, cp.Sandbox{ID: "sbx-mr", OwnerID: sb.OwnerID, Blueprint: "linux-claude", RepoURL: h.gl.URL + "/grupo/api.git", State: cp.StateRunning}, 0)

	args := map[string]any{"source_branch": "agent/x", "target_branch": "main", "title": "Corrige", "description": "Closes #1"}
	if out, failed := callTool(t, connectTools(t, h.ts.URL, "sbx-mr"), "open_merge_request", args); failed || !strings.Contains(out, "https://gitlab/mr/3") {
		t.Fatalf("abrir: %s", out)
	}
	if out, failed := callTool(t, connectTools(t, h.ts.URL, sb.ID), "open_merge_request", args); !failed || !strings.Contains(out, "não tem repositório") {
		t.Fatalf("sem repositório: %s", out)
	}
	if out, failed := callTool(t, connectTools(t, h.ts.URL, "sbx-nada"), "open_merge_request", args); !failed {
		t.Fatalf("sandbox inexistente: %s", out)
	}
	work := h.ts.URL + "/api/v1/sandboxes/sbx-mr?_expand=links,activity"
	if status, body := do(t, c, http.MethodGet, work, "", csrf); status != http.StatusOK || !strings.Contains(body, `"ref":"!3","title":"Corrige"`) {
		t.Fatalf("o MR aparece na sessão: %d %s", status, body)
	}
	if status, _ := do(t, c, http.MethodGet, h.ts.URL+"/api/v1/sandboxes/sbx-nada", "", csrf); status != http.StatusNotFound {
		t.Fatalf("sandbox inexistente: %d", status)
	}
	title := func(want string) {
		t.Helper()
		if sb, _ := h.store.GetSandbox(ctx, "sbx-mr"); sb.Title != want {
			t.Fatalf("título %q, esperado %q", sb.Title, want)
		}
	}
	tools := connectTools(t, h.ts.URL, "sbx-mr")
	if out, failed := callTool(t, tools, "set_title", map[string]any{"title": "Login  quebrado"}); failed {
		t.Fatalf("título do agente: %s", out)
	}
	title("Login quebrado")
	rename := func(body string) int {
		status, _ := do(t, c, http.MethodPatch, h.ts.URL+"/api/v1/sandboxes/sbx-mr", body, csrf)
		return status
	}
	if rename(`{`) != http.StatusBadRequest || rename(`{"title":"`+strings.Repeat("a", 81)+`"}`) != http.StatusUnprocessableEntity || rename(`{"title":"Meu"}`) != http.StatusOK {
		t.Fatal("renomear")
	}
	if out, failed := callTool(t, tools, "set_title", map[string]any{"title": "Outro"}); !failed || !strings.Contains(out, "já escolheu") {
		t.Fatalf("o título da pessoa fica: %s", out)
	}
	title("Meu")
	link := map[string]any{"url": "https://jira/PROJ-45", "kind": "issue", "title": "Login", "source": "Jira", "ref": "PROJ-45"}
	if out, failed := callTool(t, connectTools(t, h.ts.URL, "sbx-mr"), "add_link", link); failed {
		t.Fatalf("vínculo de outra ferramenta: %s", out)
	}
	link["url"] = "javascript:alert(1)"
	if out, failed := callTool(t, connectTools(t, h.ts.URL, "sbx-mr"), "add_link", link); !failed || !strings.Contains(out, "http") {
		t.Fatalf("endereço perigoso: %s", out)
	}
	if _, body := do(t, c, http.MethodGet, work, "", csrf); !strings.Contains(body, "PROJ-45") || strings.Contains(body, "javascript") {
		t.Fatalf("vínculos: %s", body)
	}
	if audit, _ := h.store.PageAudit(ctx, cp.PageQuery{Limit: 2}); len(audit) != 2 || audit[1].Action != "merge_request.create" {
		t.Fatalf("auditoria: %+v", audit)
	}
}
