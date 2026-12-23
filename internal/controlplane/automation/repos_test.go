package automation_test

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/automation"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/storetest"
)

var noRepos = cp.RepoRule{Only: []string{}}

// setRepos troca a lista de uma conta da Ana.
func setRepos(t *testing.T, a cptest.AutoEnv, id string, rule cp.RepoRule) {
	t.Helper()
	old, err := a.Store.GetConnection(context.Background(), id)
	next := old
	next.Repositories = rule
	if err := errors.Join(err, a.Store.UpdateConnection(context.Background(), old, next)); err != nil {
		t.Fatal(err)
	}
}

func setOrgRepos(t *testing.T, a cptest.AutoEnv, rule cp.RepoRule) {
	t.Helper()
	if err := cptest.SetOrganizationRepos(context.Background(), a.Store, rule); err != nil {
		t.Fatal(err)
	}
}

func TestAutomacaoForaDaListaNaoNasce(t *testing.T) {
	a, _ := withAccounts(t)
	ctx := context.Background()
	a.Team(t, "web", map[*cp.User]cp.TeamRole{&a.Ana: cp.TeamMember})
	a.Team(t, "dados", map[*cp.User]cp.TeamRole{&a.Ana: cp.TeamMember})
	if err := cptest.SetTeamRepos(ctx, a.Store, "web", noRepos); err != nil {
		t.Fatal(err)
	}
	setRepos(t, a, "con-2", noRepos)
	trigger := automation.CreateTriggerRequest{RepoURL: "https://gitlab.com/grupo/api", Blueprint: "linux-claude"}
	schedule := cptest.ScheduleRequest()
	for name, c := range map[string]struct {
		team, conn string
		refused    bool
	}{
		"time que recusa":    {"web", "", true},
		"conta que recusa":   {"", "con-2", true},
		"outro time":         {"dados", "", false},
		"pessoal, com con-1": {"", "", false},
	} {
		trigger.TeamID, trigger.ConnectionID = c.team, c.conn
		if _, _, err := a.Auto.CreateTrigger(ctx, a.Ana, trigger); cp.RepoDenied(err) != c.refused || !c.refused && err != nil {
			t.Errorf("gatilho, %s: %v", name, err)
		}
		schedule.TeamID, schedule.ConnectionID = c.team, c.conn
		if _, err := a.Auto.CreateSchedule(ctx, a.Ana, schedule); cp.RepoDenied(err) != c.refused || !c.refused && err != nil {
			t.Errorf("agendamento, %s: %v", name, err)
		}
	}
}

func TestEditarPassaPelaLista(t *testing.T) {
	a, _ := withAccounts(t)
	ctx := context.Background()
	a.Team(t, "web", map[*cp.User]cp.TeamRole{&a.Ana: cp.TeamMember})
	if err := cptest.SetTeamRepos(ctx, a.Store, "web", noRepos); err != nil {
		t.Fatal(err)
	}
	setRepos(t, a, "con-2", noRepos)
	setRepos(t, a, "con-1", cp.RepoRule{Only: []string{"gitlab.com/grupo/api"}})
	tr, _ := cptest.NewTrigger(t, a)
	if _, err := a.Auto.UpdateTrigger(ctx, a.Ana, tr.ID, automation.TriggerPatch{ConnectionID: new("con-2")}); !cp.RepoDenied(err) {
		t.Errorf("conta do gatilho: %v", err)
	}
	s := cptest.NewSchedule(t, a)
	for name, change := range map[string]func(*automation.ScheduleRequest){
		"time":        func(r *automation.ScheduleRequest) { r.TeamID = "web" },
		"conta":       func(r *automation.ScheduleRequest) { r.ConnectionID = "con-2" },
		"repositório": func(r *automation.ScheduleRequest) { r.RepoURL = "https://gitlab.com/grupo/outro" },
	} {
		req := cptest.ScheduleRequest()
		change(&req)
		if _, err := a.Auto.UpdateSchedule(ctx, a.Ana, s.ID, req); !cp.RepoDenied(err) {
			t.Errorf("%s do agendamento: %v", name, err)
		}
	}
	// Com o repositório retirado, ainda dá para pausar e mudar o resto.
	setOrgRepos(t, a, noRepos)
	req := cptest.ScheduleRequest()
	req.Paused, req.Name = true, "Parado"
	if got, err := a.Auto.UpdateSchedule(ctx, a.Ana, s.ID, req); err != nil || got.Name != "Parado" || got.NextRunAt != nil {
		t.Errorf("pausar: %+v %v", got, err)
	}
	if _, err := a.Auto.UpdateTrigger(ctx, a.Ana, tr.ID, automation.TriggerPatch{Instructions: new("x")}); err != nil {
		t.Errorf("instruções do gatilho: %v", err)
	}
}

// Com o repositório retirado, o evento fica como "não tratado", e nada age com
// a conta. Recolocado, o gatilho volta sem recriar.
func TestGatilhoParadoPelaLista(t *testing.T) {
	a, db := withAccounts(t)
	ctx := context.Background()
	repo, secret := cptest.NewTrigger(t, a)
	tool, toolSecret := newTool(t, a, "https://gitlab.com/grupo/api")
	header := http.Header{"X-Gitlab-Event": {"Issue Hook"}, "X-Gitlab-Token": {secret}}
	issue := []byte(`{"object_kind":"issue","user":{"username":"ana"},"project":{"path_with_namespace":"grupo/api","web_url":"https://gitlab.com/grupo/api"},
		"object_attributes":{"iid":7,"title":"Bug","action":"update","state":"opened"},"labels":[{"title":"agent"}],"changes":{"labels":{"previous":[],"current":[{"title":"agent"}]}}}`)
	alert := []byte(`{"status":"firing","title":"Erro","groupKey":"g1","alerts":[{"status":"firing","labels":{"alertname":"Erro"}}]}`)

	setOrgRepos(t, a, noRepos)
	for name, receive := range map[string]func() (automation.Outcome, error){
		repo.ID: func() (automation.Outcome, error) {
			return a.Auto.ReceiveRepo(ctx, cp.ProviderGitLab, repo.ID, header, issue)
		},
		tool.ID: func() (automation.Outcome, error) { return a.Auto.ReceiveTool(ctx, tool.ID, alert, toolSecret, "") },
	} {
		out, err := receive()
		if err != nil || out.TaskID != "" || !strings.HasPrefix(out.Result, "não tratado: a organização não deixa") {
			t.Errorf("%s: %+v %v", name, out, err)
		}
		if tr, _ := a.Store.GetTrigger(ctx, name); !strings.HasPrefix(tr.LastEvent, "não tratado: a organização") {
			t.Errorf("%s: o dono vê %q", name, tr.LastEvent)
		}
	}
	if got, err := a.Auto.States(ctx, repo, tool); err != nil || got[0].Blocked == "" || got[0].Blocked != got[1].Blocked {
		t.Errorf("motivos: %+v %v", got, err)
	}
	db.Fail("OrganizationRepos")
	if _, err := a.Auto.ReceiveRepo(ctx, cp.ProviderGitLab, repo.ID, header, issue); !errors.Is(err, storetest.ErrInjected) {
		t.Errorf("sem poder ler a lista: %v", err)
	}
	db.Fail()
	a.Auto.Wait()
	if len(a.Commenter.Comments) != 0 {
		t.Errorf("comentou com a conta: %q", a.Commenter.Comments)
	}

	setOrgRepos(t, a, cp.AllRepos)
	if out, err := a.Auto.ReceiveRepo(ctx, cp.ProviderGitLab, repo.ID, header, issue); err != nil || out.TaskID == "" {
		t.Errorf("recolocado: %+v %v", out, err)
	}
	a.Auto.Wait()
	a.Svc.Wait()
}

// A tarefa em andamento perde a credencial da issue e do MR.
func TestTarefaEmAndamentoPerdeACredencial(t *testing.T) {
	a, _ := withAccounts(t)
	ctx := context.Background()
	tr := cptest.StartedTask(t, a)
	task, err := a.Store.FindTaskByIssue(ctx, tr.ID, 7)
	if err != nil {
		t.Fatal(err)
	}
	before := len(a.Commenter.Comments)
	setRepos(t, a, "con-1", noRepos)
	if _, err := a.Auto.CommentIssue(ctx, task.SandboxID, "", "pronto"); !cp.RepoDenied(err) {
		t.Errorf("comentar: %v", err)
	}
	if _, err := a.Auto.ReadIssue(ctx, task.SandboxID); !cp.RepoDenied(err) {
		t.Errorf("ler a issue: %v", err)
	}
	if _, _, err := a.Auto.MoveIssue(ctx, task.SandboxID, "", "Feito"); !cp.RepoDenied(err) {
		t.Errorf("mover o cartão: %v", err)
	}
	if err := a.Auto.HandleNote(ctx, tr, automation.NoteInput{Project: "grupo/api", IssueIID: 7, Author: "ana", Body: "continue"}); !cp.RepoDenied(err) {
		t.Errorf("comentário recebido: %v", err)
	}
	a.Auto.Wait()
	if len(a.Commenter.Comments) != before {
		t.Errorf("comentou depois da retirada: %q", a.Commenter.Comments[before:])
	}
}

func TestAgendamentoParadoPelaLista(t *testing.T) {
	a, _ := withAccounts(t)
	ctx := context.Background()
	s := cptest.NewSchedule(t, a)
	setOrgRepos(t, a, noRepos)
	if err := a.Auto.RunSchedule(ctx, a.Ana, s.ID); !cp.RepoDenied(err) {
		t.Errorf("executar agora: %v", err)
	}
	if err := a.Auto.RunDue(ctx, s.NextRunAt.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	a.Auto.Wait()
	now, _ := a.Store.GetTrigger(ctx, s.ID)
	if !strings.Contains(now.LastEvent, "a organização não deixa") || now.NextRunAt == nil {
		t.Errorf("a execução recusada fica no histórico, e a próxima segue marcada: %+v", now)
	}
	if list, _ := a.Store.ListSandboxes(ctx, cp.Everything); len(list) != 0 {
		t.Errorf("criou sandbox: %+v", list)
	}
	setOrgRepos(t, a, cp.AllRepos)
	if err := a.Auto.RunSchedule(ctx, a.Ana, s.ID); err != nil {
		t.Errorf("recolocado: %v", err)
	}
	a.Auto.Wait()
	a.Svc.Wait()
}

func TestReservaForaDaListaESaida(t *testing.T) {
	a, _ := withAccounts(t)
	ctx := context.Background()
	tr, _ := cptest.NewTrigger(t, a)
	setWarm(t, a, tr.ID, 1)
	keep := func(want int) {
		t.Helper()
		if err := a.Auto.KeepWarm(ctx); err != nil || len(pooled(t, a, tr.ID)) != want {
			t.Errorf("reservas: %d, esperado %d (%v)", len(pooled(t, a, tr.ID)), want, err)
		}
	}
	keep(1)
	setRepos(t, a, "con-1", noRepos)
	keep(0)
	keep(0)
	setRepos(t, a, "con-1", cp.AllRepos)
	keep(1)
}

// O repositório que saiu das listas enquanto a tarefa esperava uma vaga não é
// trabalhado quando a vaga chega, nem na sandbox que ela já tinha.
func TestTarefaEmEsperaPassaPelaLista(t *testing.T) {
	a, _ := withAccounts(t)
	ctx := context.Background()
	tr := cptest.StartedTask(t, a)
	task := settled(t, a, tr, 7)
	suspend(t, a, task.SandboxID)
	oneRunning(t, a)
	other := cptest.RunningSandbox(t, a.Env)
	a.Sessions.InputErr = errors.New("sandbox não conectada")
	if err := a.Auto.HandleNote(ctx, tr, automation.NoteInput{Project: "grupo/api", IssueIID: 7, Author: "ana", Body: "faltou um caso"}); err != nil {
		t.Fatal(err)
	}
	if got := start(t, a, tr, 8); got.State != cp.TaskWaiting || settled(t, a, tr, 7).State != cp.TaskWaiting {
		t.Fatalf("as duas deveriam esperar: %+v", got)
	}
	setOrgRepos(t, a, noRepos)
	suspend(t, a, other.ID)
	opened := len(a.Sessions.Created)
	next(t, a)
	next(t, a)
	for _, iid := range []int{7, 8} {
		if got := settled(t, a, tr, iid); got.State != cp.TaskFailed || !strings.Contains(got.Detail, "a organização não deixa") {
			t.Errorf("tarefa %d: %+v", iid, got)
		}
	}
	if sb, err := a.Store.GetSandbox(ctx, task.SandboxID); err != nil || sb.State != cp.StateSuspended || len(a.Sessions.Created) != opened {
		t.Errorf("a sandbox não deveria ser retomada: %+v %v", sb, err)
	}
}

// Não conseguir conferir a lista não é uma recusa: a tarefa volta à espera, com
// o que ela guardava, e começa quando der para conferir.
func TestTarefaEmEsperaSobreviveAFalhaDaConferencia(t *testing.T) {
	a, db := withAccounts(t)
	ctx := context.Background()
	tr := cptest.StartedTask(t, a)
	task := settled(t, a, tr, 7)
	suspend(t, a, task.SandboxID)
	a.Sessions.InputErr = errors.New("sandbox não conectada")
	if err := a.Store.WaitTask(ctx, task.ID, cp.Wait{Pending: "faltou um caso", Detail: ""}); err != nil {
		t.Fatal(err)
	}
	db.Fail("OrganizationRepos")
	next(t, a)
	got := settled(t, a, tr, 7)
	sb, err := a.Store.GetSandbox(ctx, task.SandboxID)
	if err != nil || got.State != cp.TaskWaiting || got.Pending != "faltou um caso" || sb.State != cp.StateSuspended {
		t.Fatalf("deveria voltar à espera: %+v, sandbox %s %v", got, sb.State, err)
	}
	next(t, a) // ainda não é hora de conferir de novo
	if sb, _ := a.Store.GetSandbox(ctx, task.SandboxID); sb.State != cp.StateSuspended {
		t.Fatalf("a sandbox não deveria ser retomada: %s", sb.State)
	}
	db.Fail()
	a.BuildAuto(db, cp.NewAccounts(db, tokens{}, cptest.SCM(a.Commenter))) // um reinício confere na hora
	if err := a.Auto.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	next(t, a)
	if got := settled(t, a, tr, 7); got.State != cp.TaskRunning || got.SandboxID != task.SandboxID {
		t.Fatalf("deveria continuar na mesma sandbox: %+v", got)
	}
}
