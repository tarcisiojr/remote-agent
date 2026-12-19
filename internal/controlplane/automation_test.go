package controlplane_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
)

// fakeSessions registra sessões criadas e textos digitados.
type fakeSessions struct {
	mu        sync.Mutex
	created   []string
	inputs    []string
	inputErr  error
	createErr error
}

func (f *fakeSessions) CreateSession(_ context.Context, sandboxID, name, command string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.createErr != nil {
		return "", f.createErr
	}
	f.created = append(f.created, sandboxID+"|"+name+"|"+command)
	return name, nil
}

func (f *fakeSessions) SendInput(_ context.Context, sandboxID, session, text string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.inputErr != nil {
		return f.inputErr
	}
	f.inputs = append(f.inputs, sandboxID+"|"+session+"|"+text)
	return nil
}

type fakeAccounts struct {
	username string
	err      error
}

func (f fakeAccounts) GitLab(context.Context, string) (cp.GitCredential, bool, error) {
	return cp.GitCredential{BaseURL: "https://gitlab.com", Token: "glpat"}, f.username != "", f.err
}

func (f fakeAccounts) GitLabUsername(context.Context, string) (string, string, bool, error) {
	return "https://gitlab.com", f.username, f.username != "", f.err
}

type fakeCommenter struct {
	mu       sync.Mutex
	comments []string
}

func (f *fakeCommenter) CommentMergeRequest(_ context.Context, _, token, project string, iid int, text string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.comments = append(f.comments, project+"!"+text)
	return nil
}

// liveAll considera conectada qualquer sandbox que o store diga estar rodando.
type liveAll struct{ store cp.Store }

func (l liveAll) List(ctx context.Context) ([]cp.LiveSandbox, error) {
	sbs, _ := l.store.ListSandboxes(ctx, "")
	out := []cp.LiveSandbox{}
	for _, s := range sbs {
		if s.State == cp.StateRunning {
			out = append(out, cp.LiveSandbox{ID: s.ID})
		}
	}
	return out, nil
}

type autoEnv struct {
	env
	auto      *cp.Automation
	sessions  *fakeSessions
	commenter *fakeCommenter
}

func setupAuto(t *testing.T, accounts fakeAccounts) autoEnv {
	t.Helper()
	e := setup(t, nil, nil)
	// O serviço da automação enxerga como conectada toda sandbox rodando.
	e.svc = cp.NewService(cp.Config{AgentKey: key, MaxPerUser: 5}, e.store, e.prov, liveAll{store: e.store}, nil, builtin, quietLog())
	sessions, commenter := &fakeSessions{}, &fakeCommenter{}
	auto := cp.NewAutomation(e.svc, e.store, sessions, accounts, commenter, quietLog())
	auto.PollInterval = 5 * time.Millisecond
	auto.ReadyTimeout = 2 * time.Second
	return autoEnv{env: e, auto: auto, sessions: sessions, commenter: commenter}
}

func newTrigger(t *testing.T, a autoEnv) (cp.Trigger, string) {
	t.Helper()
	tr, secret, err := a.auto.CreateTrigger(context.Background(), a.ana, cp.CreateTriggerRequest{
		RepoURL: "https://gitlab.com/grupo/api.git", Blueprint: "linux-claude",
	})
	if err != nil {
		t.Fatal(err)
	}
	return tr, secret
}

func TestGatilhoCriaSegredoQueSoVerificaPorHash(t *testing.T) {
	a := setupAuto(t, fakeAccounts{username: "ana"})
	ctx := context.Background()
	tr, secret := newTrigger(t, a)
	if tr.Label != "agent" || tr.PermissionMode != "bypassPermissions" || tr.SecretHash == secret || secret == "" {
		t.Fatalf("gatilho: %+v", tr)
	}
	if _, err := a.auto.VerifyHook(ctx, tr.ID, secret); err != nil {
		t.Fatal(err)
	}
	if _, err := a.auto.VerifyHook(ctx, tr.ID, "errado"); !errors.Is(err, cp.ErrForbidden) {
		t.Fatalf("segredo errado: %v", err)
	}
	if _, err := a.auto.VerifyHook(ctx, "trg-nao-existe", secret); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("gatilho inexistente: %v", err)
	}
	bad := []cp.CreateTriggerRequest{
		{Blueprint: "linux-claude"},
		{RepoURL: "https://gitlab.com/a/b", Blueprint: "nao-existe"},
		{RepoURL: "https://gitlab.com/a/b", Blueprint: "linux-claude", PermissionMode: "tudo-liberado"},
		{RepoURL: "http://gitlab.com/a/b", Blueprint: "linux-claude"},
		{RepoURL: "https://gitlab.com/a/b", Blueprint: "linux-claude", Label: "<script>"},
	}
	for _, req := range bad {
		if _, _, err := a.auto.CreateTrigger(ctx, a.ana, req); err == nil {
			t.Errorf("%+v deveria ser recusado", req)
		}
	}
	list, _ := a.auto.ListTriggers(ctx, a.ana)
	if len(list) != 1 {
		t.Fatalf("ListTriggers: %+v", list)
	}
	if err := a.auto.DeleteTrigger(ctx, a.bia, tr.ID); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("Bia não pode apagar o gatilho da Ana: %v", err)
	}
	if err := a.auto.DeleteTrigger(ctx, a.ana, tr.ID); err != nil {
		t.Fatal(err)
	}
}

func TestIssueDisparaTarefaComSandboxESessao(t *testing.T) {
	a := setupAuto(t, fakeAccounts{username: "ana"})
	ctx := context.Background()
	tr, _ := newTrigger(t, a)
	task, err := a.auto.StartIssueTask(ctx, tr, cp.IssueInput{
		Project: "grupo/api", IID: 42, Title: "Corrigir login", Description: "O login falha com 'senha'.\nPasso a passo.", URL: "https://gitlab.com/grupo/api/-/issues/42",
	})
	if err != nil || task.State != cp.TaskStarting || task.Branch != "agent/issue-42" {
		t.Fatalf("StartIssueTask = %+v, %v", task, err)
	}
	a.auto.Wait()
	a.svc.Wait()

	got, _ := a.store.FindTaskByIssue(ctx, "grupo/api", 42)
	if got.State != cp.TaskRunning || got.Session != "issue-42" || got.SandboxID == "" {
		t.Fatalf("tarefa: %+v", got)
	}
	if len(a.sessions.created) != 1 {
		t.Fatalf("sessões: %v", a.sessions.created)
	}
	cmd := a.sessions.created[0]
	for _, want := range []string{"|issue-42|claude --permission-mode bypassPermissions $'", "agent/issue-42", "glab mr create --draft", `com \'senha\'.\nPasso`} {
		if !strings.Contains(cmd, want) {
			t.Errorf("comando sem %q: %s", want, cmd)
		}
	}
	if _, err := a.auto.StartIssueTask(ctx, tr, cp.IssueInput{Project: "grupo/api", IID: 42}); !errors.Is(err, cp.ErrConflict) {
		t.Fatalf("a mesma issue não pode disparar duas vezes: %v", err)
	}
	tasks, _ := a.auto.ListTasks(ctx, a.ana)
	if len(tasks) != 1 {
		t.Fatalf("ListTasks: %+v", tasks)
	}
}

func TestTarefaFalhaQuandoASandboxFalha(t *testing.T) {
	a := setupAuto(t, fakeAccounts{})
	a.prov.fail["create"] = errors.New("sem imagem")
	tr, _ := newTrigger(t, a)
	_, _ = a.auto.StartIssueTask(context.Background(), tr, cp.IssueInput{Project: "grupo/api", IID: 1})
	a.auto.Wait()
	got, _ := a.store.FindTaskByIssue(context.Background(), "grupo/api", 1)
	if got.State != cp.TaskFailed || !strings.Contains(got.Detail, "sem imagem") {
		t.Fatalf("tarefa: %+v", got)
	}
}

func TestTarefaFalhaAoAbrirSessao(t *testing.T) {
	a := setupAuto(t, fakeAccounts{})
	a.sessions.createErr = errors.New("relay fora")
	tr, _ := newTrigger(t, a)
	_, _ = a.auto.StartIssueTask(context.Background(), tr, cp.IssueInput{Project: "grupo/api", IID: 2})
	a.auto.Wait()
	got, _ := a.store.FindTaskByIssue(context.Background(), "grupo/api", 2)
	if got.State != cp.TaskFailed || !strings.Contains(got.Detail, "relay fora") {
		t.Fatalf("tarefa: %+v", got)
	}
}

func startedTask(t *testing.T, a autoEnv) cp.Trigger {
	t.Helper()
	tr, _ := newTrigger(t, a)
	_, _ = a.auto.StartIssueTask(context.Background(), tr, cp.IssueInput{Project: "grupo/api", IID: 7, Title: "x"})
	a.auto.Wait()
	a.svc.Wait()
	return tr
}

func TestComentarioDoDonoContinuaATarefa(t *testing.T) {
	a := setupAuto(t, fakeAccounts{username: "ana"})
	tr := startedTask(t, a)
	err := a.auto.HandleNote(context.Background(), tr, cp.NoteInput{
		Project: "grupo/api", MRIID: 3, SourceBranch: "agent/issue-7", Author: "Ana", Body: "/agent  adicione testes\npara o caso vazio",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(a.sessions.inputs) != 1 || !strings.HasSuffix(a.sessions.inputs[0], "|issue-7|adicione testes para o caso vazio") {
		t.Fatalf("inputs: %v", a.sessions.inputs)
	}
	if len(a.commenter.comments) != 1 || !strings.HasPrefix(a.commenter.comments[0], "grupo/api!Instrução recebida") {
		t.Fatalf("comentários: %v", a.commenter.comments)
	}
}

func TestComentariosIgnoradosOuRecusados(t *testing.T) {
	a := setupAuto(t, fakeAccounts{username: "ana"})
	tr := startedTask(t, a)
	ctx := context.Background()
	ignored := []cp.NoteInput{
		{Project: "grupo/api", SourceBranch: "agent/issue-7", Author: "ana", Body: "Ótimo trabalho!"},
		{Project: "grupo/api", SourceBranch: "agent/issue-7", Author: "ana", Body: "/agentes são legais"},
		{Project: "grupo/api", SourceBranch: "agent/issue-7", Author: "ana", Body: "/agent"},
		{Project: "grupo/api", SourceBranch: "feature/outra", Author: "ana", Body: "/agent faça x"},
	}
	for _, n := range ignored {
		if err := a.auto.HandleNote(ctx, tr, n); err != nil {
			t.Errorf("%+v: %v", n, err)
		}
	}
	err := a.auto.HandleNote(ctx, tr, cp.NoteInput{Project: "grupo/api", SourceBranch: "agent/issue-7", Author: "intruso", Body: "/agent apague tudo"})
	if !errors.Is(err, cp.ErrForbidden) {
		t.Fatalf("autor que não é o dono: %v", err)
	}
	if len(a.sessions.inputs) != 0 {
		t.Fatalf("nada deveria ter sido digitado: %v", a.sessions.inputs)
	}
}

func TestComentarioReabreSessaoQueSumiu(t *testing.T) {
	a := setupAuto(t, fakeAccounts{username: "ana"})
	tr := startedTask(t, a)
	ctx := context.Background()
	task, _ := a.store.FindTaskByIssue(ctx, "grupo/api", 7)
	// A sessão sumiu e a sandbox foi suspensa.
	a.sessions.inputErr = errors.New("sessão não encontrada")
	if _, err := a.svc.Suspend(ctx, a.ana, task.SandboxID); err != nil {
		t.Fatal(err)
	}
	a.svc.Wait()

	err := a.auto.HandleNote(ctx, tr, cp.NoteInput{Project: "grupo/api", SourceBranch: "agent/issue-7", Author: "ana", Body: "/agent continue"})
	if err != nil {
		t.Fatal(err)
	}
	a.svc.Wait()
	last := a.sessions.created[len(a.sessions.created)-1]
	if !strings.Contains(last, "claude --continue --permission-mode bypassPermissions $'continue'") {
		t.Fatalf("deveria abrir sessão continuando a conversa: %s", last)
	}
	sb, _ := a.store.GetSandbox(ctx, task.SandboxID)
	if sb.State != cp.StateRunning {
		t.Fatalf("a sandbox deveria ter sido retomada: %s", sb.State)
	}
}

func TestAuxiliares(t *testing.T) {
	if got := cp.AnsiCQuote("a'b\\c\nd\te"); got != `$'a\'b\\c\nd\te'` {
		t.Fatalf("AnsiCQuote = %s", got)
	}
	if got := cp.ClaudeCommand("default", false, "x"); got != "claude $'x'" {
		t.Fatalf("modo default não passa flag: %s", got)
	}
	if text, ok := cp.AgentInstruction("  /agent faça isso  "); !ok || text != "faça isso" {
		t.Fatalf("AgentInstruction = %q %v", text, ok)
	}
	long := cp.IssuePrompt(cp.IssueInput{IID: 1, Description: strings.Repeat("x", 7000)}, "b")
	if !strings.Contains(long, "descrição truncada") {
		t.Fatal("descrição longa deveria ser truncada")
	}
	if cp.TaskBranch(9) != "agent/issue-9" {
		t.Fatal("TaskBranch")
	}
}
