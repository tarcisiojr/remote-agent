package automation_test

import (
	"context"
	"strings"
	"testing"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/automation"
	"remote-agents/internal/controlplane/cptest"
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
