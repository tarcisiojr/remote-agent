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
	if got := a.commenter.comments; len(got) != 1 || got[0] != "grupo/api#7!Resposta" {
		t.Fatalf("comentários: %v", got)
	}
	for _, text := range []string{"", "/agent faça mais", strings.Repeat("x", 20001)} {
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
		if err != nil {
			t.Fatal(err)
		}
	}
	if len(a.sessions.inputs) != 1 || len(a.commenter.comments) != 1 || !strings.HasPrefix(a.commenter.comments[0], "grupo/api#7!Instrução recebida") {
		t.Fatalf("%v %v", a.sessions.inputs, a.commenter.comments)
	}
}
