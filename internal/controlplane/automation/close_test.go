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
)

func closed(merged bool, author string) automation.CloseInput {
	return automation.CloseInput{Project: "grupo/api", MRIID: 3, Branch: "agent/issue-7", Merged: merged, Author: author}
}

func TestMergeConcluiATarefaELiberaASandbox(t *testing.T) {
	ctx := context.Background()
	a := cptest.SetupAuto(t, cptest.Accounts{Username: "ana"})
	tr := cptest.StartedTask(t, a)
	// Quem faz o merge não precisa poder acionar o agente.
	if err := a.Auto.HandleClose(ctx, tr, closed(true, "bia")); err != nil {
		t.Fatal(err)
	}
	task, _ := a.Store.FindTaskByIssue(ctx, tr.ID, 7)
	if task.State != cp.TaskDone || len(a.Sessions.Inputs) != 0 {
		t.Fatalf("%+v %v", task, a.Sessions.Inputs)
	}

	sweep := func() {
		t.Helper()
		if err := a.Auto.SweepDone(ctx); err != nil {
			t.Fatal(err)
		}
		a.Svc.Wait()
	}
	sweep() // acabou de ter atividade: espera
	if sb, _ := a.Store.GetSandbox(ctx, task.SandboxID); sb.State != cp.StateRunning {
		t.Fatalf("suspendeu cedo demais: %s", sb.State)
	}
	// Negativos só para o teste: põem tudo no passado.
	_ = a.Store.SetLimits(ctx, &cp.Limits{DoneSuspend: -1, DoneKeep: 3600, SandboxesPerUser: 5, NotesPerHour: 5})
	sweep()
	sweep() // suspensa há pouco: fica
	if sb, _ := a.Store.GetSandbox(ctx, task.SandboxID); sb.State != cp.StateSuspended {
		t.Fatalf("deveria estar suspensa: %s", sb.State)
	}

	// Um comentário retoma a tarefa, e a sandbox deixa de ser limpa.
	a.Sessions.InputErr = errors.New("sandbox não conectada")
	note := automation.NoteInput{Project: "grupo/api", IssueIID: 7, Author: "ana", Body: "faltou um caso"}
	if err := a.Auto.HandleNote(ctx, tr, note); err != nil {
		t.Fatal(err)
	}
	a.Auto.Wait()
	a.Sessions.InputErr = nil
	_ = a.Store.SetLimits(ctx, &cp.Limits{DoneSuspend: -1, DoneKeep: -1, SandboxesPerUser: 5, NotesPerHour: 5})
	sweep()
	if sb, _ := a.Store.GetSandbox(ctx, task.SandboxID); sb.State != cp.StateRunning {
		t.Fatalf("tarefa retomada: %s", sb.State)
	}

	// Concluída de novo, sem ninguém voltar: suspende e depois apaga.
	if err := a.Auto.HandleClose(ctx, tr, closed(true, "ana")); err != nil {
		t.Fatal(err)
	}
	sweep()
	// Sem saber se tudo foi enviado, a exclusão espera o aviso.
	sweep()
	if sb, err := a.Store.GetSandbox(ctx, task.SandboxID); err != nil || sb.Work != cp.WorkUnknown || sb.DeleteAt == nil {
		t.Fatalf("deveria ter avisado: %+v %v", sb, err)
	}
	// Com a data prometida, nem o trabalho enviado a antecipa.
	_ = a.Store.SetSandboxWork(ctx, task.SandboxID, cp.WorkClean)
	sweep()
	if sb, err := a.Store.GetSandbox(ctx, task.SandboxID); err != nil || sb.State != cp.StateSuspended {
		t.Fatalf("a data prometida vale: %+v %v", sb, err)
	}
	_ = a.Store.SetSandboxRetention(ctx, task.SandboxID, cp.Retention{})
	sweep()
	if _, err := a.Store.GetSandbox(ctx, task.SandboxID); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("deveria ter sido apagada: %v", err)
	}
	if list, _ := a.Auto.PageTasks(ctx, a.Ana, cp.PageQuery{Limit: 50}); list[0].State != cp.TaskDone {
		t.Fatalf("a tarefa continua concluída: %+v", list[0])
	}
	sweep()
}

func TestInstrucaoEmSessaoVivaRetomaATarefaConcluida(t *testing.T) {
	ctx := context.Background()
	a := cptest.SetupAuto(t, cptest.Accounts{Username: "ana"})
	tr := cptest.StartedTask(t, a)
	_ = a.Auto.HandleClose(ctx, tr, closed(true, "ana"))
	_ = a.Auto.HandleNote(ctx, tr, automation.NoteInput{Project: "grupo/api", IssueIID: 7, Author: "ana", Body: "mais uma coisa"})
	a.Auto.Wait()
	if task, _ := a.Store.FindTaskByIssue(ctx, tr.ID, 7); task.State != cp.TaskRunning {
		t.Fatalf("%+v", task)
	}
}

func TestMRRecusadoAvisaOAgente(t *testing.T) {
	ctx := context.Background()
	a := cptest.SetupAuto(t, cptest.Accounts{Username: "ana"})
	tr := cptest.StartedTask(t, a)
	if err := a.Auto.HandleClose(ctx, tr, closed(false, "visitante")); !errors.Is(err, cp.ErrForbidden) {
		t.Fatalf("recusa de quem não comanda: %v", err)
	}
	if err := a.Auto.HandleClose(ctx, tr, closed(false, "ana")); err != nil {
		t.Fatal(err)
	}
	a.Auto.Wait()
	if len(a.Sessions.Inputs) != 1 || !strings.Contains(a.Sessions.Inputs[0], "fechado sem merge por ana") || !strings.Contains(a.Sessions.Inputs[0], "issue #7") {
		t.Fatalf("%v", a.Sessions.Inputs)
	}
	for _, branch := range []string{"", "outro"} { // fork e MR de uma pessoa
		in := closed(true, "ana")
		in.Branch = branch
		if err := a.Auto.HandleClose(ctx, tr, in); !errors.Is(err, cp.ErrNotFound) {
			t.Fatalf("branch %q: %v", branch, err)
		}
	}
}

func TestLimpezaContinuaAteOFim(t *testing.T) {
	a := cptest.SetupAuto(t, cptest.Accounts{Username: "ana"})
	tr := cptest.StartedTask(t, a)
	_ = a.Auto.HandleClose(context.Background(), tr, closed(true, "ana"))
	_ = a.Store.SetLimits(context.Background(), &cp.Limits{DoneSuspend: -1})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { a.Auto.Watch(ctx, time.Millisecond); close(done) }()
	task, _ := a.Store.FindTaskByIssue(ctx, tr.ID, 7)
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		if sb, _ := a.Store.GetSandbox(ctx, task.SandboxID); sb.State == cp.StateSuspended {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("a sandbox da tarefa concluída não foi suspensa")
		}
	}
	cancel()
	<-done
	a.Svc.Wait()
}

func TestReinicioEncerraTarefasQueAindaAbriam(t *testing.T) {
	ctx := context.Background()
	a := cptest.SetupAuto(t, cptest.Accounts{Username: "ana"})
	tr := cptest.StartedTask(t, a)
	running, _ := a.Store.FindTaskByIssue(ctx, tr.ID, 7)
	orphan := cptest.RunningSandbox(t, a.Env)
	for id, task := range map[string]cp.Task{
		"tsk-sem-sessao": {IssueIID: 8, SandboxID: orphan.ID},
		"tsk-retomada":   {IssueIID: 9, SandboxID: running.SandboxID, Session: "issue-9"},
	} {
		task.ID, task.TriggerID, task.OwnerID, task.State = id, tr.ID, a.Ana.ID, cp.TaskStarting
		if err := a.Store.CreateTask(ctx, task); err != nil {
			t.Fatal(err)
		}
	}
	if err := a.Auto.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	a.Svc.Wait()
	for issue, want := range map[int]string{7: cp.TaskRunning, 8: cp.TaskFailed, 9: cp.TaskFailed} {
		if task, _ := a.Store.FindTaskByIssue(ctx, tr.ID, issue); task.State != want {
			t.Errorf("issue %d: %s, esperado %s", issue, task.State, want)
		}
	}
	if _, err := a.Store.GetSandbox(ctx, orphan.ID); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("a sandbox em que o agente não começou deveria sair: %v", err)
	}
	if _, err := a.Store.GetSandbox(ctx, running.SandboxID); err != nil {
		t.Errorf("a sandbox com trabalho fica: %v", err)
	}
}
