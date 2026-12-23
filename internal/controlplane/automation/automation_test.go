package automation_test

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/automation"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/scm"
)

// sign assina o corpo como o GitHub.
func sign(secret string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

func gitlabHeader(secret string) http.Header { return http.Header{"X-Gitlab-Token": {secret}} }

func TestGatilhoCriaSegredoQueSoVerificaPorHash(t *testing.T) {
	a := cptest.SetupAuto(t, cptest.Accounts{Username: "ana"})
	ctx := context.Background()
	tr, secret := cptest.NewTrigger(t, a)
	if tr.Label != "agent" || tr.PermissionMode != "bypassPermissions" || tr.SecretHash == secret || secret == "" {
		t.Fatalf("gatilho: %+v", tr)
	}
	if _, err := a.Auto.ReceiveRepo(ctx, cp.ProviderGitLab, tr.ID, gitlabHeader(secret), []byte(`{"object_kind":"push"}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Auto.ReceiveRepo(ctx, cp.ProviderGitLab, tr.ID, gitlabHeader("errado"), []byte(`{"object_kind":"push"}`)); !errors.Is(err, automation.ErrUnauthorizedHook) {
		t.Fatalf("segredo errado: %v", err)
	}
	if _, err := a.Auto.ReceiveRepo(ctx, cp.ProviderGitLab, "trg-nao-existe", gitlabHeader(secret), []byte(`{"object_kind":"push"}`)); !errors.Is(err, automation.ErrUnauthorizedHook) {
		t.Fatalf("gatilho inexistente: %v", err)
	}
	bad := []automation.CreateTriggerRequest{
		{Blueprint: "linux-claude"},
		{RepoURL: "https://gitlab.com/a/b", Blueprint: "nao-existe"},
		{RepoURL: "https://gitlab.com/a/b", Blueprint: "linux-claude", PermissionMode: "tudo-liberado"},
		{RepoURL: "http://gitlab.com/a/b", Blueprint: "linux-claude"},
		{RepoURL: "https://gitlab.com/a/b", Blueprint: "linux-claude", Label: "<script>"},
	}
	for _, req := range bad {
		if _, _, err := a.Auto.CreateTrigger(ctx, a.Ana, req); err == nil {
			t.Errorf("%+v deveria ser recusado", req)
		}
	}
	list, _ := a.Auto.ListTriggers(ctx, a.Ana)
	if len(list) != 1 {
		t.Fatalf("ListTriggers: %+v", list)
	}
	if err := a.Auto.DeleteTrigger(ctx, a.Bia, tr.ID); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("Bia não pode apagar o gatilho da Ana: %v", err)
	}
	if err := a.Auto.DeleteTrigger(ctx, a.Ana, tr.ID); err != nil {
		t.Fatal(err)
	}
}

func TestIssueDisparaTarefaComSandboxESessao(t *testing.T) {
	a := cptest.SetupAuto(t, cptest.Accounts{Username: "ana"})
	ctx := context.Background()
	tr, _ := cptest.NewTrigger(t, a)
	task, err := a.Auto.StartIssueTask(ctx, tr, automation.IssueInput{
		Project: "grupo/api", IID: 42, Author: "Ana", Title: "Corrigir login", Description: "O login falha com 'senha'.\nPasso a passo.", URL: "https://gitlab.com/grupo/api/-/issues/42",
	})
	if err != nil || task.State != cp.TaskStarting || task.Branch != "agent/issue-42" {
		t.Fatalf("StartIssueTask = %+v, %v", task, err)
	}
	a.Auto.Wait()
	a.Svc.Wait()

	got, _ := a.Store.FindTaskByIssue(ctx, tr.ID, 42)
	if got.State != cp.TaskRunning || got.Session != "issue-42" || got.SandboxID == "" {
		t.Fatalf("tarefa: %+v", got)
	}
	if len(a.Sessions.Created) != 1 {
		t.Fatalf("sessões: %v", a.Sessions.Created)
	}
	cmd := a.Sessions.Created[0]
	for _, want := range []string{"|issue-42|claude --session-id=", " --permission-mode bypassPermissions $'", "agent/issue-42", "open_merge_request", `com \'senha\'.\nPasso`} {
		if !strings.Contains(cmd, want) {
			t.Errorf("comando sem %q: %s", want, cmd)
		}
	}
	if _, err := a.Auto.StartIssueTask(ctx, tr, automation.IssueInput{Project: "grupo/api", IID: 42, Author: "ana"}); !errors.Is(err, cp.ErrConflict) {
		t.Fatalf("a mesma issue não pode disparar duas vezes: %v", err)
	}
	tasks, _ := a.Auto.PageTasks(ctx, a.Ana, cp.PageQuery{Limit: 50})
	if len(tasks) != 1 {
		t.Fatalf("ListTasks: %+v", tasks)
	}
}

func TestTarefaFalhaQuandoASandboxFalha(t *testing.T) {
	a := cptest.SetupAuto(t, cptest.Accounts{Username: "ana"})
	a.Prov.Fail["create"] = errors.New("sem imagem")
	tr, _ := cptest.NewTrigger(t, a)
	_, _ = a.Auto.StartIssueTask(context.Background(), tr, automation.IssueInput{Project: "grupo/api", IID: 1, Author: "ana"})
	a.Auto.Wait()
	got, _ := a.Store.FindTaskByIssue(context.Background(), tr.ID, 1)
	if got.State != cp.TaskFailed || !strings.Contains(got.Detail, "sem imagem") {
		t.Fatalf("tarefa: %+v", got)
	}
}

// A tarefa não roda a produção no lugar da homologação, e diz o que fazer.
func TestTarefaRecusadaEmSandboxAntigaDizOMotivo(t *testing.T) {
	a := cptest.SetupAuto(t, cptest.Accounts{Username: "ana"})
	a.Sessions.CreateErr = cp.ErrSandboxOutdated
	tr, _ := cptest.NewTrigger(t, a)
	_, _ = a.Auto.StartIssueTask(context.Background(), tr, automation.IssueInput{Project: "grupo/api", IID: 1, Author: "ana"})
	a.Auto.Wait()
	got, _ := a.Store.FindTaskByIssue(context.Background(), tr.ID, 1)
	if got.State != cp.TaskFailed || !strings.Contains(got.Detail, "salve uma versão nova do blueprint") {
		t.Fatalf("tarefa: %+v", got)
	}
}

func TestTarefaFalhaAoAbrirSessao(t *testing.T) {
	a := cptest.SetupAuto(t, cptest.Accounts{Username: "ana"})
	a.Sessions.CreateErr = errors.New("relay fora")
	tr, _ := cptest.NewTrigger(t, a)
	_, _ = a.Auto.StartIssueTask(context.Background(), tr, automation.IssueInput{Project: "grupo/api", IID: 2, Author: "ana"})
	a.Auto.Wait()
	got, _ := a.Store.FindTaskByIssue(context.Background(), tr.ID, 2)
	if got.State != cp.TaskFailed || !strings.Contains(got.Detail, "relay fora") {
		t.Fatalf("tarefa: %+v", got)
	}
	// A sandbox em que o agente nem começou sai, e o próximo comentário abre outra.
	a.Svc.Wait()
	if _, err := a.Store.GetSandbox(context.Background(), got.SandboxID); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("sandbox que falhou: %v", err)
	}
	a.Sessions.CreateErr = nil
	a.Commenter.Err = scm.ErrUnauthorized
	if err := a.Auto.HandleNote(context.Background(), tr, automation.NoteInput{Project: "grupo/api", IssueIID: 2, Author: "ana", Body: "oi"}); err != nil {
		t.Fatal(err)
	}
	a.Auto.Wait()
	if again, _ := a.Store.FindTaskByIssue(context.Background(), tr.ID, 2); again.State != cp.TaskRunning || again.SandboxID == got.SandboxID {
		t.Fatalf("recomeço: %+v", again)
	}
	if tr, _ := a.Store.GetTrigger(context.Background(), tr.ID); !strings.Contains(tr.LastEvent, "permissão Issues") {
		t.Fatalf("o dono precisa saber que o token não comenta: %q", tr.LastEvent)
	}
}

func TestComentarioDoDonoContinuaATarefa(t *testing.T) {
	a := cptest.SetupAuto(t, cptest.Accounts{Username: "ana"})
	tr := cptest.StartedTask(t, a)
	err := a.Auto.HandleNote(context.Background(), tr, automation.NoteInput{
		Project: "grupo/api", MRIID: 3, SourceBranch: "agent/issue-7", Author: "Ana", Body: "/agent  adicione testes\npara o caso vazio",
	})
	if err != nil {
		t.Fatal(err)
	}
	a.Auto.Wait()
	if len(a.Sessions.Inputs) != 1 || !strings.Contains(a.Sessions.Inputs[0], "|issue-7|Novo comentário de Ana no MR !3: adicione testes para o caso vazio Quem comentou") {
		t.Fatalf("inputs: %v", a.Sessions.Inputs)
	}
	if len(a.Commenter.Comments) != 1 || !strings.HasPrefix(a.Commenter.Comments[0], "grupo/api!Recebido.") {
		t.Fatalf("comentários: %v", a.Commenter.Comments)
	}
}

func TestComentariosIgnoradosOuRecusados(t *testing.T) {
	a := cptest.SetupAuto(t, cptest.Accounts{Username: "ana"})
	tr := cptest.StartedTask(t, a)
	ctx := context.Background()
	ignored := []automation.NoteInput{
		{Project: "grupo/api", SourceBranch: "agent/issue-7", Author: "ana", Body: "Recebido.\n\n<!-- remote-agents -->"},
		{Project: "grupo/api", SourceBranch: "agent/issue-7", Author: "ana", Body: "@bia o que acha?"},
		{Project: "grupo/api", SourceBranch: "agent/issue-7", Author: "ana", Body: "/agent"},
		{Project: "grupo/api", SourceBranch: "feature/outra", Author: "ana", Body: "/agent faça x"},
	}
	for _, n := range ignored {
		if err := a.Auto.HandleNote(ctx, tr, n); !errors.Is(err, automation.ErrNoteIgnored) && !errors.Is(err, automation.ErrAgentNote) {
			t.Errorf("%+v: %v", n, err)
		}
	}
	err := a.Auto.HandleNote(ctx, tr, automation.NoteInput{Project: "grupo/api", SourceBranch: "agent/issue-7", Author: "intruso", Body: "/agent apague tudo"})
	if !errors.Is(err, cp.ErrForbidden) {
		t.Fatalf("autor que não é o dono: %v", err)
	}
	a.Auto.Wait()
	if len(a.Sessions.Inputs) != 0 {
		t.Fatalf("nada deveria ter sido digitado: %v", a.Sessions.Inputs)
	}
}

func TestComentarioReabreSessaoQueSumiu(t *testing.T) {
	a := cptest.SetupAuto(t, cptest.Accounts{Username: "ana"})
	tr := cptest.StartedTask(t, a)
	ctx := context.Background()
	task, _ := a.Store.FindTaskByIssue(ctx, tr.ID, 7)
	// A sessão sumiu e a sandbox foi suspensa.
	a.Sessions.InputErr = errors.New("sessão não encontrada")
	if _, err := a.Svc.Suspend(ctx, a.Ana, task.SandboxID); err != nil {
		t.Fatal(err)
	}
	a.Svc.Wait()

	err := a.Auto.HandleNote(ctx, tr, automation.NoteInput{Project: "grupo/api", SourceBranch: "agent/issue-7", Author: "ana", Body: "/agent continue"})
	if err != nil {
		t.Fatal(err)
	}
	a.Auto.Wait()
	a.Svc.Wait()
	last := a.Sessions.Created[len(a.Sessions.Created)-1]
	first := a.Sessions.Created[0]
	id := first[strings.Index(first, "--session-id=")+len("--session-id="):][:36]
	if !strings.Contains(last, "|issue-7|claude --resume="+id+" --permission-mode bypassPermissions $'Novo comentário de ana") {
		t.Fatalf("deveria abrir sessão continuando a conversa: %s", last)
	}
	sb, _ := a.Store.GetSandbox(ctx, task.SandboxID)
	if sb.State != cp.StateRunning {
		t.Fatalf("a sandbox deveria ter sido retomada: %s", sb.State)
	}
}

func TestAuxiliares(t *testing.T) {
	for body, want := range map[string]string{
		"  /agent faça isso  ": "faça isso", "/agent\r\nfaça": "faça", "?": "?", "/agentes são legais": "/agentes são legais",
	} {
		if text, err := automation.NoteText(cp.Trigger{}, body); err != nil || text != want {
			t.Fatalf("NoteText(%q) = %q %v", body, text, err)
		}
	}
	if text, _ := automation.NoteText(cp.Trigger{}, strings.Repeat("ç", 3000)); !strings.Contains(text, "truncado") {
		t.Fatal("comentário longo deveria ser truncado")
	}
	long := automation.IssuePrompt(automation.IssueInput{IID: 1, Description: strings.Repeat("x", 7000)}, "b", "", 0)
	if !strings.Contains(long, "descrição truncada") {
		t.Fatal("descrição longa deveria ser truncada")
	}
	if automation.TaskBranch(9) != "agent/issue-9" {
		t.Fatal("TaskBranch")
	}
}

func TestGatilhoDoGitHub(t *testing.T) {
	a := cptest.SetupAuto(t, cptest.Accounts{Username: "ana"})
	ctx := context.Background()
	tr, secret, err := a.Auto.CreateTrigger(ctx, a.Ana, automation.CreateTriggerRequest{RepoURL: "https://github.com/grupo/api", Blueprint: "linux-claude"})
	if err != nil || tr.Provider != cp.ProviderGitHub {
		t.Fatalf("%+v %v", tr, err)
	}
	other, _ := cptest.NewTrigger(t, a)
	body := []byte(`{"a":1}`)
	if _, err := a.Auto.ReceiveRepo(ctx, cp.ProviderGitHub, tr.ID, http.Header{"X-Hub-Signature-256": {sign(secret, body)}}, body); err != nil {
		t.Fatal(err)
	}
	for name, signature := range map[string]string{
		"vazia": "", "torta": "sha256=zz", "outro corpo": sign(secret, []byte("{}")), "outro segredo": sign("x", body),
	} {
		if _, err := a.Auto.ReceiveRepo(ctx, cp.ProviderGitHub, tr.ID, http.Header{"X-Hub-Signature-256": {signature}}, body); !errors.Is(err, automation.ErrUnauthorizedHook) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// Cada rota só atende os gatilhos do próprio servidor.
	if _, err := a.Auto.ReceiveRepo(ctx, cp.ProviderGitHub, other.ID, http.Header{"X-Hub-Signature-256": {sign(secret, body)}}, body); !errors.Is(err, automation.ErrUnauthorizedHook) {
		t.Errorf("gatilho do GitLab na rota do GitHub: %v", err)
	}
	if _, err := a.Auto.ReceiveRepo(ctx, cp.ProviderGitLab, tr.ID, gitlabHeader(secret), []byte(`{"object_kind":"push"}`)); !errors.Is(err, automation.ErrUnauthorizedHook) {
		t.Errorf("gatilho do GitHub na rota do GitLab: %v", err)
	}

	issue := automation.IssueInput{Project: "grupo/api", IID: 7, Title: "x", Author: "visitante"}
	if _, err := a.Auto.StartIssueTask(ctx, tr, issue); !errors.Is(err, cp.ErrForbidden) {
		t.Fatalf("label posta por outra pessoa: %v", err)
	}
	issue.Author = "ana"
	for _, trigger := range []cp.Trigger{tr, other} { // o mesmo grupo/projeto existe nos dois
		if _, err := a.Auto.StartIssueTask(ctx, trigger, issue); err != nil {
			t.Fatalf("%s: %v", trigger.Provider, err)
		}
	}
	a.Auto.Wait()
	a.Svc.Wait()

	note := automation.NoteInput{Project: "grupo/api", MRIID: 7, Author: "ana", Body: "/agent renomeie", Location: "main.go:10"}
	if err := a.Auto.HandleNote(ctx, tr, note); err != nil {
		t.Fatal(err)
	}
	a.Auto.Wait()
	if len(a.Sessions.Inputs) != 1 || !strings.Contains(a.Sessions.Inputs[0], "no PR #7, sobre main.go:10: renomeie") {
		t.Fatalf("inputs: %v", a.Sessions.Inputs)
	}
	note.MRIID = 404
	if err := a.Auto.HandleNote(ctx, tr, note); err == nil || !strings.Contains(err.Error(), "PR não encontrado") {
		t.Fatalf("PR ilegível: %v", err)
	}
}

func TestContaIlegivelNaoCriaGatilhoNemTarefa(t *testing.T) {
	a := cptest.SetupAuto(t, cptest.Accounts{Username: "ana", Err: errors.New("cofre trancado")})
	ctx := context.Background()
	if _, _, err := a.Auto.CreateTrigger(ctx, a.Ana, automation.CreateTriggerRequest{RepoURL: "https://gitlab.com/a/b", Blueprint: "linux-claude"}); err == nil {
		t.Error("gatilho criado sem saber o servidor")
	}
	if _, err := a.Auto.StartIssueTask(ctx, cp.Trigger{ID: "t", OwnerID: a.Ana.ID}, automation.IssueInput{Author: "ana"}); err == nil || errors.Is(err, cp.ErrForbidden) {
		t.Errorf("tarefa: %v", err)
	}
}

func TestDonoLiberaQuemAcionaOGatilho(t *testing.T) {
	a := cptest.SetupAuto(t, cptest.Accounts{Username: "ana"})
	ctx := context.Background()
	tr, _ := cptest.NewTrigger(t, a)
	issue := func(iid int, author string) automation.IssueInput {
		return automation.IssueInput{Project: "grupo/api", IID: iid, Title: "x", Author: author}
	}
	if _, err := a.Auto.StartIssueTask(ctx, tr, issue(1, "caio")); !errors.Is(err, cp.ErrForbidden) {
		t.Fatalf("sem liberar: %v", err)
	}
	tr, err := a.Auto.UpdateTrigger(ctx, a.Ana, tr.ID, automation.TriggerPatch{AllowedUsers: new([]string{"@Caio", "caio ", "renovate[bot]"})})
	if err != nil || strings.Join(tr.AllowedUsers, ",") != "Caio,renovate[bot]" {
		t.Fatalf("%v %v", tr.AllowedUsers, err)
	}
	if _, err := a.Auto.StartIssueTask(ctx, tr, issue(1, "caio")); err != nil {
		t.Fatal(err)
	}
	a.Auto.Wait()
	note := automation.NoteInput{Project: "grupo/api", SourceBranch: "agent/issue-1", Author: "caio", Body: "/agent siga"}
	if err := a.Auto.HandleNote(ctx, tr, note); err != nil {
		t.Fatal(err)
	}
	for _, author := range []string{"", "cai", "intruso"} {
		if _, err := a.Auto.StartIssueTask(ctx, tr, issue(2, author)); !errors.Is(err, cp.ErrForbidden) {
			t.Errorf("%q: %v", author, err)
		}
	}
	// A conta que age é a do dono: nem outra pessoa nem um administrador a empresta.
	for _, u := range []cp.User{a.Bia, {ID: "adm", Role: cp.RoleAdmin}} {
		if _, err := a.Auto.UpdateTrigger(ctx, u, tr.ID, automation.TriggerPatch{AllowedUsers: new([]string{"bia"})}); !errors.Is(err, cp.ErrNotFound) {
			t.Errorf("%s: %v", u.ID, err)
		}
	}
	many := []string{}
	for i := range 51 {
		many = append(many, fmt.Sprintf("u%d", i))
	}
	for name, users := range map[string][]string{"vazio": {""}, "espaço": {"a b"}, "quebra": {"a\nb"}, "demais": many} {
		if _, err := a.Auto.UpdateTrigger(ctx, a.Ana, tr.ID, automation.TriggerPatch{AllowedUsers: new(users)}); !errors.Is(err, cp.ErrInvalidInput) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, _, err := a.Auto.CreateTrigger(ctx, a.Ana, automation.CreateTriggerRequest{
		RepoURL: "https://gitlab.com/a/b", Blueprint: "linux-claude", AllowedUsers: []string{"a;b"},
	}); !errors.Is(err, cp.ErrInvalidInput) {
		t.Errorf("criar com usuário inválido: %v", err)
	}
	// Retirar a pessoa vale na hora.
	tr, _ = a.Auto.UpdateTrigger(ctx, a.Ana, tr.ID, automation.TriggerPatch{AllowedUsers: new([]string)})
	if err := a.Auto.HandleNote(ctx, tr, note); !errors.Is(err, cp.ErrForbidden) {
		t.Errorf("depois de retirar: %v", err)
	}
}
