package controlplane_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/scm"
)

func TestAgenteComentaSoNaPropriaIssue(t *testing.T) {
	a := setupAuto(t, fakeAccounts{username: "ana"})
	ctx := context.Background()
	tr := startedTask(t, a)
	task, _ := a.store.FindTaskByIssue(ctx, tr.ID, 7)
	if _, err := a.auto.CommentIssue(ctx, task.SandboxID, " Resposta "); err != nil {
		t.Fatal(err)
	}
	if got := a.commenter.comments; len(got) != 1 || got[0] != "grupo/api#7!Resposta\n\n<!-- remote-agents -->" {
		t.Fatalf("comentários: %v", got)
	}
	for _, text := range []string{"", strings.Repeat("x", 20001)} {
		if _, err := a.auto.CommentIssue(ctx, task.SandboxID, text); !errors.Is(err, cp.ErrInvalidInput) {
			t.Errorf("%.20q: %v", text, err)
		}
	}
	if _, err := a.auto.CommentIssue(ctx, task.SandboxID, "recusado"); err == nil {
		t.Error("a recusa do servidor precisa chegar ao agente")
	}
	other, err := a.svc.CreateSandbox(ctx, a.ana, cp.CreateSandboxRequest{Blueprint: "linux-claude"})
	if err != nil {
		t.Fatal(err)
	}
	a.svc.Wait()
	for _, id := range []string{other.ID, "sbx-nada"} {
		if _, err := a.auto.CommentIssue(ctx, id, "oi"); !errors.Is(err, cp.ErrNotFound) {
			t.Errorf("%s: %v", id, err)
		}
	}
	closed := scm.IssueChange{State: scm.IssueClosed, AddLabels: []string{"feito"}}
	if _, err := a.auto.UpdateIssue(ctx, task.SandboxID, closed); err != nil || a.commenter.comments[1] != "grupo/api#7!{State:closed AddLabels:[feito] RemoveLabels:[]}" {
		t.Fatalf("%v %v", a.commenter.comments, err)
	}
	for _, bad := range []scm.IssueChange{{}, {State: "apagada"}, {AddLabels: []string{"<x>"}}} {
		if _, err := a.auto.UpdateIssue(ctx, task.SandboxID, bad); !errors.Is(err, cp.ErrInvalidInput) {
			t.Errorf("%+v: %v", bad, err)
		}
	}
	if _, err := a.auto.UpdateIssue(ctx, task.SandboxID, scm.IssueChange{State: scm.IssueOpen}); err == nil || !strings.Contains(err.Error(), "permissão Issues") {
		t.Errorf("o agente precisa saber que falta permissão: %v", err)
	}
	for range 26 {
		_, _ = a.auto.CommentIssue(ctx, task.SandboxID, "oi")
	}
	if _, err := a.auto.CommentIssue(ctx, task.SandboxID, "demais"); !errors.Is(err, cp.ErrConflict) {
		t.Errorf("limite: %v", err)
	}
}

func TestComentarioNaIssueContinuaATarefa(t *testing.T) {
	a := setupAuto(t, fakeAccounts{username: "ana"})
	tr := startedTask(t, a)
	for _, iid := range []int{7, 99} { // a 99 não tem tarefa
		err := a.auto.HandleNote(context.Background(), tr, cp.NoteInput{Project: "grupo/api", IssueIID: iid, Author: "ana", Body: "/agent siga"})
		if iid == 7 && err != nil || iid == 99 && !errors.Is(err, cp.ErrNoteIgnored) {
			t.Fatal(iid, err)
		}
	}
	a.auto.Wait()
	if len(a.sessions.inputs) != 1 || len(a.commenter.comments) != 1 || !strings.HasPrefix(a.commenter.comments[0], "grupo/api#7!Recebido.") {
		t.Fatalf("%v %v", a.sessions.inputs, a.commenter.comments)
	}
}

func TestComentarioRecomecaATarefaSemSandbox(t *testing.T) {
	ctx := context.Background()
	a := setupAuto(t, fakeAccounts{username: "ana"})
	tr := startedTask(t, a)
	first, _ := a.store.FindTaskByIssue(ctx, tr.ID, 7)
	again := cp.IssueInput{Project: "grupo/api", IID: 7, Title: "x", Author: "ana"}
	if _, err := a.auto.StartIssueTask(ctx, tr, again); !errors.Is(err, cp.ErrConflict) {
		t.Fatalf("com a sandbox viva, a label não recomeça: %v", err)
	}
	drop := func(id string) {
		t.Helper()
		if err := a.svc.Delete(ctx, a.ana, id); err != nil {
			t.Fatal(err)
		}
		a.svc.Wait()
	}
	drop(first.SandboxID)
	if tasks, err := a.auto.ListTasks(ctx, a.ana); err != nil || tasks[0].State != cp.TaskStopped {
		t.Fatalf("%+v %v", tasks, err)
	}

	// Dois comentários seguidos abrem uma sandbox só.
	a.sessions.inputErr = errors.New("sessão não encontrada")
	note := cp.NoteInput{Project: "grupo/api", IssueIID: 7, Author: "ana", Body: "O que a ferramenta faz?", Description: "descrição da issue"}
	if err := a.auto.HandleNote(ctx, tr, note); err != nil {
		t.Fatal(err)
	}
	a.auto.Wait()
	a.sessions.inputErr = nil
	if err := a.auto.HandleNote(ctx, tr, note); err != nil {
		t.Fatal(err)
	}
	a.auto.Wait()
	second, _ := a.store.FindTaskByIssue(ctx, tr.ID, 7)
	if second.ID != first.ID || second.SandboxID == first.SandboxID || second.State != cp.TaskRunning || len(a.sessions.created) != 2 {
		t.Fatalf("%+v %v", second, a.sessions.created)
	}
	for _, want := range []string{"O que a ferramenta faz?", "descrição da issue", "foi apagada com a conversa", "--session-id="} {
		if !strings.Contains(a.sessions.created[1], want) {
			t.Errorf("falta %q em %s", want, a.sessions.created[1])
		}
	}

	drop(second.SandboxID)
	if _, err := a.auto.StartIssueTask(ctx, tr, again); err != nil {
		t.Fatalf("a label de novo recomeça: %v", err)
	}
	a.auto.Wait()
	if third, _ := a.store.FindTaskByIssue(ctx, tr.ID, 7); third.State != cp.TaskRunning || third.SandboxID == second.SandboxID {
		t.Fatalf("%+v", third)
	}
}

func TestConversaEmLacoTemLimite(t *testing.T) {
	a := setupAuto(t, fakeAccounts{username: "ana"})
	tr := startedTask(t, a)
	note := cp.NoteInput{Project: "grupo/api", IssueIID: 7, Author: "ana", Body: "oi"}
	for range 30 {
		if err := a.auto.HandleNote(context.Background(), tr, note); err != nil {
			t.Fatal(err)
		}
	}
	if err := a.auto.HandleNote(context.Background(), tr, note); !errors.Is(err, cp.ErrNoteIgnored) {
		t.Fatalf("%v", err)
	}
	a.auto.Wait()
}

func TestRecomecoDeTarefaDeFerramenta(t *testing.T) {
	got := cp.RestartPrompt(cp.Trigger{}, cp.Task{Title: "CPU alta", Project: "Alertas", Branch: "agent/evento-1"}, cp.IssueInput{}, "Novo comentário")
	if !strings.Contains(got, "CPU alta") || !strings.Contains(got, "agent/evento-1") || strings.Contains(got, "issue #0") {
		t.Fatal(got)
	}
}
