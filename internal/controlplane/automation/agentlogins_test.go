package automation_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"remote-agents/internal/agenttoken"
	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/automation"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/protocol"
)

// Sem ninguém olhando, a tarefa não espera a resposta: ela termina, com o motivo.
func TestTarefaTerminaSeOLoginMudouDeConta(t *testing.T) {
	ctx := context.Background()
	a := cptest.SetupAuto(t, cptest.Accounts{Username: "ana"})
	tr, _ := cptest.NewTrigger(t, a)
	a.Prov.SetLogin(a.Ana.ID, "claude", "org-a")
	cptest.RunningSandbox(t, a.Env)
	a.Prov.SetLogin(a.Ana.ID, "claude", "org-b")
	if _, err := a.Auto.StartIssueTask(ctx, tr, automation.IssueInput{Project: "grupo/api", IID: 7, Author: "ana", Title: "Corrigir login"}); err != nil {
		t.Fatal(err)
	}
	a.Auto.Wait()
	task, err := a.Store.FindTaskByIssue(ctx, tr.ID, 7)
	if err != nil || task.State != cp.TaskFailed || !strings.Contains(task.Detail, "mudou de conta") || strings.Contains(task.Detail, "org-") {
		t.Errorf("a tarefa: %+v %v", task, err)
	}
}

// A troca de sandbox recusada pelo login nem para a de antes: o trabalho segue na sessão dela.
func TestTrocaRecusadaPeloLoginNaoDerrubaATarefa(t *testing.T) {
	ctx := context.Background()
	for name, c := range map[string]struct {
		prepare func(cptest.AutoEnv)
		want    string
	}{
		"mudou de conta":   {func(a cptest.AutoEnv) { a.Prov.SetLogin(a.Ana.ID, "claude", "org-b") }, "mudou de conta"},
		"não deu para ler": {func(a cptest.AutoEnv) { a.Prov.Fail["logins"] = errors.New("nó cheio") }, "não deu para conferir"},
	} {
		t.Run(name, func(t *testing.T) {
			a := liveSessions(t, "issue-7", "outra")
			a.Prov.SetLogin(a.Ana.ID, "claude", "org-a")
			tr, task := runningTask(t, a)
			a.Sessions.Open = map[string]bool{task.SandboxID + "|issue-7": true}
			created, calls := len(a.Sessions.Created), len(a.Prov.Calls)
			c.prepare(a)
			if _, err := a.Auto.MoveSandbox(ctx, task.SandboxID, "", "maior", "preciso de Docker"); err != nil {
				t.Fatal(err)
			}
			a.Svc.Wait()
			a.Auto.Wait()
			got, _ := a.Store.FindTaskByIssue(ctx, tr.ID, 7)
			if got.State != cp.TaskRunning || got.SandboxID != task.SandboxID || got.Session != "issue-7" || got.Detail != "" {
				t.Errorf("a tarefa segue: %+v", got)
			}
			if len(a.Sessions.Created) != created || len(a.Prov.Calls) != calls {
				t.Errorf("nada para, liga ou abre: %v %v", a.Sessions.Created[created:], a.Prov.Calls[calls:])
			}
			if in := a.Sessions.Inputs; len(in) != 1 || !strings.HasPrefix(in[0], task.SandboxID+"|issue-7|A troca de sandbox falhou") || !strings.Contains(in[0], c.want) {
				t.Errorf("o aviso, na sessão que existe: %v", in)
			}
		})
	}
}

func TestTrocaRecusadaForaDeTarefaAvisaQuemPediu(t *testing.T) {
	ctx := context.Background()
	for name, c := range map[string]struct {
		open   []string
		asking string
		want   string
	}{
		"a que pediu":                {[]string{"s1", "s2"}, "s2", "s2"},
		"só há uma":                  {[]string{"s1"}, "", "s1"},
		"não se sabe qual":           {[]string{"s1", "s2"}, "", ""},
		"a que pediu já se encerrou": {[]string{"s1", "s2"}, "s3", ""},
	} {
		t.Run(name, func(t *testing.T) {
			a := liveSessions(t, c.open...)
			a.Prov.SetLogin(a.Ana.ID, "claude", "org-a")
			sb := cptest.RunningSandbox(t, a.Env)
			a.Prov.SetLogin(a.Ana.ID, "claude", "org-b")
			if _, err := a.Auto.MoveSandbox(ctx, sb.ID, c.asking, "maior", "preciso de Docker"); err != nil {
				t.Fatal(err)
			}
			a.Svc.Wait()
			a.Auto.Wait()
			if len(a.Sessions.Created) != 0 {
				t.Errorf("nenhuma sessão nova: %v", a.Sessions.Created)
			}
			in := a.Sessions.Inputs
			if c.want == "" && len(in) != 0 || c.want != "" && (len(in) != 1 || !strings.HasPrefix(in[0], sb.ID+"|"+c.want+"|")) {
				t.Errorf("aviso: %v", in)
			}
		})
	}
}

// Trocado o login depois de a sandbox parar, nada mais liga: a tarefa termina com o motivo.
func TestTrocaComOLoginMudadoNoMeioTerminaATarefa(t *testing.T) {
	ctx := context.Background()
	a := liveSessions(t, "issue-7")
	a.Prov.SetLogin(a.Ana.ID, "claude", "org-a")
	tr, task := runningTask(t, a)
	a.Prov.Hook = func(call string) {
		if strings.HasPrefix(call, "stop ") {
			a.Prov.SetLogin(a.Ana.ID, "claude", "org-b")
		}
	}
	if _, err := a.Auto.MoveSandbox(ctx, task.SandboxID, "", "maior", "preciso de Docker"); err != nil {
		t.Fatal(err)
	}
	a.Svc.Wait()
	a.Auto.Wait()
	if got, _ := a.Store.FindTaskByIssue(ctx, tr.ID, 7); got.State != cp.TaskFailed || !strings.Contains(got.Detail, "mudou de conta") {
		t.Errorf("%+v", got)
	}
}

// liveSessions é a automação com o blueprint maior e estas sessões abertas em cada sandbox.
func liveSessions(t *testing.T, names ...string) cptest.AutoEnv {
	t.Helper()
	a := cptest.SetupAuto(t, cptest.Accounts{Username: "ana"})
	var open []protocol.SessionInfo
	for _, name := range names {
		open = append(open, protocol.SessionInfo{Name: name})
	}
	a.Build(cp.Config{AgentKeys: agenttoken.Keys{Current: cptest.Key}, MaxPerUser: 5}, a.Store, a.Prov, cptest.LiveAll{Store: a.Store, Sessions: open}, nil)
	a.BuildAuto(a.Store, cptest.Accounts{Username: "ana"})
	bigger(t, a)
	return a
}

func TestRevisaoTerminaSeOLoginMudouDeConta(t *testing.T) {
	e := setupReview(t, cp.TriggerReview{})
	e.Prov.SetLogin(e.Ana.ID, "claude", "org-a")
	cptest.RunningSandbox(t, e.Env)
	e.Prov.SetLogin(e.Ana.ID, "claude", "org-b")
	e.open("c1111111aaaa")
	e.state(cp.ReviewFailed, "mudou de conta")
	if len(e.reviewers()) != 0 {
		t.Error("a sandbox ficou")
	}
}
