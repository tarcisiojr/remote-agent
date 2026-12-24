package storetest

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
)

func testSplits(t *testing.T, s cp.Store) {
	ctx := context.Background()
	ana, err := s.UpsertUser(ctx, cp.User{Subject: "a", Email: "a@x.com", Name: "Ana", Role: cp.RoleDev})
	if err != nil {
		t.Fatal(err)
	}
	at := time.Now().UTC().Truncate(time.Millisecond)
	sp := cp.Split{ID: "spl-1", OwnerID: ana.ID, TeamID: "time-apagado", State: cp.SplitRunning, SplitData: cp.SplitData{
		Title: "t", Goal: "g", Parent: "sbx-0", RepoURL: "https://git.example.com/acme/api", Blueprint: "linux", PermissionMode: "auto",
		Variables: cp.VariableChoice{Mode: cp.VariablesNamed, Names: []string{"TOKEN"}}, Ceiling: cp.SplitCeiling{Network: []string{}, Variables: &cp.VariableChoice{}},
		Parts: []cp.SplitPart{{Key: "p1", Title: "a", Text: "x", State: cp.PartWaiting, Attempt: 1, Past: []string{"sbx-9"}}, {Key: "p2", State: cp.PartDone, EndedAt: &at, Attempt: 1}},
	}}
	if sp.Version, err = s.PutSplit(ctx, sp); err != nil || sp.Version != 1 {
		t.Fatalf("PutSplit: %d %v", sp.Version, err)
	}
	got, err := s.GetSplit(ctx, sp.ID)
	if err != nil || got.OwnerID != ana.ID || got.TeamID != sp.TeamID || got.CreatedAt.IsZero() || !reflect.DeepEqual(got.SplitData, sp.SplitData) {
		t.Fatalf("GetSplit: %+v %v", got, err)
	}
	got.Parts[0].Title = "mexida" // quem leu não muda o que está guardado
	if again, _ := s.GetSplit(ctx, sp.ID); again.Parts[0].Title != "a" {
		t.Error("a leitura e o que está guardado são o mesmo")
	}
	twin := sp
	twin.Version = 0
	if _, err := s.PutSplit(ctx, twin); !errors.Is(err, cp.ErrConflict) {
		t.Errorf("o mesmo id duas vezes: %v", err)
	}
	gone := sp
	gone.ID = "spl-404"
	if _, err := s.PutSplit(ctx, gone); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("apagada: %v", err)
	}
	testPartBirth(t, s, sp)
	testOpenSplits(t, s, ana.ID)
}

// O nascimento é um só: a parte e a sandbox, ou nenhuma das duas.
func testPartBirth(t *testing.T, s cp.Store, sp cp.Split) {
	ctx := context.Background()
	born := func(sandbox string) cp.Split {
		out := sp
		out.Parts = append([]cp.SplitPart{}, sp.Parts...)
		out.Parts[0].State, out.Parts[0].SandboxID = cp.PartStarting, sandbox
		return out
	}
	sb := func(id string) cp.Sandbox {
		return cp.Sandbox{ID: id, OwnerID: sp.OwnerID, Blueprint: "linux", OriginTask: "spl-1-p1-1", State: cp.StateProvisioning}
	}
	var full *cp.RunningLimitError
	if err := s.CreateSandbox(ctx, cp.Sandbox{ID: "sbx-0", OwnerID: sp.OwnerID, Blueprint: "linux", State: cp.StateRunning}, cp.Quota{}); err != nil {
		t.Fatal(err)
	}
	if err := s.StartPart(ctx, born("sbx-1"), sb("sbx-1"), cp.Quota{Owned: 9, Running: 1}); !errors.As(err, &full) {
		t.Fatalf("sem vaga: %v", err)
	}
	if got, _ := s.GetSplit(ctx, sp.ID); got.Version != 1 || got.Parts[0].State != cp.PartWaiting {
		t.Errorf("sem a sandbox, a parte não anda: %+v", got)
	}
	if err := s.StartPart(ctx, born("sbx-1"), sb("sbx-1"), cp.Quota{}); err != nil {
		t.Fatal(err)
	}
	if err := s.StartPart(ctx, born("sbx-2"), sb("sbx-2"), cp.Quota{}); !errors.Is(err, cp.ErrSplitChanged) {
		t.Errorf("duas vezes: %v", err)
	}
	if _, err := s.GetSandbox(ctx, "sbx-2"); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("a segunda sandbox não pode existir: %v", err)
	}
	if got, err := s.GetSandbox(ctx, "sbx-1"); err != nil || got.OriginTask != "spl-1-p1-1" {
		t.Errorf("a sandbox da parte: %+v %v", got, err)
	}
	if _, err := s.PutSplit(ctx, sp); !errors.Is(err, cp.ErrSplitChanged) {
		t.Errorf("quem leu antes não grava por cima: %v", err)
	}
}

func testOpenSplits(t *testing.T, s cp.Store, ownerID string) {
	ctx := context.Background()
	old := cp.SplitPart{Key: "p1", State: cp.PartCanceled, SandboxID: "sbx-5"}
	for id, sp := range map[string]cp.Split{
		"spl-2": {State: cp.SplitProposed},
		"spl-3": {State: cp.SplitCanceled, SplitData: cp.SplitData{Parts: []cp.SplitPart{old}}},
		"spl-4": {State: cp.SplitRunning, Held: true},
		"spl-5": {State: cp.SplitDone},
	} {
		sp.ID, sp.OwnerID = id, ownerID
		if _, err := s.PutSplit(ctx, sp); err != nil {
			t.Fatal(err)
		}
	}
	open, err := s.OpenSplits(ctx)
	ids := map[string]bool{}
	for _, sp := range open {
		ids[sp.ID] = true
	}
	if err != nil || !reflect.DeepEqual(ids, map[string]bool{"spl-1": true, "spl-3": true}) {
		t.Errorf("OpenSplits: %v %v", ids, err)
	}
	if list, err := s.ListSplits(ctx, ownerID); err != nil || len(list) != 5 {
		t.Errorf("ListSplits: %d %v", len(list), err)
	}
	if list, err := s.ListSplits(ctx, "outra"); err != nil || len(list) != 0 {
		t.Errorf("as dos outros: %d %v", len(list), err)
	}
	if err := s.DeleteSplit(ctx, "spl-5"); err != nil {
		t.Error(err)
	}
	if err := s.DeleteSplit(ctx, "spl-5"); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("apagada duas vezes: %v", err)
	}
}
