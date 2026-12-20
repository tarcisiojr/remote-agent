package automation_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"remote-agents/internal/controlplane/cptest"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/automation"
	"remote-agents/internal/controlplane/blueprints"
	"remote-agents/internal/controlplane/storetest"
)

func TestTarefaRegistraPorQueFalhou(t *testing.T) {
	ctx := context.Background()
	for what, c := range map[string]struct {
		prepare func(cptest.AutoEnv, *storetest.Faulty)
		want    string
	}{
		"sandbox não criada":  {func(_ cptest.AutoEnv, db *storetest.Faulty) { db.Fail("CreateSandbox") }, "criando a sandbox"},
		"banco cai na espera": {func(_ cptest.AutoEnv, db *storetest.Faulty) { db.Fail("UpdateSandbox") }, "não ficou pronta a tempo"},
	} {
		a, db := cptest.SetupFaulty(t, nil)
		tr, _ := cptest.NewTrigger(t, a)
		c.prepare(a, db)
		if _, err := a.Auto.StartIssueTask(ctx, tr, automation.IssueInput{Project: "g/p", IID: 1, Author: "ana"}); err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		a.Auto.Wait()
		a.Svc.Wait()
		task, _ := a.Store.FindTaskByIssue(ctx, tr.ID, 1)
		if task.State != cp.TaskFailed || !strings.Contains(task.Detail, c.want) {
			t.Errorf("%s: %+v", what, task)
		}
	}
}

func TestInstrucaoQueNaoPodeSerEntregue(t *testing.T) {
	ctx := context.Background()
	a, db := cptest.SetupFaulty(t, nil)
	tr := cptest.StartedTask(t, a)
	note := automation.NoteInput{Project: "grupo/api", SourceBranch: "agent/issue-7", Author: "ana", Body: "/agent continue"}
	a.Sessions.InputErr = errors.New("sessão encerrada")
	for _, method := range []string{"FindTaskByBranch", "GetUser"} {
		db.Fail(method)
		if err := a.Auto.HandleNote(ctx, tr, note); !errors.Is(err, storetest.ErrInjected) {
			t.Errorf("%s: %v", method, err)
		}
	}
	db.Fail()
	a.Sessions.CreateErr = errors.New("relay fora")
	for i, want := range []string{"relay fora", storetest.ErrInjected.Error()} {
		if i == 1 {
			db.Fail("GetSandbox")
		}
		if err := a.Auto.HandleNote(ctx, tr, note); err != nil {
			t.Fatal(err)
		}
		a.Auto.Wait()
		task, _ := a.Store.FindTaskByIssue(ctx, tr.ID, 7)
		if task.State != cp.TaskFailed || !strings.Contains(task.Detail, want) {
			t.Errorf("%s: %+v", want, task)
		}
		if got := a.Commenter.Comments; len(got) != i+1 || !strings.Contains(got[i], "Não consegui") || strings.Contains(got[i], want) {
			t.Fatalf("quem comentou precisa saber, sem os detalhes: %v", got)
		}
	}
}

func TestDescricaoTruncadaNaoQuebraAcentos(t *testing.T) {
	got := automation.IssuePrompt(automation.IssueInput{Description: "x" + strings.Repeat("ç", 4000)}, "b", "")
	if strings.ToValidUTF8(got, "") != got || !strings.Contains(got, "descrição truncada") {
		t.Fatal("o corte deveria respeitar os caracteres")
	}
}

func TestTarefaUsaOPadraoSeOBlueprintDoAgenteNaoSobe(t *testing.T) {
	a := cptest.SetupAuto(t, cptest.Accounts{Username: "ana"})
	ctx := context.Background()
	tr, _, err := a.Auto.CreateTrigger(ctx, a.Ana, automation.CreateTriggerRequest{RepoURL: "https://gitlab.com/g/api.git", Blueprint: cp.AutoBlueprint})
	if err != nil {
		t.Fatal(err)
	}
	sb := cptest.RunningSandboxOn(t, a.Env, a.Ana, "https://gitlab.com/g/api.git")
	bp, err := a.Blueprints.AgentCreate(ctx, sb.ID, blueprints.SaveRequest{Name: "Quebrado"})
	if err != nil {
		t.Fatal(err)
	}
	a.Prov.Fail["template"] = errors.New("volume corrompido")
	if _, err := a.Auto.StartIssueTask(ctx, tr, automation.IssueInput{Project: "g/api", IID: 1, Author: "ana", Title: "x"}); err != nil {
		t.Fatal(err)
	}
	a.Auto.Wait()
	task, err := a.Store.FindTaskByIssue(ctx, tr.ID, 1)
	if err != nil || task.State != cp.TaskRunning {
		t.Fatalf("a tarefa deveria rodar no padrão: %+v %v", task, err)
	}
	if got, _ := a.Store.GetSandbox(ctx, task.SandboxID); got.Blueprint != "linux-claude" {
		t.Fatalf("blueprint: %q", got.Blueprint)
	}
	if got, _ := a.Store.RepoBlueprint(ctx, a.Ana.ID, cp.RepoKey("https://gitlab.com/g/api.git")); got != bp.ID {
		t.Fatalf("uma falha não apaga a escolha: %q", got)
	}
}
