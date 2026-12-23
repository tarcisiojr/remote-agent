package automation_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/automation"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/provider"
)

// full é um ambiente em que a Ana só liga uma sandbox, e ela já está ligada.
func full(t *testing.T) (cptest.AutoEnv, cp.Trigger, cp.Sandbox) {
	t.Helper()
	a := cptest.SetupAuto(t, cptest.Accounts{Username: "ana"})
	oneRunning(t, a)
	tr, _ := cptest.NewTrigger(t, a)
	return a, tr, cptest.RunningSandbox(t, a.Env)
}

func oneRunning(t *testing.T, a cptest.AutoEnv) {
	t.Helper()
	l := a.Svc.DefaultLimits()
	l.RunningPerUser = 1
	if err := a.Store.SetLimits(context.Background(), &l); err != nil {
		t.Fatal(err)
	}
}

func suspend(t *testing.T, a cptest.AutoEnv, id string) {
	t.Helper()
	if _, err := a.Svc.Suspend(context.Background(), a.Ana, id); err != nil {
		t.Fatal(err)
	}
	cptest.WaitState(t, a.Env, id, cp.StateSuspended)
}

func start(t *testing.T, a cptest.AutoEnv, tr cp.Trigger, iid int) cp.Task {
	t.Helper()
	if _, err := a.Auto.StartIssueTask(context.Background(), tr, automation.IssueInput{Project: "grupo/api", IID: iid, Title: "Corrigir o login", Author: "ana"}); err != nil {
		t.Fatal(err)
	}
	return settled(t, a, tr, iid)
}

func settled(t *testing.T, a cptest.AutoEnv, tr cp.Trigger, iid int) cp.Task {
	t.Helper()
	a.Auto.Wait()
	a.Svc.Wait()
	task, err := a.Store.FindTaskByIssue(context.Background(), tr.ID, iid)
	if err != nil {
		t.Fatal(err)
	}
	return task
}

func next(t *testing.T, a cptest.AutoEnv) {
	t.Helper()
	if err := a.Auto.StartWaiting(context.Background()); err != nil {
		t.Fatal(err)
	}
	a.Auto.Wait()
	a.Svc.Wait()
}

func TestTarefaEsperaAVezEComecaSozinha(t *testing.T) {
	ctx := context.Background()
	a, tr, busy := full(t)
	first, second := start(t, a, tr, 1), start(t, a, tr, 2)
	if first.State != cp.TaskWaiting || second.State != cp.TaskWaiting || !strings.Contains(first.Detail, "limite") || first.Pending == "" {
		t.Fatalf("deveriam esperar: %+v %+v", first, second)
	}
	next(t, a)
	if got := settled(t, a, tr, 1); got.State != cp.TaskWaiting {
		t.Fatalf("sem vaga: %+v", got)
	}
	// O que chega enquanto ela espera vai junto quando ela começar.
	if err := a.Auto.HandleNote(ctx, tr, automation.NoteInput{Project: "grupo/api", IssueIID: 1, Author: "ana", Body: "use o Postgres"}); err != nil {
		t.Fatal(err)
	}
	if got := settled(t, a, tr, 1); got.State != cp.TaskWaiting || !strings.Contains(got.Pending, "use o Postgres") {
		t.Fatalf("comentário em espera: %+v", got)
	}
	// Pôr a label de novo não abre outra.
	if _, err := a.Auto.StartIssueTask(ctx, tr, automation.IssueInput{Project: "grupo/api", IID: 1, Author: "ana"}); !errors.Is(err, cp.ErrConflict) {
		t.Fatalf("já está na fila: %v", err)
	}

	suspend(t, a, busy.ID)
	next(t, a)
	got := settled(t, a, tr, 1)
	if got.State != cp.TaskRunning || got.SandboxID == "" || got.Pending != "" {
		t.Fatalf("a primeira da fila começa: %+v", got)
	}
	if cmd := a.Sessions.Created[len(a.Sessions.Created)-1]; !strings.Contains(cmd, "use o Postgres") {
		t.Fatalf("o agente recebe o que chegou na espera: %s", cmd)
	}
	next(t, a)
	if got := settled(t, a, tr, 2); got.State != cp.TaskWaiting {
		t.Fatalf("a vaga já é da primeira: %+v", got)
	}
}

func TestQuemEstaSemVagaNaoTravaOsOutros(t *testing.T) {
	ctx := context.Background()
	a, tr, _ := full(t)
	start(t, a, tr, 1)
	theirs := cp.Trigger{ID: "trg-bia", Provider: cp.ProviderGitLab, OwnerID: a.Bia.ID, RepoURL: tr.RepoURL, Label: tr.Label, Blueprint: tr.Blueprint, PermissionMode: tr.PermissionMode, SecretHash: "h"}
	if err := a.Store.CreateTrigger(ctx, theirs); err != nil {
		t.Fatal(err)
	}
	if err := a.Store.CreateTask(ctx, cp.Task{ID: "tsk-bia", TriggerID: theirs.ID, OwnerID: a.Bia.ID, Project: "grupo/api", IssueIID: 9, Branch: "agent/issue-9", State: cp.TaskStarting}); err != nil {
		t.Fatal(err)
	}
	if err := a.Store.WaitTask(ctx, "tsk-bia", cp.Wait{Pending: "faça", Detail: ""}); err != nil {
		t.Fatal(err)
	}
	next(t, a)
	if got := settled(t, a, theirs, 9); got.State != cp.TaskRunning {
		t.Fatalf("a Bia tem vaga: %+v", got)
	}
	if got := settled(t, a, tr, 1); got.State != cp.TaskWaiting {
		t.Fatalf("a Ana não: %+v", got)
	}
}

func TestReinicioNaoPerdeATarefaEmEspera(t *testing.T) {
	ctx := context.Background()
	a, tr, busy := full(t)
	task := start(t, a, tr, 1)
	// O processo cai logo depois de tirar a tarefa da fila.
	if _, err := a.Store.StartWaiting(ctx, task.ID); err != nil {
		t.Fatal(err)
	}
	a.BuildAuto(a.Store, cptest.Accounts{Username: "ana"})
	if err := a.Auto.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	if got := settled(t, a, tr, 1); got.State != cp.TaskWaiting || got.Pending != task.Pending {
		t.Fatalf("deveria voltar à fila: %+v", got)
	}
	suspend(t, a, busy.ID)
	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { a.Auto.Watch(runCtx, time.Millisecond); close(done) }()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		if got, _ := a.Store.FindTaskByIssue(ctx, tr.ID, 1); got.State == cp.TaskRunning {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("a tarefa não começou")
		}
	}
	cancel()
	<-done
}

func TestComentarioEsperaVagaParaReabrirASandbox(t *testing.T) {
	ctx := context.Background()
	a := cptest.SetupAuto(t, cptest.Accounts{Username: "ana"})
	tr := cptest.StartedTask(t, a)
	task := settled(t, a, tr, 7)
	suspend(t, a, task.SandboxID)
	oneRunning(t, a)
	other := cptest.RunningSandbox(t, a.Env)
	a.Sessions.InputErr = errors.New("sandbox não conectada")
	if err := a.Auto.HandleNote(ctx, tr, automation.NoteInput{Project: "grupo/api", IssueIID: 7, Author: "ana", Body: "faltou um caso"}); err != nil {
		t.Fatal(err)
	}
	if got := settled(t, a, tr, 7); got.State != cp.TaskWaiting || got.SandboxID != task.SandboxID {
		t.Fatalf("espera com a sandbox dela: %+v", got)
	}
	suspend(t, a, other.ID)
	next(t, a)
	got := settled(t, a, tr, 7)
	if got.State != cp.TaskRunning || got.SandboxID != task.SandboxID {
		t.Fatalf("continua na mesma sandbox: %+v", got)
	}
}

func TestSandboxApagadaEnquantoATarefaEsperava(t *testing.T) {
	ctx := context.Background()
	a := cptest.SetupAuto(t, cptest.Accounts{Username: "ana"})
	tr := cptest.StartedTask(t, a)
	task := settled(t, a, tr, 7)
	if err := a.Store.WaitTask(ctx, task.ID, cp.Wait{Pending: "faltou um caso", Detail: ""}); err != nil {
		t.Fatal(err)
	}
	if err := a.Svc.Delete(ctx, a.Ana, task.SandboxID); err != nil {
		t.Fatal(err)
	}
	a.Svc.Wait()
	next(t, a)
	got := settled(t, a, tr, 7)
	if got.State != cp.TaskRunning || got.SandboxID == task.SandboxID {
		t.Fatalf("recomeça em outra: %+v", got)
	}
	if cmd := a.Sessions.Created[len(a.Sessions.Created)-1]; !strings.Contains(cmd, "faltou um caso") || !strings.Contains(cmd, "foi apagada com a conversa") {
		t.Fatalf("o agente sabe o que houve: %s", cmd)
	}
}

func TestReservaNaoTomaAVagaDaPessoa(t *testing.T) {
	a, tr, _ := full(t)
	setWarm(t, a, tr.ID, 1)
	if err := a.Auto.KeepWarm(context.Background()); err != nil {
		t.Fatalf("sem vaga a reserva só espera: %v", err)
	}
	if got := pooled(t, a, tr.ID); len(got) != 0 {
		t.Fatalf("%+v", got)
	}
}

// Só uma pessoa pode conferir o que há no volume: o comentário não a retoma.
func TestComentarioNaoRetomaSandboxComVolumeEmDuvida(t *testing.T) {
	ctx := context.Background()
	a := cptest.SetupAuto(t, cptest.Accounts{Username: "ana"})
	tr := cptest.StartedTask(t, a)
	task := settled(t, a, tr, 7)
	suspend(t, a, task.SandboxID)
	a.Sessions.InputErr = errors.New("sandbox não conectada")
	a.Prov.Fail["start"] = provider.ErrVolumeDoubt
	if _, err := a.Svc.Resume(ctx, a.Ana, task.SandboxID); err != nil {
		t.Fatal(err)
	}
	cptest.WaitState(t, a.Env, task.SandboxID, cp.StateFailed)
	delete(a.Prov.Fail, "start") // a tentativa seguinte aceitaria o volume

	comment := func() cp.Task {
		t.Helper()
		if err := a.Auto.HandleNote(ctx, tr, automation.NoteInput{Project: "grupo/api", IssueIID: 7, Author: "ana", Body: "continue"}); err != nil {
			t.Fatal(err)
		}
		return settled(t, a, tr, 7)
	}
	for range 2 {
		if got := comment(); got.State != cp.TaskFailed || !strings.Contains(got.Detail, "conferir o workspace") {
			t.Fatalf("a tarefa precisa dizer o que espera: %+v", got)
		}
		cptest.WaitState(t, a.Env, task.SandboxID, cp.StateFailed)
	}
	// A pessoa a retoma, e o comentário chega antes de ela ligar.
	if err := a.Store.ResumeSandbox(ctx, task.SandboxID, cp.StateFailed, 0); err != nil {
		t.Fatal(err)
	}
	time.AfterFunc(20*time.Millisecond, func() {
		if err := a.Store.UpdateSandbox(ctx, task.SandboxID, cp.StateResuming, cp.StateRunning, "", ""); err != nil {
			t.Error(err)
		}
	})
	if got := comment(); got.State != cp.TaskRunning || got.SandboxID != task.SandboxID {
		t.Errorf("retomada pela pessoa, a tarefa continua nela: %+v", got)
	}
}
