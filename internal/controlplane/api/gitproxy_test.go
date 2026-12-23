package api

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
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
	"remote-agents/internal/controlplane/authorship"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/scm"
	"remote-agents/internal/controlplane/storetest"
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
// credencial. Devolve também as credenciais que recebeu por repositório. Como o
// GitLab, diz pela API o branch padrão de cada um; com o arquivo "api-fora" na
// pasta deles, a API falha.
func gitServer(t *testing.T) (ts *httptest.Server, seenBy func() string, root string) {
	t.Helper()
	path, err := exec.Command("git", "--exec-path").Output()
	if err != nil {
		t.Skip("git indisponível")
	}
	root = t.TempDir()
	for _, repo := range []string{"grupo/api", "grupo/outro", "publico/lib"} {
		bare := filepath.Join(root, repo+".git")
		mustGit(t, root, "init", "-q", "--bare", "-b", "main", bare)
		mustGit(t, bare, "config", "http.receivepack", "true")
		mustGit(t, bare, "config", "receive.advertisePushOptions", "true")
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
	ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, pass, ok := r.BasicAuth()
		mu.Lock()
		seen = append(seen, user+":"+pass+"@"+r.URL.Path)
		mu.Unlock()
		if r.Header.Get(protocol.SandboxHeader) != "" || r.Header.Get("Cookie") != "" {
			t.Error("cabeçalho interno chegou ao servidor git")
		}
		if !strings.HasPrefix(r.URL.Path, "/publico/") && (!ok || pass != "bom") && r.Header.Get("Authorization") != "Bearer bom" {
			w.Header().Set("WWW-Authenticate", "Basic")
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if project, ok := strings.CutPrefix(r.URL.Path, "/api/v4/projects/"); ok {
			answerProject(w, r, root, project)
			return
		}
		if len(r.TransferEncoding) > 0 { // o CGI do Go não aceita o corpo em pedaços
			data, _ := io.ReadAll(r.Body)
			r.Body, r.ContentLength, r.TransferEncoding = io.NopCloser(bytes.NewReader(data)), int64(len(data)), nil
		}
		backend.ServeHTTP(w, r)
	}))
	t.Cleanup(ts.Close)
	return ts, func() string { mu.Lock(); defer mu.Unlock(); return strings.Join(seen, "\n") }, root
}

// answerProject é o que a API do GitLab diz de um repositório: o branch padrão é
// o de verdade, e o vazio não tem nenhum.
func answerProject(w http.ResponseWriter, r *http.Request, root, project string) {
	if _, err := os.Stat(filepath.Join(root, "api-fora")); err == nil {
		http.Error(w, `{"message":"fora do ar"}`, http.StatusBadGateway)
		return
	}
	dir := filepath.Join(root, project+".git")
	head, err := exec.CommandContext(r.Context(), "git", "-C", dir, "symbolic-ref", "--short", "HEAD").Output()
	refs, _ := exec.CommandContext(r.Context(), "git", "-C", dir, "for-each-ref").Output()
	switch {
	case err != nil:
		http.NotFound(w, r)
	case len(refs) == 0:
		_, _ = io.WriteString(w, `{"default_branch":null,"empty_repo":true}`)
	default:
		_, _ = fmt.Fprintf(w, `{"default_branch":%q}`, strings.TrimSpace(string(head)))
	}
}

func TestGitDaSandboxUsaACredencialSoNoRepositorioDela(t *testing.T) {
	h := newFullHarness(t)
	h.login(t, ana)
	server, seen, _ := gitServer(t)
	ctx := context.Background()
	openPush(t, h.store)
	users, err := h.store.UpsertUser(ctx, cp.User{Subject: ana.Subject, Email: ana.Email, Name: ana.Name, Role: ana.Role})
	if err != nil {
		t.Fatal(err)
	}
	account := cp.Connection{ID: "con-1", OwnerID: users.ID, Provider: scm.GitLab, Name: "GitLab", BaseURL: server.URL, Username: "ana", Repositories: cp.AllRepos}
	h.putAccount(t, account, "bom")
	for id, sb := range map[string]cp.Sandbox{
		"sbx-git":      {RepoURL: server.URL + "/grupo/api.git", State: cp.StateProvisioning},
		"sbx-suspensa": {RepoURL: server.URL + "/grupo/api.git", State: cp.StateSuspended},
		"sbx-sem-repo": {State: cp.StateRunning},
		"sbx-teste":    {RepoURL: server.URL + "/grupo/api.git", State: cp.StateRunning, Pool: "test:run-1"},
	} {
		sb.ID, sb.OwnerID, sb.Blueprint = id, users.ID, "linux-claude"
		_ = h.store.CreateSandbox(ctx, sb, cp.Quota{})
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
	if out, err := git("sbx-teste", work, "ls-remote", base+"/grupo/api"); err != nil {
		t.Fatalf("a sandbox de teste lê o repositório: %s", out)
	}
	if !strings.Contains(seen(), "oauth2:bom@/grupo/api.git/git-receive-pack") {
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
		"teste publicando":    {"sbx-teste", "só lê o repositório", []string{"push", base + "/grupo/api", "HEAD:agent/y"}},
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

	// A auditoria diz o branch, os commits e a sessão, também num push grande,
	// que o git divide e testa antes de enviar.
	last := func() string {
		audit, _ := h.store.PageAudit(ctx, cp.PageQuery{Limit: 1})
		return audit[0].Detail
	}
	head := func(rev string) string {
		out, _ := runGit(t, work, "rev-parse", rev)
		return strings.TrimSpace(out)
	}
	if want := account.BaseURL + "/grupo/api.git agent/x nenhum.." + head("HEAD") + " origem=pessoa sessão não informada"; last() != want {
		t.Errorf("push sem sessão: %q, esperado %q", last(), want)
	}
	_ = h.store.PutSessionMark(ctx, cp.SessionMark{SandboxID: "sbx-git", Session: "s1", Mark: authorship.Mark{Agent: "Claude Code", Mode: authorship.Autonomous, TaskID: "tsk-1"}})
	big := make([]byte, 3<<20)
	_, _ = rand.Read(big)
	if err := os.WriteFile(filepath.Join(work, "grande"), big, 0o600); err != nil {
		t.Fatal(err)
	}
	mustGit(t, work, "add", "-A")
	mustGit(t, work, "commit", "-qm", "grande")
	before, _ := h.store.PageAudit(ctx, cp.PageQuery{Limit: 50})
	if out, err := git("sbx-git", work, "-c", "http.extraHeader="+protocol.SessionHeader+": s1", "push", "-q", "origin", "HEAD:agent/x"); err != nil {
		t.Fatalf("push grande: %s", out)
	}
	if want := " agent/x " + head("HEAD~1") + ".." + head("HEAD") + " origem=pessoa sessão=s1 modo=autonomous agente=Claude Code"; !strings.HasSuffix(last(), want) {
		t.Errorf("push da tarefa: %q, esperado %q", last(), want)
	}
	if after, _ := h.store.PageAudit(ctx, cp.PageQuery{Limit: 50}); len(after) != len(before)+1 {
		t.Errorf("um push, um registro: %d", len(after)-len(before))
	}

	// As opções do push: a pessoa pode usar todas, e ficam registradas. Numa
	// tarefa só passa a lista, porque o GitLab abre um MR com elas.
	withOptions := func(sandbox, branch string) (string, error) {
		return git(sandbox, work, "push", "-o", "merge_request.create", "-o", "merge_request.title=Texto livre", "origin", "HEAD:"+branch)
	}
	if out, err := withOptions("sbx-git", "agent/opcao"); err != nil || !strings.Contains(last(), "opções: \"merge_request.create\", \"merge_request.title\" origem=pessoa") {
		t.Errorf("da pessoa: %v %s\n%s", err, out, last())
	}
	if err := h.store.CreateTask(ctx, cp.Task{ID: "tsk-git", OwnerID: users.ID, SandboxID: "sbx-git", State: cp.TaskRunning}); err != nil {
		t.Fatal(err)
	}
	if out, err := withOptions("sbx-git", "agent/recusado"); err == nil || !strings.Contains(out, "remote rejected") || !strings.Contains(out, `"merge_request.create"`) || !strings.Contains(out, "open_merge_request") || strings.Contains(out, "Texto livre") {
		t.Errorf("da tarefa: %v %s", err, out)
	}
	if !strings.HasSuffix(last(), "opções: \"merge_request.create\", \"merge_request.title\" recusado origem=tarefa tarefa=tsk-git sessão não informada") {
		t.Errorf("a recusa é registrada: %s", last())
	}
	if out, _ := git("sbx-git", work, "ls-remote", "origin", "agent/recusado"); strings.Contains(out, "agent/recusado") {
		t.Errorf("o branch chegou ao servidor: %s", out)
	}
	for _, option := range []string{".merge_request.create", "merge_request .create", "mr .merge_when_pipeline_succeeds", "..mr\t.target=main", "ci.variable=A=b", "desconhecida"} {
		if out, err := git("sbx-git", work, "push", "-o", "ci.skip", "-o", option, "origin", "HEAD:agent/recusado"); err == nil || !strings.Contains(out, "não aceita a opção") || !strings.Contains(last(), " recusado origem=tarefa") {
			t.Errorf("%q: %v %s", option, err, out)
		}
	}
	if out, err := git("sbx-git", work, "push", "-q", "-o", "ci.skip", "origin", "HEAD:agent/outra-opcao"); err != nil || !strings.Contains(last(), `opções: "ci.skip" origem=tarefa`) {
		t.Errorf("a permitida segue: %v %s", err, out)
	}
	if err := h.store.UpdateTask(ctx, "tsk-git", "sbx-outra", "", cp.TaskDone, ""); err != nil {
		t.Fatal(err)
	}

	// Retirado o repositório, o próximo fetch e o push param, com o motivo, e o
	// trabalho segue no disco. Recolocado, voltam na mesma sandbox.
	mustGit(t, work, "commit", "-q", "--allow-empty", "-m", "depois")
	if err := cptest.SetOrganizationRepos(ctx, h.store, cp.RepoRule{Only: []string{host + "/outro"}}); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"fetch", "origin"}, {"push", "origin", "HEAD:agent/x"}, {"ls-remote", base + "/publico/lib.git"}} {
		if out, err := git("sbx-git", work, args...); err == nil || !strings.Contains(out, "a organização não deixa os agentes trabalharem em "+host+"/grupo/api") {
			t.Errorf("%v depois da retirada: %v %s", args, err, out)
		}
	}
	if sb, err := h.store.GetSandbox(ctx, "sbx-git"); err != nil || sb.State != cp.StateProvisioning {
		t.Errorf("a retirada mexeu na sandbox: %+v %v", sb, err)
	}
	// Com o da sandbox na lista e o outro fora, nem a leitura anônima passa. A
	// lista da conta não entra: ela não é usada.
	anonymous := func(from string) {
		t.Helper()
		before := strings.Count(seen(), "/publico/lib.git")
		if out, err := git("sbx-git", work, "ls-remote", base+"/publico/lib.git"); err == nil || !strings.Contains(out, from+" não deixa os agentes trabalharem em "+host+"/publico/lib") {
			t.Errorf("leitura fora da lista, %s: %v %s", from, err, out)
		}
		if strings.Count(seen(), "/publico/lib.git") != before {
			t.Errorf("%s: o pedido chegou ao servidor", from)
		}
	}
	group := cp.RepoRule{Only: []string{host + "/grupo"}}
	if err := cptest.SetOrganizationRepos(ctx, h.store, group); err != nil {
		t.Fatal(err)
	}
	anonymous("a organização")
	if out, err := git("sbx-git", work, "ls-remote", base+"/grupo/api"); err != nil {
		t.Errorf("o da sandbox segue liberado: %s", out)
	}
	if err := errors.Join(
		cptest.SetOrganizationRepos(ctx, h.store, cp.AllRepos),
		h.store.CreateTeam(ctx, cp.Team{ID: "web", Name: "Web"}),
		h.store.AddMember(ctx, "web", users.ID, cp.TeamMember),
		cptest.SetTeamRepos(ctx, h.store, "web", group),
		h.store.CreateSandbox(ctx, cp.Sandbox{ID: "sbx-time", OwnerID: users.ID, TeamID: "web", Blueprint: "linux-claude", RepoURL: server.URL + "/grupo/api.git", State: cp.StateRunning}, cp.Quota{}),
	); err != nil {
		t.Fatal(err)
	}
	if out, err := git("sbx-time", work, "ls-remote", base+"/publico/lib.git"); err == nil || !strings.Contains(out, "o time não deixa") {
		t.Errorf("fora da lista do time: %v %s", err, out)
	}
	closed := account
	closed.Repositories = group
	stored, err := h.store.GetConnection(ctx, account.ID)
	if err := errors.Join(err, h.store.UpdateConnection(ctx, stored, closed)); err != nil {
		t.Fatal(err)
	}
	if out, err := git("sbx-git", work, "ls-remote", base+"/publico/lib.git"); err != nil {
		t.Errorf("a lista da conta não vale para a leitura anônima: %s", out)
	}
	if out, err := git("sbx-git", work, "push", "-q", "origin", "HEAD:agent/x"); err != nil {
		t.Errorf("push depois de recolocar: %s", out)
	}

	if err := h.secrets.SetConnectionToken(ctx, account, "revogado"); err != nil {
		t.Fatal(err)
	}
	if out, err := git("sbx-git", work, "fetch", "origin"); err == nil || !strings.Contains(out, "confira o token") {
		t.Errorf("token revogado: %s", out)
	}
	server.Close()
	if out, err := git("sbx-git", work, "fetch", "origin"); err == nil || !strings.Contains(out, "não respondeu") {
		t.Errorf("servidor fora do ar: %s", out)
	}
}

// O corpo que não se reconhece segue inteiro, e a auditoria diz que não o leu.
// Na sandbox de uma tarefa ele não segue: poderia ter as opções que abrem um MR.
func TestPushQueNaoSeLe(t *testing.T) {
	h := newFullHarness(t)
	openPush(t, h.store)
	db := storetest.NewFaulty(h.store)
	srv := &Server{svc: cp.NewService(cp.Config{}, db, nil, nil, nil, nil, cptest.QuietLog())}
	ctx := context.Background()
	for _, id := range []string{"sbx-nada", "sbx-tarefa"} {
		_ = h.store.CreateSandbox(ctx, cp.Sandbox{ID: id, State: cp.StateRunning}, cp.Quota{})
	}
	_ = h.store.CreateTrigger(ctx, cp.Trigger{ID: "trg-1"})
	_ = h.store.CreateTask(ctx, cp.Task{ID: "tsk-1", TriggerID: "trg-1", SandboxID: "sbx-tarefa", State: cp.TaskRunning})
	var account cp.Connection
	push := func(sandbox, sent string) (answer *httptest.ResponseRecorder, body, detail string) {
		t.Helper()
		r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(sent))
		r.Header.Set(protocol.SessionHeader, "s1")
		if refusal := srv.checkPush(r, cp.GitAccess{SandboxID: sandbox, RepoURL: "https://gitlab.com/a/b", Connection: account}); refusal != nil {
			answer = httptest.NewRecorder()
			refusal(answer)
		}
		data, err := io.ReadAll(r.Body)
		if err != nil || r.Body.Close() != nil {
			t.Error(err)
		}
		audit, _ := h.store.PageAudit(context.Background(), cp.PageQuery{Limit: 1})
		return answer, string(data), audit[0].Detail
	}
	const junk = "isto não é um push"
	const unread = "https://gitlab.com/a/b (não foi possível ler todo o pedido)"
	if answer, body, detail := push("sbx-nada", junk); answer != nil || body != junk || detail != unread+" origem=pessoa sessão=s1 sem registro" {
		t.Errorf("%v %q %q", answer, body, detail)
	}
	if answer, _, detail := push("sbx-tarefa", junk); answer == nil || answer.Code != http.StatusForbidden || detail != unread+" recusado origem=tarefa tarefa=tsk-1 sessão=s1 sem registro" {
		t.Errorf("%v %q", answer, detail)
	}
	// Cortado, o push pode ter as opções no que não se leu.
	first := strings.Repeat("a", 40) + " " + strings.Repeat("b", 40) + " refs/heads/"
	line := func(s string) string { return fmt.Sprintf("%04x%s", len(s)+4, s) }
	long := line(first+"main\x00 report-status") + strings.Repeat(line(first+"x"), 1000)
	if answer, _, _ := push("sbx-nada", long); answer != nil {
		t.Errorf("da pessoa, segue: %v", answer)
	}
	// Com a conta do time, também na sandbox da pessoa: o MR aberto por uma opção
	// sairia como o robô, sem dizer quem pediu.
	account = cp.Connection{ID: "con-bot", Name: "Robô", TeamID: "web"}
	options := line(first+"main\x00 report-status push-options") + "0000" + line("merge_request.create") + "0000"
	for sent, want := range map[string]string{junk: "com a conta do time, a plataforma precisa ler", options: "com a conta do time, o push não aceita a opção"} {
		if answer, _, detail := push("sbx-nada", sent); answer == nil || !strings.Contains(answer.Body.String(), want) || !strings.HasSuffix(detail, " conta=Robô (con-bot) do time web") || !strings.Contains(detail, "recusado") {
			t.Errorf("robô: %v %q", answer, detail)
		}
	}
	if answer, _, detail := push("sbx-nada", line(first+"main\x00 report-status")+"0000"); answer != nil || !strings.HasSuffix(detail, "do time web") {
		t.Errorf("sem opção, segue e fica registrado: %v %q", answer, detail)
	}
	account = cp.Connection{}
	if answer, _, _ := push("sbx-nada", options); answer != nil {
		t.Errorf("com a conta da pessoa, a opção segue: %v", answer)
	}
	// Apagar o gatilho leva a tarefa, mas a sandbox continua sendo dela.
	if err := h.store.DeleteTrigger(ctx, "trg-1"); err != nil {
		t.Fatal(err)
	}
	if answer, _, detail := push("sbx-tarefa", long); answer == nil || !strings.Contains(answer.Body.String(), "envie menos branches") || !strings.Contains(detail, "(lista cortada: o push tem mais do que se registra) recusado origem=tarefa tarefa=tsk-1") {
		t.Errorf("cortado: %v %.200q", answer, detail)
	}
	db.Fail("GetSandbox") // sem saber a origem, vale a regra mais restrita
	if answer, _, detail := push("sbx-nada", junk); answer == nil || !strings.Contains(detail, "recusado origem=desconhecida") {
		t.Errorf("%v %q", answer, detail)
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
	if err != nil || !call.own || call.push || call.target.String() != "https://gitlab.com/Grupo/api.git/info/refs?service=git-upload-pack" {
		t.Fatalf("%+v %v", call, err)
	}
}

func TestAgenteAbreMergeRequest(t *testing.T) {
	h := newFullHarness(t)
	c := h.login(t, ana)
	connect(t, h.harness, c, `{"provider":"gitlab","token":"bom"}`)
	sb := newSandbox(t, h.harness, c)
	ctx := context.Background()
	_ = h.store.CreateSandbox(ctx, cp.Sandbox{ID: "sbx-mr", OwnerID: sb.OwnerID, Blueprint: "linux-claude", RepoURL: h.gl.URL + "/grupo/api.git", State: cp.StateRunning}, cp.Quota{})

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

// O membro não tem como conferir o token do robô: a mensagem diz quem tem.
func TestTokenDoTimeRecusadoDizQuemResolve(t *testing.T) {
	for want, c := range map[string]cp.Connection{
		"confira o token em Configurações": {},
		"avise quem cuida do time":         {TeamID: "web"},
		"repita o comando":                 {Auth: cp.AuthOAuth},
		"avise quem cuida do time\n":       {TeamID: "web", Auth: cp.AuthInstallation},
	} {
		resp := &http.Response{StatusCode: http.StatusUnauthorized, Header: http.Header{}, Body: http.NoBody}
		if err := explainUnauthorized(resp, true, c); err != nil {
			t.Fatal(err)
		}
		if body, _ := io.ReadAll(resp.Body); resp.StatusCode != http.StatusForbidden || !strings.Contains(string(body), want) {
			t.Errorf("%q: %d %s", want, resp.StatusCode, body)
		}
	}
}

// O git das sandboxes troca o acesso recusado pelo novo no meio do clone, e diz
// por que a conta parou se não houver outro.
func TestGitComOAcessoTrocadoNoCaminho(t *testing.T) {
	h := newFullHarness(t)
	h.login(t, ana)
	server, seen, _ := gitServer(t)
	ctx := context.Background()
	owner, err := h.store.UpsertUser(ctx, cp.User{Subject: ana.Subject, Email: ana.Email, Name: ana.Name, Role: ana.Role})
	if err != nil {
		t.Fatal(err)
	}
	account := cp.Connection{ID: "con-1", OwnerID: owner.ID, Provider: scm.GitLab, Name: "GitLab", BaseURL: server.URL, Username: "ana", Repositories: cp.AllRepos}
	h.putAccount(t, account, "velho")
	if err := h.store.CreateSandbox(ctx, cp.Sandbox{ID: "sbx-git", OwnerID: owner.ID, Blueprint: "linux-claude", RepoURL: server.URL + "/grupo/api.git", State: cp.StateRunning}, cp.Quota{}); err != nil {
		t.Fatal(err)
	}
	clone := func() (string, error) {
		return runGit(t, t.TempDir(), "-c", "http.extraHeader=Authorization: Bearer "+relayToken, "-c", "http.extraHeader="+protocol.SandboxHeader+": sbx-git",
			"clone", h.ts.URL+protocol.PlatformGitPath+strings.TrimPrefix(server.URL, "http://")+"/grupo/api")
	}
	answer := func(next string, stopped error) {
		h.rotations.Use(func(_ context.Context, token string) (string, error) {
			if token != "velho" {
				t.Errorf("perguntou por %q", token)
			}
			return next, stopped
		})
	}
	answer("bom", nil)
	if out, err := clone(); err == nil || !strings.Contains(out, "403") {
		// O POST do git leva um corpo que não se relê: o clone para, e quem o fez repete.
		t.Errorf("clone inteiro com o acesso velho: %v %s", err, out)
	}
	if !strings.Contains(seen(), "oauth2:velho@/grupo/api.git/info/refs") || !strings.Contains(seen(), "oauth2:bom@/grupo/api.git/info/refs") {
		t.Errorf("a leitura devia seguir com o novo:\n%s", seen())
	}
	answer("", cp.ReconnectNeeded(cp.Connection{Provider: scm.GitLab, BaseURL: server.URL, Reconnect: cp.ReconnectRefused}))
	if out, err := clone(); err == nil || !strings.Contains(out, "conectada de novo") {
		t.Errorf("a conta que parou: %v %s", err, out)
	}
}
