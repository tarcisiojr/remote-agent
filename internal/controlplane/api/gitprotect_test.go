package api

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/gitpush"
	"remote-agents/internal/controlplane/scm"
	"remote-agents/internal/controlplane/storetest"
	"remote-agents/internal/protocol"
)

// setGit troca a regra de push da organização.
func setGit(t *testing.T, db cp.Store, rules cp.GitRules) {
	t.Helper()
	org, err := db.Organization(context.Background())
	org.Policy.Git = rules
	if err := errors.Join(err, db.SetOrganization(context.Background(), org)); err != nil {
		t.Fatal(err)
	}
}

// openPush deixa publicar em qualquer branch, como numa instalação que já era
// usada antes da regra.
func openPush(t *testing.T, db cp.Store) {
	t.Helper()
	off := cp.LevelOff
	setGit(t, db, cp.GitRules{ProtectDefault: &off})
}

// O git de verdade contra o proxy: o que chega ao branch protegido, por qualquer
// caminho, é recusado inteiro, e o resto passa.
func TestBranchProtegidoComGitDeVerdade(t *testing.T) {
	h := newFullHarness(t)
	h.login(t, ana)
	server, seen, root := gitServer(t)
	ctx := context.Background()
	user, err := h.store.UpsertUser(ctx, cp.User{Subject: ana.Subject, Email: ana.Email, Name: ana.Name, Role: ana.Role})
	if err != nil {
		t.Fatal(err)
	}
	h.putAccount(t, cp.Connection{ID: "con-1", OwnerID: user.ID, Provider: scm.GitLab, Name: "GitLab", BaseURL: server.URL, Username: "ana", Repositories: cp.AllRepos}, "bom")
	bare := func(repo string) string { return filepath.Join(root, repo+".git") }
	mustGit(t, bare("grupo/outro"), "branch", "-m", "main", "feature/x")
	mustGit(t, root, "init", "-q", "--bare", "-b", "main", bare("grupo/vazio"))
	mustGit(t, bare("grupo/vazio"), "config", "http.receivepack", "true")
	for id, sb := range map[string]cp.Sandbox{
		"sbx-api": {RepoURL: "/grupo/api.git"}, "sbx-outro": {RepoURL: "/grupo/outro.git"}, "sbx-vazio": {RepoURL: "/grupo/vazio.git"},
		"sbx-tarefa": {RepoURL: "/grupo/api.git", OriginTask: "tsk-1"},
	} {
		sb.ID, sb.OwnerID, sb.RepoURL, sb.State = id, user.ID, server.URL+sb.RepoURL, cp.StateRunning
		if err := h.store.CreateSandbox(ctx, sb, cp.Quota{}); err != nil {
			t.Fatal(err)
		}
	}
	git := func(sandbox, dir string, args ...string) (string, error) {
		return runGit(t, dir, append([]string{"-c", "http.extraHeader=Authorization: Bearer " + relayToken, "-c", "http.extraHeader=" + protocol.SandboxHeader + ": " + sandbox}, args...)...)
	}
	base := h.ts.URL + protocol.PlatformGitPath + strings.TrimPrefix(server.URL, "http://")
	clone := func(sandbox, repo string) string {
		t.Helper()
		work := filepath.Join(t.TempDir(), "w")
		if out, err := git(sandbox, ".", "clone", "-q", base+"/"+repo, work); err != nil {
			t.Fatalf("clone: %s", out)
		}
		mustGit(t, work, "commit", "-q", "--allow-empty", "-m", "mudança")
		return work
	}
	refs := func(repo string) string {
		out, _ := runGit(t, bare(repo), "for-each-ref", "--format=%(refname) %(objectname)")
		return out
	}
	api, other := clone("sbx-api", "grupo/api"), clone("sbx-outro", "grupo/outro")
	mustGit(t, bare("grupo/api"), "branch", "velho")
	mustGit(t, bare("grupo/api"), "branch", "release/1.0")

	protect := func(l cp.Level, names ...string) cp.GitRules {
		return cp.GitRules{ProtectDefault: &l, Protected: names}
	}
	expect := func(name, sandbox, dir, repo, refused string, args ...string) {
		t.Helper()
		before := refs(repo)
		out, err := git(sandbox, dir, append([]string{"push"}, args...)...)
		if refused == "" {
			if err != nil {
				t.Errorf("%s deveria passar: %s", name, out)
			}
			return
		}
		if err == nil || !strings.Contains(out, "remote rejected") || !strings.Contains(out, refused) {
			t.Errorf("%s deveria ser recusado: %v %s", name, err, out)
		}
		if after := refs(repo); after != before {
			t.Errorf("%s: algo chegou ao servidor\n%s\n%s", name, before, after)
		}
	}
	const main = "a plataforma não deixa publicar direto em main;"

	// Sem escolha da organização, vale o padrão de fábrica.
	expect("atualizar", "sbx-api", api, "grupo/api", main, "origin", "HEAD:main")
	expect("atualizar pelo nome inteiro", "sbx-api", api, "grupo/api", main, "origin", "HEAD:refs/heads/main")
	expect("forçar", "sbx-api", api, "grupo/api", main, "--force", "origin", "HEAD:main")
	expect("apagar", "sbx-api", api, "grupo/api", main, "origin", ":main")
	expect("junto com outro", "sbx-api", api, "grupo/api", main, "origin", "HEAD:junto", "HEAD:main")
	expect("junto com outro, tudo ou nada", "sbx-api", api, "grupo/api", main, "--atomic", "origin", "HEAD:junto", "HEAD:main")
	expect("espelhar", "sbx-api", api, "grupo/api", main, "--mirror", base+"/grupo/api")
	for _, version := range []string{"0", "1", "2"} {
		if out, err := git("sbx-api", api, "-c", "protocol.version="+version, "push", "origin", "HEAD:main"); err == nil || !strings.Contains(out, main) {
			t.Errorf("protocolo %s: %v %s", version, err, out)
		}
	}
	expect("numa tarefa", "sbx-tarefa", api, "grupo/api", main, "origin", "HEAD:main")
	expect("branch novo", "sbx-api", api, "grupo/api", "", "origin", "HEAD:agent/x")
	expect("caracteres especiais", "sbx-api", api, "grupo/api", "", "origin", "HEAD:Ação#1+x")
	expect("apagar outro", "sbx-api", api, "grupo/api", "", "origin", ":velho")
	expect("tag com o nome do branch", "sbx-api", api, "grupo/api", "", "origin", "HEAD:refs/tags/main")
	expect("apagar a tag", "sbx-api", api, "grupo/api", "", "origin", ":refs/tags/main")
	expect("branch padrão com barra", "sbx-outro", other, "grupo/outro", "publicar direto em feature/x;", "origin", "HEAD:feature/x")
	expect("o fim do nome do padrão", "sbx-outro", other, "grupo/outro", "", "origin", "HEAD:x")
	if audit, _ := h.store.PageAudit(ctx, cp.PageQuery{Limit: 100}); !strings.Contains(fmt.Sprint(audit), "recusado: branch protegido feature/x origem=pessoa") {
		t.Errorf("a recusa é registrada com o motivo: %+v", audit)
	}

	// O primeiro push de um repositório vazio cria o branch padrão; o segundo já
	// encontra um protegido.
	empty := clone("sbx-vazio", "grupo/vazio")
	expect("o primeiro push", "sbx-vazio", empty, "grupo/vazio", "", "origin", "HEAD:main")
	mustGit(t, empty, "commit", "-q", "--allow-empty", "-m", "outra")
	expect("o segundo push", "sbx-vazio", empty, "grupo/vazio", main, "origin", "HEAD:main")

	// As opções que abrem e aceitam um MR não passam onde há branch protegido.
	off := cp.LevelOff
	setGit(t, h.store, cp.GitRules{PushOptions: &off})
	expect("aceitar o MR sozinho", "sbx-api", api, "grupo/api", "não aceita a opção", "-o", "merge_request.create", "-o", "merge_request.merge_when_pipeline_succeeds", "origin", "HEAD:agent/mr")
	expect("opção inofensiva", "sbx-api", api, "grupo/api", "", "-o", "ci.skip", "origin", "HEAD:agent/ci")

	setGit(t, h.store, protect(cp.LevelOff, "release/*"))
	expect("da lista", "sbx-api", api, "grupo/api", "a organização não deixa publicar direto em release/1.0;", "origin", "HEAD:release/1.0")
	expect("da lista, novo", "sbx-api", api, "grupo/api", "publicar direto em release/2.0;", "origin", "HEAD:release/2.0")

	setGit(t, h.store, protect(cp.LevelTasks))
	expect("só tarefas, numa tarefa", "sbx-tarefa", api, "grupo/api", "a organização não deixa publicar direto em main;", "origin", "HEAD:main")
	expect("só tarefas, com a pessoa", "sbx-api", api, "grupo/api", "", "origin", "HEAD:main")

	setGit(t, h.store, cp.GitRules{ProtectDefault: &off, PushOptions: &off})
	asked := strings.Count(seen(), "/api/v4/projects/")
	mustGit(t, api, "commit", "-q", "--allow-empty", "-m", "mais uma")
	expect("tudo aberto", "sbx-tarefa", api, "grupo/api", "", "-o", "merge_request.create", "origin", "HEAD:main")
	if strings.Count(seen(), "/api/v4/projects/") != asked {
		t.Error("sem proteção, o proxy não pergunta o branch padrão")
	}
}

func pushOf(t *testing.T, body []byte) gitpush.Push {
	t.Helper()
	push, _, err := gitpush.Read(bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	return push
}

// O que não se consegue conferir não passa onde há branch protegido.
func TestBranchProtegidoNaDuvida(t *testing.T) {
	h := newFullHarness(t)
	server, seen, root := gitServer(t)
	ctx := context.Background()
	user, err := h.store.UpsertUser(ctx, cp.User{Subject: ana.Subject, Email: ana.Email, Name: ana.Name, Role: ana.Role})
	if err != nil {
		t.Fatal(err)
	}
	h.putAccount(t, cp.Connection{ID: "con-1", OwnerID: user.ID, Provider: scm.GitLab, Name: "GitLab", BaseURL: server.URL, Username: "ana", Repositories: cp.AllRepos}, "bom")
	if err := h.store.CreateSandbox(ctx, cp.Sandbox{ID: "sbx-1", OwnerID: user.ID, RepoURL: server.URL + "/grupo/api.git", State: cp.StateRunning}, cp.Quota{}); err != nil {
		t.Fatal(err)
	}
	target := h.ts.URL + protocol.PlatformGitPath + strings.TrimPrefix(server.URL, "http://") + "/grupo/api.git/git-receive-pack"
	send := func(body []byte, header http.Header) string {
		t.Helper()
		req, _ := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(body))
		req.Header = http.Header{"Authorization": {"Bearer " + relayToken}, protocol.SandboxHeader: {"sbx-1"}, "Content-Type": {"application/x-git-receive-pack-request"}}
		for k, v := range header {
			req.Header[k] = v
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		data, _ := io.ReadAll(resp.Body)
		return string(data)
	}
	head, _ := runGit(t, filepath.Join(root, "grupo/api.git"), "rev-parse", "main")
	head = strings.TrimSpace(head)
	zero := strings.Repeat("0", 40)
	command := func(before, after, ref string) []byte {
		line := before + " " + after + " " + ref + "\x00 report-status"
		return fmt.Appendf(nil, "%04x%s0000", len(line)+4, line)
	}
	reached := func() int { return strings.Count(seen(), "/git-receive-pack") }
	refused := func(name, want string, body []byte, header http.Header) {
		t.Helper()
		before := reached()
		if got := send(body, header); !strings.Contains(got, want) || reached() != before {
			t.Errorf("%s: %q", name, got)
		}
	}

	// Com zeros nos dois commits, o git apagaria o branch sem conferir nada.
	refused("com maiúsculas", "publicar direto em MAIN;", command(head, zero, "refs/heads/MAIN"), nil)
	refused("apagar com zeros", "publicar direto em main;", command(zero, zero, "refs/heads/main"), nil)
	var packed bytes.Buffer
	z := gzip.NewWriter(&packed)
	_, _ = z.Write(command(head, zero, "refs/heads/main"))
	_ = z.Close()
	refused("comprimido", "precisa ler o push inteiro", packed.Bytes(), http.Header{"Content-Encoding": {"gzip"}})
	refused("ilegível", "precisa ler o push inteiro", []byte("isto não é um push"), nil)

	if err := os.WriteFile(filepath.Join(root, "api-fora"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	// O branch padrão lembrado ainda vale; o de outro endereço, não.
	refused("com a API fora, no prazo", "publicar direto em main;", command(head, zero, "refs/heads/main"), nil)
	h2 := newFullHarness(t)
	h2.putAccount(t, cp.Connection{ID: "con-1", OwnerID: "u-1", Provider: scm.GitLab, Name: "GitLab", BaseURL: server.URL, Username: "ana", Repositories: cp.AllRepos}, "bom")
	why := h2.svc.RefusePush(ctx, cp.GitAccess{Connection: cp.Connection{Provider: scm.GitLab}, RepoURL: server.URL + "/grupo/api.git", BaseURL: server.URL, Token: "bom"}, pushOf(t, command(head, zero, "refs/heads/x")), nil).Why
	if address, _ := url.Parse(server.URL); !strings.Contains(why, "não conseguiu confirmar") || strings.Contains(why, address.Host) || strings.Contains(why, "bom") {
		t.Errorf("com a API fora: %q", why)
	}
	for name, access := range map[string]cp.GitAccess{
		"servidor que a instalação não conhece": {Connection: cp.Connection{Provider: "outro"}, RepoURL: server.URL + "/grupo/api.git", BaseURL: server.URL},
		"repositório de outro servidor":         {Connection: cp.Connection{Provider: scm.GitLab}, RepoURL: "https://git.example.com/a/b", BaseURL: server.URL},
	} {
		if why := h2.svc.RefusePush(ctx, access, pushOf(t, command(head, zero, "refs/heads/x")), nil).Why; !strings.Contains(why, "não conseguiu confirmar") {
			t.Errorf("%s: %q", name, why)
		}
	}
}

// Sem conseguir ler as regras, o push não segue, nem o que hoje passaria.
func TestPushSemLerAsRegras(t *testing.T) {
	h := newFullHarness(t)
	openPush(t, h.store)
	db := storetest.NewFaulty(h.store)
	svc := cp.NewService(cp.Config{}, db, nil, nil, nil, nil, cptest.QuietLog())
	push := gitpush.Push{Updates: []gitpush.Update{{Ref: "refs/heads/x", Old: "1", New: "2"}}}
	access := cp.GitAccess{SandboxID: "sbx-1"}
	if why := svc.RefusePush(context.Background(), access, push, nil).Why; why != "" {
		t.Fatalf("com as regras abertas, segue: %q", why)
	}
	db.Fail("Organization")
	if why := svc.RefusePush(context.Background(), access, push, nil).Why; !strings.Contains(why, "não conseguiu ler as regras") {
		t.Errorf("%q", why)
	}
}

// O administrador muda a regra da organização e a do time pela API, e a política
// em vigor diz de onde vem cada valor.
func TestRegrasDePushPelaAPI(t *testing.T) {
	h := newFullHarness(t)
	admin, dev := h.login(t, ops), h.login(t, ana)
	put := func(c *http.Client, path, body string, want int) string {
		t.Helper()
		status, got := do(t, c, http.MethodPut, h.ts.URL+"/api/v1/"+path, body, csrf)
		if status != want {
			t.Fatalf("%s %s: %d %s", path, body, status, got)
		}
		return got
	}
	const open = `{"name":"Acme","policy":{"git":{"protectDefault":"tasks","protected":["prod"]}}}`
	put(dev, "organization", open, http.StatusForbidden)
	put(admin, "organization", open, http.StatusOK)
	put(admin, "organization", `{"name":"Acme","policy":{"git":{"protectDefault":"talvez"}}}`, http.StatusUnprocessableEntity)
	put(admin, "organization", `{"name":"Acme 2","policy":{}}`, http.StatusOK) // ausente fica como está
	if err := h.store.CreateTeam(context.Background(), cp.Team{ID: "web", Name: "Web"}); err != nil {
		t.Fatal(err)
	}
	put(admin, "teams/web", `{"name":"Web","policy":{"git":{"protectDefault":"all","protected":["release/*"]}}}`, http.StatusOK)
	status, got := do(t, admin, http.MethodGet, h.ts.URL+"/api/v1/policy?teamId=web", "", nil)
	const want = `"git":{"protectDefault":{"value":"all","origin":"team"},"protected":{"value":["prod","release/*"],"origin":"team"},"pushOptions":{"value":"tasks","origin":"installation"}}`
	if status != http.StatusOK || !strings.Contains(got, want) {
		t.Errorf("política do time: %d %s", status, got)
	}
	if audit, _ := h.store.PageAudit(context.Background(), cp.PageQuery{Limit: 1}); audit[0].Detail != `Web: git.protectDefault de herdado para all; git.protected de herdado para ["release/*"]` {
		t.Errorf("auditoria: %+v", audit)
	}
	if status, got := do(t, admin, http.MethodGet, h.ts.URL+"/api/v1/policy/docker?teamId=web", "", nil); status != http.StatusOK || strings.TrimSpace(got) != `{"sandboxes":0}` {
		t.Errorf("sandboxes com Docker: %d %s", status, got)
	}
	if status, _ := do(t, dev, http.MethodGet, h.ts.URL+"/api/v1/policy/docker", "", nil); status != http.StatusForbidden {
		t.Errorf("quem não administra contou as sandboxes: %d", status)
	}
	put(admin, "teams/web", `{"name":"Web","policy":{"git":{}}}`, http.StatusOK) // vazio volta a herdar
	if audit, _ := h.store.PageAudit(context.Background(), cp.PageQuery{Limit: 1}); !strings.HasSuffix(audit[0].Detail, `git.protectDefault de all para herdado (afrouxou); git.protected de ["release/*"] para herdado (afrouxou)`) {
		t.Errorf("auditoria do que afrouxou: %+v", audit)
	}
	if _, got := do(t, admin, http.MethodGet, h.ts.URL+"/api/v1/policy?teamId=web", "", nil); !strings.Contains(got, `"protectDefault":{"value":"tasks","origin":"organization"}`) {
		t.Errorf("de volta à organização: %s", got)
	}
}

// Dois administradores com a mesma tela aberta: o segundo é avisado, e o que o
// primeiro fechou continua fechado.
func TestRegrasMudadasPorOutraPessoa(t *testing.T) {
	h := newFullHarness(t)
	admin := h.login(t, ops)
	if err := h.store.CreateTeam(context.Background(), cp.Team{ID: "web", Name: "Web"}); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"organization", "teams/web"} {
		var saw struct{ Name, Revision string }
		_, body := do(t, admin, http.MethodGet, h.ts.URL+"/api/v1/"+path, "", nil)
		if err := json.Unmarshal([]byte(body), &saw); err != nil || saw.Revision == "" {
			t.Fatalf("%s: %s", path, body)
		}
		put := func(revision, policy string) (int, string) {
			return do(t, admin, http.MethodPut, h.ts.URL+"/api/v1/"+path, fmt.Sprintf(`{"name":%q,"policy":%s,"revision":%q}`, saw.Name, policy, revision), csrf)
		}
		status, body := put(saw.Revision, `{"sandbox":{"docker":false}}`)
		var now struct{ Revision string }
		if err := json.Unmarshal([]byte(body), &now); err != nil || status != http.StatusOK || now.Revision == saw.Revision {
			t.Fatalf("%s, a primeira: %d %s", path, status, body)
		}
		if status, body := put(saw.Revision, `{"sandbox":{}}`); status != http.StatusConflict || !strings.Contains(body, "mudaram desde que você as abriu") {
			t.Errorf("%s, a segunda: %d %s", path, status, body)
		}
		if _, body := do(t, admin, http.MethodGet, h.ts.URL+"/api/v1/"+path, "", nil); !strings.Contains(body, `"sandbox":{"docker":false}`) {
			t.Errorf("%s reabriu: %s", path, body)
		}
		if status, body := put(now.Revision, `{"sandbox":{}}`); status != http.StatusOK {
			t.Errorf("%s, com o que viu agora: %d %s", path, status, body)
		}
	}
}
