package storetest

import (
	"context"
	"errors"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/scm"
)

func testFixes(t *testing.T, s cp.Store) {
	ctx := context.Background()
	ana, err := s.UpsertUser(ctx, cp.User{Subject: "a", Email: "a@x.com", Name: "Ana", Role: cp.RoleDev})
	if err != nil {
		t.Fatal(err)
	}
	for i, tr := range []cp.Trigger{{ID: "trg-1", Fix: &cp.TriggerFix{Attempts: 3}}, {ID: "trg-2"}} {
		tr.Provider, tr.OwnerID, tr.RepoURL, tr.Blueprint, tr.PermissionMode = cp.ProviderGitLab, ana.ID, "https://git.example.com/acme/api", "linux", "auto"
		if err := s.CreateTrigger(ctx, tr); err != nil {
			t.Fatal(err)
		}
		task := cp.Task{ID: "tsk-" + tr.ID, TriggerID: tr.ID, OwnerID: ana.ID, Project: "acme/api", IssueIID: 40 + i, Branch: "agent/issue-1", State: cp.TaskRunning}
		if err := s.CreateTask(ctx, task); err != nil {
			t.Fatal(err)
		}
	}
	testTriggerFix(t, s)
	if task, err := s.GetTask(ctx, "tsk-trg-2"); err != nil || task.TriggerID != "trg-2" || task.IssueIID != 41 {
		t.Errorf("GetTask: %+v %v", task, err)
	}
	if _, err := s.GetTask(ctx, "tsk-404"); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("tarefa inexistente: %v", err)
	}

	now := time.Now().UTC().Truncate(time.Millisecond)
	later := now.Add(time.Hour)
	f := cp.ChangeFix{ID: "fix-1", TaskID: "tsk-trg-1", IID: 7, Branch: "agent/issue-1", State: cp.FixWatching, CheckAt: &later}
	if f.Version, err = s.PutFix(ctx, f); err != nil || f.Version != 1 {
		t.Fatalf("PutFix: %d %v", f.Version, err)
	}
	twin := f
	twin.ID, twin.Version = "fix-2", 0
	if _, err := s.PutFix(ctx, twin); !errors.Is(err, cp.ErrConflict) {
		t.Errorf("o mesmo MR duas vezes na tarefa: %v", err)
	}
	twin.TaskID = "tsk-404"
	if _, err := s.PutFix(ctx, twin); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("tarefa inexistente: %v", err)
	}
	f.State, f.Attempts = cp.FixSending, 1
	f.FixData = cp.FixData{URL: "u", Head: "c2", HeadAt: now, FixMark: cp.FixMark{Handled: "c1", Failure: "x", Pipeline: "p"}, Undo: &cp.FixMark{Handled: "c0"}, Detail: "d", Jobs: []scm.FailedJob{{ID: "9", Name: "lint", Step: "go vet"}}}
	if v, err := s.PutFix(ctx, f); err != nil || v != 2 {
		t.Fatalf("segunda gravação: %d %v", v, err)
	}
	if _, err := s.PutFix(ctx, f); !errors.Is(err, cp.ErrConflict) {
		t.Errorf("quem leu antes não grava por cima: %v", err)
	}
	got, err := s.GetFix(ctx, "fix-1")
	if err != nil || got.TaskID != "tsk-trg-1" || got.IID != 7 || got.Attempts != 1 || got.State != cp.FixSending || !got.CheckAt.Equal(later) || got.Version != 2 ||
		got.Jobs[0].Step != "go vet" || got.Handled != "c1" || got.Undo.Handled != "c0" || !got.HeadAt.Equal(now) || got.CreatedAt.IsZero() {
		t.Fatalf("GetFix: %+v %v", got, err)
	}
	gone := got
	gone.ID = "fix-404"
	if _, err := s.PutFix(ctx, gone); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("apagado: %v", err)
	}
	testFixQueue(t, s, got, now)
}

func testTriggerFix(t *testing.T, s cp.Store) {
	ctx := context.Background()
	if got, _ := s.GetTrigger(ctx, "trg-1"); got.Fix == nil || got.Fix.Attempts != 3 {
		t.Fatalf("a correção da criação: %+v", got.Fix)
	}
	if err := s.SetTriggerFix(ctx, "trg-1", nil); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.GetTrigger(ctx, "trg-1"); got.Fix != nil {
		t.Errorf("desligada: %+v", got.Fix)
	}
	if err := s.SetTriggerFix(ctx, "trg-1", &cp.TriggerFix{Attempts: 2}); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.GetTrigger(ctx, "trg-1"); got.Fix == nil || got.Fix.Attempts != 2 {
		t.Errorf("ligada: %+v", got.Fix)
	}
	if err := s.SetTriggerFix(ctx, "trg-404", nil); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("gatilho inexistente: %v", err)
	}
}

func testFixQueue(t *testing.T, s cp.Store, f cp.ChangeFix, now time.Time) {
	ctx := context.Background()
	if list, err := s.SendingFixes(ctx); err != nil || len(list) != 1 || list[0].ID != f.ID {
		t.Errorf("SendingFixes: %+v %v", list, err)
	}
	if n, err := s.WakeFixes(ctx, "trg-1", f.Branch, now); err != nil || n != 0 {
		t.Errorf("o aviso a caminho não é acordado: %d %v", n, err)
	}
	var err error
	f.State = cp.FixWorking
	if f.Version, err = s.PutFix(ctx, f); err != nil {
		t.Fatal(err)
	}
	if due, err := s.DueFixes(ctx, now, 10); err != nil || len(due) != 0 {
		t.Errorf("ainda não venceu: %+v %v", due, err)
	}
	for _, other := range [][2]string{{"trg-2", f.Branch}, {"trg-1", "outro"}} {
		if n, err := s.WakeFixes(ctx, other[0], other[1], now); err != nil || n != 0 {
			t.Errorf("acordou o de outro (%v): %d %v", other, n, err)
		}
	}
	if n, err := s.WakeFixes(ctx, "trg-1", f.Branch, now); err != nil || n != 1 {
		t.Errorf("WakeFixes: %d %v", n, err)
	}
	if n, err := s.WakeFixes(ctx, "trg-1", f.Branch, now.Add(time.Minute)); err != nil || n != 1 {
		t.Errorf("acordar de novo: %d %v", n, err)
	}
	due, err := s.DueFixes(ctx, now, 10)
	if err != nil || len(due) != 1 || !due[0].CheckAt.Equal(now) || due[0].Version != f.Version {
		t.Fatalf("DueFixes: %+v %v", due, err)
	}
	second := cp.ChangeFix{ID: "fix-3", TaskID: "tsk-trg-1", IID: 8, Branch: f.Branch, State: cp.FixStopped, CheckAt: &now}
	if _, err := s.PutFix(ctx, second); err != nil {
		t.Fatal(err)
	}
	if due, _ := s.DueFixes(ctx, now, 1); len(due) != 1 {
		t.Errorf("limite: %+v", due)
	}
	list, err := s.TaskFixes(ctx, []string{"tsk-trg-1", "tsk-trg-2"})
	if err != nil || len(list) != 2 || list[0].ID != "fix-3" {
		t.Errorf("TaskFixes: %+v %v", list, err)
	}
	third := cp.ChangeFix{ID: "fix-4", TaskID: "tsk-trg-2", IID: 9, Branch: "agent/issue-2", State: cp.FixWatching, CheckAt: &now}
	third.WaitFor(cp.ReasonTeamBudget, now)
	if third.Version, err = s.PutFix(ctx, third); err != nil {
		t.Fatal(err)
	}
	if held, err := s.HeldFixes(ctx); err != nil || len(held) != 1 || held[0].ID != "fix-4" || held[0].Waits != cp.ReasonTeamBudget || !held[0].WaitSince.Equal(now) || held[0].TriggerID != "trg-2" {
		t.Errorf("as que esperam lugar: %+v %v", held, err)
	}
	third.WaitFor("", now)
	if _, err := s.PutFix(ctx, third); err != nil {
		t.Fatal(err)
	}
	if held, err := s.HeldFixes(ctx); err != nil || len(held) != 0 {
		t.Errorf("a espera acabou: %+v %v", held, err)
	}
	f.CheckAt = nil
	if f.Version, err = s.PutFix(ctx, f); err != nil {
		t.Fatal(err)
	}
	if n, err := s.WakeFixes(ctx, "trg-1", f.Branch, now); err != nil || n != 1 {
		t.Errorf("o que só um evento acorda: %d %v", n, err)
	}
	if err := s.DeleteTrigger(ctx, "trg-1"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetFix(ctx, f.ID); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("sai com a tarefa: %v", err)
	}
}
