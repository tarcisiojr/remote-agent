package storetest

import (
	"context"
	"errors"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/scm"
)

func testReviews(t *testing.T, s cp.Store) {
	ctx := context.Background()
	ana, err := s.UpsertUser(ctx, cp.User{Subject: "a", Email: "a@x.com", Name: "Ana", Role: cp.RoleDev})
	if err != nil {
		t.Fatal(err)
	}
	for _, tr := range []cp.Trigger{{ID: "trg-1", Review: &cp.TriggerReview{EveryPush: true}}, {ID: "trg-2"}} {
		tr.Provider, tr.OwnerID, tr.RepoURL, tr.Blueprint, tr.PermissionMode = cp.ProviderGitLab, ana.ID, "https://git.example.com/acme/api", "linux", "auto"
		if err := s.CreateTrigger(ctx, tr); err != nil {
			t.Fatal(err)
		}
	}
	testTriggerReview(t, s)

	deadline := time.Now().UTC().Add(time.Minute).Truncate(time.Millisecond)
	r := cp.Review{ID: "rev-1", Repo: "git.example.com/acme/api", IID: 7, TriggerID: "trg-1", State: cp.ReviewWaiting, Head: "c1"}
	if r.Version, err = s.PutReview(ctx, r); err != nil || r.Version != 1 {
		t.Fatalf("PutReview: %d %v", r.Version, err)
	}
	twin := r
	twin.ID, twin.Version = "rev-2", 0
	if _, err := s.PutReview(ctx, twin); !errors.Is(err, cp.ErrConflict) {
		t.Errorf("duas revisões do mesmo MR: %v", err)
	}
	r.State, r.SandboxID, r.Deadline, r.Reviewed, r.TriggerID = cp.ReviewRunning, "sbx-1", &deadline, "c0", "trg-2"
	r.ReviewData = cp.ReviewData{
		Title: "Corrige", Change: &scm.Change{IID: 7, Head: "c1"}, Files: []scm.FileDiff{{Path: "a.go", Patch: "@@ -0,0 +1 @@\n+x"}},
		Comments: []cp.PostedComment{{Finding: cp.Finding{Path: "a.go", Line: 1, Severity: cp.FindingLow, Text: "t"}, Number: 1, ID: "9"}}, Numbers: 1,
	}
	if v, err := s.PutReview(ctx, r); err != nil || v != 2 {
		t.Fatalf("segunda gravação: %d %v", v, err)
	}
	if _, err := s.PutReview(ctx, r); !errors.Is(err, cp.ErrConflict) {
		t.Errorf("quem leu antes não grava por cima: %v", err)
	}
	got, err := s.FindReview(ctx, r.Repo, 7)
	if err != nil || got.ID != "rev-1" || got.State != cp.ReviewRunning || !got.Deadline.Equal(deadline) || got.Reviewed != "c0" || got.TriggerID != "trg-2" ||
		got.Change.Head != "c1" || got.Files[0].Path != "a.go" || got.Comments[0].ID != "9" || got.Numbers != 1 || got.Version != 2 || got.CreatedAt.IsZero() {
		t.Fatalf("FindReview: %+v %v", got, err)
	}
	if _, err := s.FindReview(ctx, r.Repo, 8); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("MR sem revisão: %v", err)
	}
	gone := got
	gone.ID = "rev-404"
	if _, err := s.PutReview(ctx, gone); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("revisão apagada: %v", err)
	}
	testReviewLists(t, s, got)
}

func testTriggerReview(t *testing.T, s cp.Store) {
	ctx := context.Background()
	if got, _ := s.GetTrigger(ctx, "trg-1"); got.Review == nil || !got.Review.EveryPush {
		t.Fatalf("o revisor da criação: %+v", got)
	}
	if err := s.SetTriggerReview(ctx, "trg-1", nil); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.GetTrigger(ctx, "trg-1"); got.Review != nil {
		t.Errorf("desligado: %+v", got.Review)
	}
	if err := s.SetTriggerReview(ctx, "trg-2", &cp.TriggerReview{}); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.GetTrigger(ctx, "trg-2"); got.Review == nil || got.Review.EveryPush {
		t.Errorf("ligado: %+v", got.Review)
	}
	if err := s.SetTriggerReview(ctx, "trg-404", nil); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("gatilho inexistente: %v", err)
	}
}

func testReviewLists(t *testing.T, s cp.Store, r cp.Review) {
	ctx := context.Background()
	if _, err := s.PutReview(ctx, cp.Review{ID: "rev-3", Repo: r.Repo, IID: 9, TriggerID: "trg-2", State: cp.ReviewDone}); err != nil {
		t.Fatal(err)
	}
	if open, err := s.OpenReviews(ctx); err != nil || len(open) != 1 || open[0].ID != r.ID {
		t.Errorf("OpenReviews: %+v %v", open, err)
	}
	list, err := s.TriggerReviews(ctx, "trg-2", time.Time{}, 10)
	if err != nil || len(list) != 2 || list[0].ID != "rev-3" {
		t.Errorf("TriggerReviews: %+v %v", list, err)
	}
	if list, _ := s.TriggerReviews(ctx, "trg-2", time.Time{}, 1); len(list) != 1 {
		t.Errorf("limite: %+v", list)
	}
	if list, _ := s.TriggerReviews(ctx, "trg-2", time.Now().Add(time.Hour), 10); len(list) != 0 {
		t.Errorf("desde: %+v", list)
	}
	if err := s.DeleteTrigger(ctx, "trg-2"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetReview(ctx, r.ID); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("a revisão sai com o gatilho: %v", err)
	}
	r.TriggerID = "trg-404"
	r.ID, r.Version = "rev-9", 0
	if _, err := s.PutReview(ctx, r); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("revisão sem gatilho: %v", err)
	}
}
