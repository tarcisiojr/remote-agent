package api

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/authorship"
	"remote-agents/internal/controlplane/scm"
	"remote-agents/internal/controlplane/webeditor"
	"remote-agents/internal/protocol"
)

// editorGit é uma sandbox da Ana em grupo/api com o editor no navegador aberto.
type editorGit struct {
	fullHarness
	owner  cp.User
	editor string
}

func allowWebEditor(t *testing.T, db cp.Store, on bool) {
	t.Helper()
	if err := db.SetOrganization(t.Context(), cp.Organization{Name: "Acme", Policy: cp.TeamPolicy{Sandbox: cp.SandboxRules{WebEditor: &on}}}); err != nil {
		t.Fatal(err)
	}
}

func withEditorGit(t *testing.T, server string) editorGit {
	t.Helper()
	ctx := t.Context()
	h := editorGit{fullHarness: newFullHarness(t)}
	h.login(t, ana)
	var err error
	if h.owner, err = h.store.UpsertUser(ctx, cp.User{Subject: ana.Subject, Email: ana.Email, Name: ana.Name, Role: ana.Role}); err != nil {
		t.Fatal(err)
	}
	h.putAccount(t, cp.Connection{ID: "con-1", OwnerID: h.owner.ID, Provider: scm.GitLab, Name: "GitLab", BaseURL: server, Username: "ana", Repositories: cp.AllRepos}, "bom")
	for id, repo := range map[string]string{"sbx-git": "/grupo/api.git", "sbx-outra": "/grupo/outro.git"} {
		if err := h.store.CreateSandbox(ctx, cp.Sandbox{ID: id, OwnerID: h.owner.ID, Blueprint: "linux-claude", RepoURL: server + repo, State: cp.StateRunning}, cp.Quota{}); err != nil {
			t.Fatal(err)
		}
	}
	allowWebEditor(t, h.store, true)
	t.Cleanup(h.webEditor.Close)
	opened, err := h.webEditor.Open(ctx, h.owner, "sbx-git")
	if err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(15 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		state, err := h.webEditor.State(ctx, h.owner, "sbx-git")
		if err != nil || time.Now().After(deadline) {
			t.Fatalf("o editor não ficou pronto: %+v %v", state.Editor, err)
		}
		if state.Editor.Status == webeditor.Ready {
			break
		}
	}
	h.editor = opened.ID
	return h
}

// git chama o git como o Relay o repassa. O id da sandbox é o de outra: quem vale é o editor.
func (h editorGit) git(t *testing.T, editor, dir string, args ...string) (string, error) {
	t.Helper()
	return runGit(t, dir, append([]string{
		"-c", "http.extraHeader=Authorization: Bearer " + relayToken,
		"-c", "http.extraHeader=" + protocol.SandboxHeader + ": sbx-outra",
		"-c", "http.extraHeader=" + protocol.EditorHeader + ": " + editor,
		"-c", "http.extraHeader=" + protocol.SessionHeader + ": s1",
	}, args...)...)
}

func (h editorGit) lastAudit(t *testing.T) cp.AuditEntry {
	t.Helper()
	audit, err := h.store.PageAudit(context.Background(), cp.PageQuery{Limit: 1})
	if err != nil || len(audit) == 0 {
		t.Fatalf("auditoria: %v", err)
	}
	return audit[0]
}

func TestEditorEnviaEBuscaNoRepositorioDaSandbox(t *testing.T) {
	server, seen, _ := gitServer(t)
	h := withEditorGit(t, server.URL)
	// A sessão que o pedido diz ser é de um agente: o registro não pode ser dele.
	_ = h.store.PutSessionMark(t.Context(), cp.SessionMark{SandboxID: "sbx-git", Session: "s1", Mark: authorship.Mark{Agent: "Claude Code", Mode: authorship.Autonomous}})
	base := h.ts.URL + protocol.PlatformGitPath + strings.TrimPrefix(server.URL, "http://")
	work := filepath.Join(t.TempDir(), "api")
	if out, err := h.git(t, h.editor, ".", "clone", "-q", base+"/grupo/api", work); err != nil {
		t.Fatalf("buscar: %s", out)
	}
	mustGit(t, work, "commit", "-q", "--allow-empty", "-m", "da pessoa")
	if out, err := h.git(t, h.editor, work, "push", "-q", "-u", "origin", "HEAD:ana/tela"); err != nil {
		t.Fatalf("enviar: %s", out)
	}
	if !strings.Contains(seen(), "oauth2:bom@/grupo/api.git/git-receive-pack") {
		t.Errorf("o push usa a conta da sandbox:\n%s", seen())
	}
	e := h.lastAudit(t)
	if e.Action != "git.push" || e.Target != "sbx-git" || e.ActorID != h.owner.ID || !strings.HasSuffix(e.Detail, " pelo editor no navegador editor="+h.editor+" aberto_por="+ana.Email) {
		t.Errorf("auditoria: %+v", e)
	}
	for _, agent := range []string{"sessão", "modo=", "agente", "Claude"} {
		if strings.Contains(e.Detail, agent) {
			t.Errorf("o push da pessoa ganhou a marca do agente (%s): %s", agent, e.Detail)
		}
	}

	out, err := h.git(t, h.editor, work, "push", "origin", "HEAD:main")
	if err == nil || !strings.Contains(out, "remote rejected") || !strings.Contains(out, "a plataforma não deixa publicar direto em main; envie para outro branch e abra o MR na página da sessão") {
		t.Errorf("branch protegido: %v %s", err, out)
	}
	if e := h.lastAudit(t); !strings.Contains(e.Detail, "recusado: branch protegido main pelo editor no navegador") {
		t.Errorf("a recusa também é registrada: %s", e.Detail)
	}

	// Numa sandbox de tarefa valem as regras das tarefas, e o registro diz de qual.
	if err := h.store.CreateSandbox(t.Context(), cp.Sandbox{ID: "sbx-tarefa", OwnerID: h.owner.ID, RepoURL: server.URL + "/grupo/api.git", State: cp.StateRunning, OriginTask: "tsk-1"}, cp.Quota{}); err != nil {
		t.Fatal(err)
	}
	access, err := h.svc.AgentGit(t.Context(), "sbx-tarefa")
	if err != nil {
		t.Fatal(err)
	}
	access.Editor = cp.EditorGit{ID: h.editor, OpenedBy: h.owner}
	h.svc.AuditPush(t.Context(), access, "s1", "x")
	if e := h.lastAudit(t); !strings.HasSuffix(e.Detail, "aberto_por="+ana.Email+" sandbox_da_tarefa=tsk-1") {
		t.Errorf("sandbox de tarefa: %s", e.Detail)
	}

	before := seen()
	for name, c := range map[string]struct{ editor, repo, want string }{
		"outro repositório":           {h.editor, "/grupo/outro", "só fala com o repositório desta sandbox"},
		"outro repositório, público":  {h.editor, "/publico/lib", "só fala com o repositório desta sandbox"},
		"um editor que não existe":    {"wed-outro", "/grupo/api", "não está mais aberto"},
		"a sandbox no lugar dele":     {"sbx-git", "/grupo/api", "não está mais aberto"},
		"rota que não é do protocolo": {h.editor, "/api/v4/projects", "só fala com o repositório desta sandbox"},
	} {
		if out, err := h.git(t, c.editor, work, "ls-remote", base+c.repo); err == nil || !strings.Contains(out, c.want) {
			t.Errorf("%s: %v %s", name, err, out)
		}
	}
	allowWebEditor(t, h.store, false)
	if out, err := h.git(t, h.editor, work, "fetch", "origin"); err == nil || !strings.Contains(out, "a organização não deixa abrir o editor no navegador") {
		t.Errorf("regra desligada: %v %s", err, out)
	}
	allowWebEditor(t, h.store, true)
	if err := h.webEditor.End(t.Context(), h.owner, "sbx-git"); err != nil {
		t.Fatal(err)
	}
	if out, err := h.git(t, h.editor, work, "push", "origin", "HEAD:ana/depois"); err == nil || !strings.Contains(out, "o editor foi encerrado") {
		t.Errorf("editor encerrado: %v %s", err, out)
	}
	if seen() != before {
		t.Errorf("um pedido recusado chegou ao servidor:\n%s", seen())
	}
}

// Quem pede o push e some logo depois não escapa do registro.
func TestPushCanceladoFicaRegistrado(t *testing.T) {
	server, seen, _ := gitServer(t)
	h := withEditorGit(t, server.URL)
	ctx, leave := context.WithCancel(t.Context())
	command := strings.Repeat("0", 40) + " " + strings.Repeat("a", 40) + " refs/heads/ana/tela\x00report-status"
	asked := strings.NewReader(fmt.Sprintf("%04x%s0000", len(command)+4, command))
	body := readerFunc(func(p []byte) (int, error) {
		n, err := asked.Read(p)
		if asked.Len() == 0 {
			leave()
		}
		return n, err
	})
	req := httptest.NewRequestWithContext(ctx, http.MethodPost, protocol.PlatformGitPath+strings.TrimPrefix(server.URL, "http://")+"/grupo/api.git/git-receive-pack", body)
	req.Header.Set("Content-Type", "application/x-git-receive-pack-request")
	req.Header.Set("Authorization", "Bearer "+relayToken)
	req.Header.Set(protocol.SandboxHeader, h.editor)
	req.Header.Set(protocol.EditorHeader, h.editor)
	h.ts.Config.Handler.ServeHTTP(httptest.NewRecorder(), req)
	if ctx.Err() == nil {
		t.Fatal("o pedido não foi lido")
	}
	if e := h.lastAudit(t); e.Action != "git.push" || !strings.Contains(e.Detail, "ana/tela") || !strings.Contains(e.Detail, "editor="+h.editor) {
		t.Errorf("auditoria: %+v", e)
	}
	if strings.Contains(seen(), "git-receive-pack") {
		t.Errorf("o push cancelado chegou ao servidor:\n%s", seen())
	}
}

type readerFunc func([]byte) (int, error)

func (f readerFunc) Read(p []byte) (int, error) { return f(p) }

// O editor que acaba interrompe o que fazia.
func TestFimDoEditorInterrompeOGit(t *testing.T) {
	arrived, left := make(chan struct{}, 1), make(chan struct{}, 1)
	slow := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		arrived <- struct{}{}
		<-r.Context().Done()
		left <- struct{}{}
	}))
	defer slow.Close()
	h := withEditorGit(t, slow.URL)
	req, _ := http.NewRequest(http.MethodGet, h.ts.URL+protocol.PlatformGitPath+strings.TrimPrefix(slow.URL, "http://")+"/grupo/api.git/info/refs?service=git-receive-pack", nil)
	req.Header.Set("Authorization", "Bearer "+relayToken)
	req.Header.Set(protocol.SandboxHeader, h.editor)
	req.Header.Set(protocol.EditorHeader, h.editor)
	answer := make(chan string, 1)
	go func() {
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			answer <- err.Error()
			return
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		answer <- resp.Status + " " + string(body)
	}()
	wait := func(what string, c <-chan struct{}) {
		t.Helper()
		select {
		case <-c:
		case <-time.After(15 * time.Second):
			t.Fatal(what)
		}
	}
	wait("o pedido não chegou ao servidor", arrived)
	if err := h.webEditor.End(t.Context(), h.owner, "sbx-git"); err != nil {
		t.Fatal(err)
	}
	wait("o pedido continuou depois do fim do editor", left)
	if got := <-answer; !strings.HasPrefix(got, "403 ") || !strings.Contains(got, "o editor foi encerrado antes de o git terminar") {
		t.Errorf("%s", got)
	}
}
