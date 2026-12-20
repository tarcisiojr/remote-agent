package controlplane_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
)

func closed(merged bool, author string) cp.CloseInput {
	return cp.CloseInput{Project: "grupo/api", MRIID: 3, Branch: "agent/issue-7", Merged: merged, Author: author}
}

func TestMergeConcluiATarefaELiberaASandbox(t *testing.T) {
	ctx := context.Background()
	a := setupAuto(t, fakeAccounts{username: "ana"})
	tr := startedTask(t, a)
	// Quem faz o merge não precisa poder acionar o agente.
	if err := a.auto.HandleClose(ctx, tr, closed(true, "bia")); err != nil {
		t.Fatal(err)
	}
	task, _ := a.store.FindTaskByIssue(ctx, tr.ID, 7)
	if task.State != cp.TaskDone || len(a.sessions.inputs) != 0 {
		t.Fatalf("%+v %v", task, a.sessions.inputs)
	}

	sweep := func() {
		t.Helper()
		if err := a.auto.SweepDone(ctx); err != nil {
			t.Fatal(err)
		}
		a.svc.Wait()
	}
	sweep() // acabou de ter atividade: espera
	if sb, _ := a.store.GetSandbox(ctx, task.SandboxID); sb.State != cp.StateRunning {
		t.Fatalf("suspendeu cedo demais: %s", sb.State)
	}
	// Negativos só para o teste: põem tudo no passado.
	_ = a.store.SetLimits(ctx, &cp.Limits{DoneSuspend: -1, DoneKeep: 3600, SandboxesPerUser: 5, NotesPerHour: 5})
	sweep()
	sweep() // suspensa há pouco: fica
	if sb, _ := a.store.GetSandbox(ctx, task.SandboxID); sb.State != cp.StateSuspended {
		t.Fatalf("deveria estar suspensa: %s", sb.State)
	}

	// Um comentário retoma a tarefa, e a sandbox deixa de ser limpa.
	a.sessions.inputErr = errors.New("sandbox não conectada")
	note := cp.NoteInput{Project: "grupo/api", IssueIID: 7, Author: "ana", Body: "faltou um caso"}
	if err := a.auto.HandleNote(ctx, tr, note); err != nil {
		t.Fatal(err)
	}
	a.auto.Wait()
	a.sessions.inputErr = nil
	_ = a.store.SetLimits(ctx, &cp.Limits{DoneSuspend: -1, DoneKeep: -1, SandboxesPerUser: 5, NotesPerHour: 5})
	sweep()
	if sb, _ := a.store.GetSandbox(ctx, task.SandboxID); sb.State != cp.StateRunning {
		t.Fatalf("tarefa retomada: %s", sb.State)
	}

	// Concluída de novo, sem ninguém voltar: suspende e depois apaga.
	if err := a.auto.HandleClose(ctx, tr, closed(true, "ana")); err != nil {
		t.Fatal(err)
	}
	sweep()
	sweep()
	if _, err := a.store.GetSandbox(ctx, task.SandboxID); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("deveria ter sido apagada: %v", err)
	}
	if list, _ := a.auto.PageTasks(ctx, a.ana, cp.PageQuery{Limit: 50}); list[0].State != cp.TaskDone {
		t.Fatalf("a tarefa continua concluída: %+v", list[0])
	}
	sweep()
}

func TestInstrucaoEmSessaoVivaRetomaATarefaConcluida(t *testing.T) {
	ctx := context.Background()
	a := setupAuto(t, fakeAccounts{username: "ana"})
	tr := startedTask(t, a)
	_ = a.auto.HandleClose(ctx, tr, closed(true, "ana"))
	_ = a.auto.HandleNote(ctx, tr, cp.NoteInput{Project: "grupo/api", IssueIID: 7, Author: "ana", Body: "mais uma coisa"})
	a.auto.Wait()
	if task, _ := a.store.FindTaskByIssue(ctx, tr.ID, 7); task.State != cp.TaskRunning {
		t.Fatalf("%+v", task)
	}
}

func TestMRRecusadoAvisaOAgente(t *testing.T) {
	ctx := context.Background()
	a := setupAuto(t, fakeAccounts{username: "ana"})
	tr := startedTask(t, a)
	if err := a.auto.HandleClose(ctx, tr, closed(false, "visitante")); !errors.Is(err, cp.ErrForbidden) {
		t.Fatalf("recusa de quem não comanda: %v", err)
	}
	if err := a.auto.HandleClose(ctx, tr, closed(false, "ana")); err != nil {
		t.Fatal(err)
	}
	a.auto.Wait()
	if len(a.sessions.inputs) != 1 || !strings.Contains(a.sessions.inputs[0], "fechado sem merge por ana") || !strings.Contains(a.sessions.inputs[0], "issue #7") {
		t.Fatalf("%v", a.sessions.inputs)
	}
	for _, branch := range []string{"", "outro"} { // fork e MR de uma pessoa
		in := closed(true, "ana")
		in.Branch = branch
		if err := a.auto.HandleClose(ctx, tr, in); !errors.Is(err, cp.ErrNotFound) {
			t.Fatalf("branch %q: %v", branch, err)
		}
	}
}

func TestLimpezaContinuaAteOFim(t *testing.T) {
	a := setupAuto(t, fakeAccounts{username: "ana"})
	tr := startedTask(t, a)
	_ = a.auto.HandleClose(context.Background(), tr, closed(true, "ana"))
	_ = a.store.SetLimits(context.Background(), &cp.Limits{DoneSuspend: -1})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { a.auto.Watch(ctx, time.Millisecond); close(done) }()
	task, _ := a.store.FindTaskByIssue(ctx, tr.ID, 7)
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		if sb, _ := a.store.GetSandbox(ctx, task.SandboxID); sb.State == cp.StateSuspended {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("a sandbox da tarefa concluída não foi suspensa")
		}
	}
	cancel()
	<-done
	a.svc.Wait()
}
