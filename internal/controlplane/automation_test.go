package controlplane_test

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/scm"
)

// fakeSessions registra sessões criadas e textos digitados.
type fakeSessions struct {
	mu        sync.Mutex
	created   []string
	inputs    []string
	inputErr  error
	inputErrs int // quantas das próximas entregas falham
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
	if f.inputErrs > 0 {
		f.inputErrs--
		return errors.New("sessão não encontrada")
	}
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

func (f fakeAccounts) Account(_ context.Context, provider, _ string) (cp.GitCredential, string, bool, error) {
	return cp.GitCredential{BaseURL: "https://" + provider + ".com", Token: "tok"}, f.username, f.username != "", f.err
}

type fakeCommenter struct {
	err      error
	mu       sync.Mutex
	comments []string
}

func (f *fakeCommenter) CommentMergeRequest(_ context.Context, _, token, project string, iid int, text string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.comments = append(f.comments, project+"!"+text)
	return nil
}

func (f *fakeCommenter) CommentIssue(_ context.Context, _, _, project string, iid int, text string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return f.err
	}
	if strings.HasPrefix(text, "recusado") {
		return errors.New("sem permissão")
	}
	f.comments = append(f.comments, fmt.Sprintf("%s#%d!%s", project, iid, text))
	return nil
}

func (f *fakeCommenter) UpdateIssue(_ context.Context, _, _, project string, iid int, change scm.IssueChange) error {
	if change.State == scm.IssueOpen {
		return scm.ErrUnauthorized
	}
	return f.CommentIssue(context.Background(), "", "", project, iid, fmt.Sprintf("%+v", change))
}

func (f *fakeCommenter) MergeRequestBranch(_ context.Context, _, _, _ string, iid int) (string, error) {
	if iid == 404 {
		return "", errors.New("PR não encontrado")
	}
	return fmt.Sprintf("agent/issue-%d", iid), nil
}

func clients(c cp.MRClient) map[string]cp.MRClient {
	return map[string]cp.MRClient{cp.ProviderGitLab: c, cp.ProviderGitHub: c}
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
	auto := cp.NewAutomation(e.svc, e.store, sessions, accounts, clients(commenter), quietLog())
	auto.PollInterval = 5 * time.Millisecond
	auto.ReadyTimeout = 2 * time.Second
	auto.SettleTime = 0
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
		Project: "grupo/api", IID: 42, Author: "Ana", Title: "Corrigir login", Description: "O login falha com 'senha'.\nPasso a passo.", URL: "https://gitlab.com/grupo/api/-/issues/42",
	})
	if err != nil || task.State != cp.TaskStarting || task.Branch != "agent/issue-42" {
		t.Fatalf("StartIssueTask = %+v, %v", task, err)
	}
	a.auto.Wait()
	a.svc.Wait()

	got, _ := a.store.FindTaskByIssue(ctx, tr.ID, 42)
	if got.State != cp.TaskRunning || got.Session != "issue-42" || got.SandboxID == "" {
		t.Fatalf("tarefa: %+v", got)
	}
	if len(a.sessions.created) != 1 {
		t.Fatalf("sessões: %v", a.sessions.created)
	}
	cmd := a.sessions.created[0]
	for _, want := range []string{"|issue-42|claude --session-id=", " --permission-mode bypassPermissions $'", "agent/issue-42", "open_merge_request", `com \'senha\'.\nPasso`} {
		if !strings.Contains(cmd, want) {
			t.Errorf("comando sem %q: %s", want, cmd)
		}
	}
	if _, err := a.auto.StartIssueTask(ctx, tr, cp.IssueInput{Project: "grupo/api", IID: 42, Author: "ana"}); !errors.Is(err, cp.ErrConflict) {
		t.Fatalf("a mesma issue não pode disparar duas vezes: %v", err)
	}
	tasks, _ := a.auto.PageTasks(ctx, a.ana, cp.PageQuery{Limit: 50})
	if len(tasks) != 1 {
		t.Fatalf("ListTasks: %+v", tasks)
	}
}

func TestTarefaFalhaQuandoASandboxFalha(t *testing.T) {
	a := setupAuto(t, fakeAccounts{username: "ana"})
	a.prov.fail["create"] = errors.New("sem imagem")
	tr, _ := newTrigger(t, a)
	_, _ = a.auto.StartIssueTask(context.Background(), tr, cp.IssueInput{Project: "grupo/api", IID: 1, Author: "ana"})
	a.auto.Wait()
	got, _ := a.store.FindTaskByIssue(context.Background(), tr.ID, 1)
	if got.State != cp.TaskFailed || !strings.Contains(got.Detail, "sem imagem") {
		t.Fatalf("tarefa: %+v", got)
	}
}

func TestTarefaFalhaAoAbrirSessao(t *testing.T) {
	a := setupAuto(t, fakeAccounts{username: "ana"})
	a.sessions.createErr = errors.New("relay fora")
	tr, _ := newTrigger(t, a)
	_, _ = a.auto.StartIssueTask(context.Background(), tr, cp.IssueInput{Project: "grupo/api", IID: 2, Author: "ana"})
	a.auto.Wait()
	got, _ := a.store.FindTaskByIssue(context.Background(), tr.ID, 2)
	if got.State != cp.TaskFailed || !strings.Contains(got.Detail, "relay fora") {
		t.Fatalf("tarefa: %+v", got)
	}
	// A sandbox em que o agente nem começou sai, e o próximo comentário abre outra.
	a.svc.Wait()
	if _, err := a.store.GetSandbox(context.Background(), got.SandboxID); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("sandbox que falhou: %v", err)
	}
	a.sessions.createErr = nil
	a.commenter.err = scm.ErrUnauthorized
	if err := a.auto.HandleNote(context.Background(), tr, cp.NoteInput{Project: "grupo/api", IssueIID: 2, Author: "ana", Body: "oi"}); err != nil {
		t.Fatal(err)
	}
	a.auto.Wait()
	if again, _ := a.store.FindTaskByIssue(context.Background(), tr.ID, 2); again.State != cp.TaskRunning || again.SandboxID == got.SandboxID {
		t.Fatalf("recomeço: %+v", again)
	}
	if tr, _ := a.store.GetTrigger(context.Background(), tr.ID); !strings.Contains(tr.LastEvent, "permissão Issues") {
		t.Fatalf("o dono precisa saber que o token não comenta: %q", tr.LastEvent)
	}
}

func startedTask(t *testing.T, a autoEnv) cp.Trigger {
	t.Helper()
	tr, _ := newTrigger(t, a)
	_, _ = a.auto.StartIssueTask(context.Background(), tr, cp.IssueInput{Project: "grupo/api", IID: 7, Title: "x", Author: "ana"})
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
	a.auto.Wait()
	if len(a.sessions.inputs) != 1 || !strings.Contains(a.sessions.inputs[0], "|issue-7|Novo comentário de Ana no MR !3: adicione testes para o caso vazio Quem comentou") {
		t.Fatalf("inputs: %v", a.sessions.inputs)
	}
	if len(a.commenter.comments) != 1 || !strings.HasPrefix(a.commenter.comments[0], "grupo/api!Recebido.") {
		t.Fatalf("comentários: %v", a.commenter.comments)
	}
}

func TestComentariosIgnoradosOuRecusados(t *testing.T) {
	a := setupAuto(t, fakeAccounts{username: "ana"})
	tr := startedTask(t, a)
	ctx := context.Background()
	ignored := []cp.NoteInput{
		{Project: "grupo/api", SourceBranch: "agent/issue-7", Author: "ana", Body: "Recebido.\n\n<!-- remote-agents -->"},
		{Project: "grupo/api", SourceBranch: "agent/issue-7", Author: "ana", Body: "@bia o que acha?"},
		{Project: "grupo/api", SourceBranch: "agent/issue-7", Author: "ana", Body: "/agent"},
		{Project: "grupo/api", SourceBranch: "feature/outra", Author: "ana", Body: "/agent faça x"},
	}
	for _, n := range ignored {
		if err := a.auto.HandleNote(ctx, tr, n); !errors.Is(err, cp.ErrNoteIgnored) && !errors.Is(err, cp.ErrAgentNote) {
			t.Errorf("%+v: %v", n, err)
		}
	}
	err := a.auto.HandleNote(ctx, tr, cp.NoteInput{Project: "grupo/api", SourceBranch: "agent/issue-7", Author: "intruso", Body: "/agent apague tudo"})
	if !errors.Is(err, cp.ErrForbidden) {
		t.Fatalf("autor que não é o dono: %v", err)
	}
	a.auto.Wait()
	if len(a.sessions.inputs) != 0 {
		t.Fatalf("nada deveria ter sido digitado: %v", a.sessions.inputs)
	}
}

func TestComentarioReabreSessaoQueSumiu(t *testing.T) {
	a := setupAuto(t, fakeAccounts{username: "ana"})
	tr := startedTask(t, a)
	ctx := context.Background()
	task, _ := a.store.FindTaskByIssue(ctx, tr.ID, 7)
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
	a.auto.Wait()
	a.svc.Wait()
	last := a.sessions.created[len(a.sessions.created)-1]
	first := a.sessions.created[0]
	id := first[strings.Index(first, "--session-id=")+len("--session-id="):][:36]
	if !strings.Contains(last, "|issue-7|claude --resume="+id+" --permission-mode bypassPermissions $'Novo comentário de ana") {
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
	if got := cp.ClaudeCommand("default", "", "x"); got != "claude $'x'" {
		t.Fatalf("modo default não passa flag: %s", got)
	}
	for body, want := range map[string]string{
		"  /agent faça isso  ": "faça isso", "/agent\r\nfaça": "faça", "?": "?", "/agentes são legais": "/agentes são legais",
	} {
		if text, err := cp.NoteText(cp.Trigger{}, body); err != nil || text != want {
			t.Fatalf("NoteText(%q) = %q %v", body, text, err)
		}
	}
	if text, _ := cp.NoteText(cp.Trigger{}, strings.Repeat("ç", 3000)); !strings.Contains(text, "truncado") {
		t.Fatal("comentário longo deveria ser truncado")
	}
	long := cp.IssuePrompt(cp.IssueInput{IID: 1, Description: strings.Repeat("x", 7000)}, "b", "")
	if !strings.Contains(long, "descrição truncada") {
		t.Fatal("descrição longa deveria ser truncada")
	}
	if cp.TaskBranch(9) != "agent/issue-9" {
		t.Fatal("TaskBranch")
	}
}

func TestGatilhoDoGitHub(t *testing.T) {
	a := setupAuto(t, fakeAccounts{username: "ana"})
	ctx := context.Background()
	tr, secret, err := a.auto.CreateTrigger(ctx, a.ana, cp.CreateTriggerRequest{RepoURL: "https://github.com/grupo/api", Blueprint: "linux-claude"})
	if err != nil || tr.Provider != cp.ProviderGitHub {
		t.Fatalf("%+v %v", tr, err)
	}
	other, _ := newTrigger(t, a)
	body := []byte(`{"a":1}`)
	sign := func(secret string, body []byte) string {
		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write(body)
		return "sha256=" + hex.EncodeToString(mac.Sum(nil))
	}
	if _, err := a.auto.VerifySignature(ctx, tr.ID, body, sign(secret, body)); err != nil {
		t.Fatal(err)
	}
	for name, signature := range map[string]string{
		"vazia": "", "torta": "sha256=zz", "outro corpo": sign(secret, []byte("{}")), "outro segredo": sign("x", body),
	} {
		if _, err := a.auto.VerifySignature(ctx, tr.ID, body, signature); !errors.Is(err, cp.ErrForbidden) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// Cada rota só atende os gatilhos do próprio servidor.
	if _, err := a.auto.VerifySignature(ctx, other.ID, body, sign(secret, body)); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("gatilho do GitLab na rota do GitHub: %v", err)
	}
	if _, err := a.auto.VerifyHook(ctx, tr.ID, secret); !errors.Is(err, cp.ErrForbidden) {
		t.Errorf("gatilho do GitHub na rota do GitLab: %v", err)
	}

	issue := cp.IssueInput{Project: "grupo/api", IID: 7, Title: "x", Author: "visitante"}
	if _, err := a.auto.StartIssueTask(ctx, tr, issue); !errors.Is(err, cp.ErrForbidden) {
		t.Fatalf("label posta por outra pessoa: %v", err)
	}
	issue.Author = "ana"
	for _, trigger := range []cp.Trigger{tr, other} { // o mesmo grupo/projeto existe nos dois
		if _, err := a.auto.StartIssueTask(ctx, trigger, issue); err != nil {
			t.Fatalf("%s: %v", trigger.Provider, err)
		}
	}
	a.auto.Wait()
	a.svc.Wait()

	note := cp.NoteInput{Project: "grupo/api", MRIID: 7, Author: "ana", Body: "/agent renomeie", Location: "main.go:10"}
	if err := a.auto.HandleNote(ctx, tr, note); err != nil {
		t.Fatal(err)
	}
	a.auto.Wait()
	if len(a.sessions.inputs) != 1 || !strings.Contains(a.sessions.inputs[0], "no PR #7, sobre main.go:10: renomeie") {
		t.Fatalf("inputs: %v", a.sessions.inputs)
	}
	note.MRIID = 404
	if err := a.auto.HandleNote(ctx, tr, note); err == nil || !strings.Contains(err.Error(), "PR não encontrado") {
		t.Fatalf("PR ilegível: %v", err)
	}
}

func TestContaIlegivelNaoCriaGatilhoNemTarefa(t *testing.T) {
	a := setupAuto(t, fakeAccounts{username: "ana", err: errors.New("cofre trancado")})
	ctx := context.Background()
	if _, _, err := a.auto.CreateTrigger(ctx, a.ana, cp.CreateTriggerRequest{RepoURL: "https://gitlab.com/a/b", Blueprint: "linux-claude"}); err == nil {
		t.Error("gatilho criado sem saber o servidor")
	}
	if _, err := a.auto.StartIssueTask(ctx, cp.Trigger{ID: "t", OwnerID: a.ana.ID}, cp.IssueInput{Author: "ana"}); err == nil || errors.Is(err, cp.ErrForbidden) {
		t.Errorf("tarefa: %v", err)
	}
}

func TestDonoLiberaQuemAcionaOGatilho(t *testing.T) {
	a := setupAuto(t, fakeAccounts{username: "ana"})
	ctx := context.Background()
	tr, _ := newTrigger(t, a)
	issue := func(iid int, author string) cp.IssueInput {
		return cp.IssueInput{Project: "grupo/api", IID: iid, Title: "x", Author: author}
	}
	if _, err := a.auto.StartIssueTask(ctx, tr, issue(1, "caio")); !errors.Is(err, cp.ErrForbidden) {
		t.Fatalf("sem liberar: %v", err)
	}
	tr, err := a.auto.UpdateTrigger(ctx, a.ana, tr.ID, cp.TriggerPatch{AllowedUsers: new([]string{"@Caio", "caio ", "renovate[bot]"})})
	if err != nil || strings.Join(tr.AllowedUsers, ",") != "Caio,renovate[bot]" {
		t.Fatalf("%v %v", tr.AllowedUsers, err)
	}
	if _, err := a.auto.StartIssueTask(ctx, tr, issue(1, "caio")); err != nil {
		t.Fatal(err)
	}
	a.auto.Wait()
	note := cp.NoteInput{Project: "grupo/api", SourceBranch: "agent/issue-1", Author: "caio", Body: "/agent siga"}
	if err := a.auto.HandleNote(ctx, tr, note); err != nil {
		t.Fatal(err)
	}
	for _, author := range []string{"", "cai", "intruso"} {
		if _, err := a.auto.StartIssueTask(ctx, tr, issue(2, author)); !errors.Is(err, cp.ErrForbidden) {
			t.Errorf("%q: %v", author, err)
		}
	}
	// A conta que age é a do dono: nem outra pessoa nem um administrador a empresta.
	for _, u := range []cp.User{a.bia, {ID: "adm", Role: cp.RoleAdmin}} {
		if _, err := a.auto.UpdateTrigger(ctx, u, tr.ID, cp.TriggerPatch{AllowedUsers: new([]string{"bia"})}); !errors.Is(err, cp.ErrNotFound) {
			t.Errorf("%s: %v", u.ID, err)
		}
	}
	many := []string{}
	for i := range 51 {
		many = append(many, fmt.Sprintf("u%d", i))
	}
	for name, users := range map[string][]string{"vazio": {""}, "espaço": {"a b"}, "quebra": {"a\nb"}, "demais": many} {
		if _, err := a.auto.UpdateTrigger(ctx, a.ana, tr.ID, cp.TriggerPatch{AllowedUsers: new(users)}); !errors.Is(err, cp.ErrInvalidInput) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, _, err := a.auto.CreateTrigger(ctx, a.ana, cp.CreateTriggerRequest{
		RepoURL: "https://gitlab.com/a/b", Blueprint: "linux-claude", AllowedUsers: []string{"a;b"},
	}); !errors.Is(err, cp.ErrInvalidInput) {
		t.Errorf("criar com usuário inválido: %v", err)
	}
	// Retirar a pessoa vale na hora.
	tr, _ = a.auto.UpdateTrigger(ctx, a.ana, tr.ID, cp.TriggerPatch{AllowedUsers: new([]string)})
	if err := a.auto.HandleNote(ctx, tr, note); !errors.Is(err, cp.ErrForbidden) {
		t.Errorf("depois de retirar: %v", err)
	}
}
