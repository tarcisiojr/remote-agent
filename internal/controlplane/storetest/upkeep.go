package storetest

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
)

func testUpkeep(t *testing.T, s cp.Store) {
	ana, _ := s.UpsertUser(ctx, cp.User{Subject: "kc|u1", Email: "u1@x.com", Name: "Ana", Role: cp.RoleDev})
	if u, err := s.Upkeep(ctx, "bp-1"); err != nil || !reflect.DeepEqual(u, cp.Upkeep{BlueprintID: "bp-1"}) {
		t.Fatalf("sem nada gravado: %+v %v", u, err)
	}
	at := time.Date(2026, 12, 20, 6, 0, 0, 0, time.UTC)
	later := at.Add(24 * time.Hour)
	full := cp.Upkeep{
		BlueprintID: "bp-1", Test: true, Refresh: true, Workspace: true, Cron: "0 3 * * 0", TimeZone: "America/Sao_Paulo", NextRunAt: &later, OnFix: true,
		ResponsibleID: ana.ID, Approved: "sha256:a", RepoURL: "https://git.example.com/acme/api", RepoBranch: "main", ConnectionID: "con-1", UpdatedAt: at,
	}
	early := cp.Upkeep{BlueprintID: "bp-2", Test: true, Refresh: true, Cron: "0 3 * * *", TimeZone: "UTC", NextRunAt: &at, UpdatedAt: at}
	for _, u := range []cp.Upkeep{{BlueprintID: "bp-1", Test: true, UpdatedAt: at}, {BlueprintID: "bp-0", Test: true, UpdatedAt: at}, full, early} {
		if err := s.SaveUpkeep(ctx, u); err != nil {
			t.Fatal(err)
		}
	}
	if u, err := s.Upkeep(ctx, "bp-1"); err != nil || fmt.Sprint(utc(u)) != fmt.Sprint(utc(full)) {
		t.Fatalf("gravada por cima: %+v %v", u, err)
	}
	list, err := s.ListUpkeep(ctx)
	if err != nil || len(list) != 3 || list[0].BlueprintID != "bp-2" || list[1].BlueprintID != "bp-1" || list[2].BlueprintID != "bp-0" {
		t.Fatalf("a mais atrasada vem antes, e a sem data, no fim: %+v %v", list, err)
	}

	advance := func(from *time.Time) bool {
		t.Helper()
		ok, err := s.AdvanceUpkeep(ctx, "bp-2", from, later)
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}
	if advance(nil) || !advance(&at) || advance(&at) {
		t.Fatal("só um pega a mesma data")
	}
	undated := early
	undated.NextRunAt = nil // como depois de restaurar um backup
	if err := s.SaveUpkeep(ctx, undated); err != nil {
		t.Fatal(err)
	}
	if advance(&at) || !advance(nil) || advance(nil) {
		t.Fatal("a sem data ganha uma, uma vez")
	}
	pause := func(id string) bool {
		t.Helper()
		ok, err := s.PauseUpkeep(ctx, id, "a conta saiu")
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}
	if !pause("bp-2") || pause("bp-2") || pause("bp-0") || pause("bp-9") {
		t.Fatal("só se pausa uma vez, e só o que atualiza")
	}
	if u, _ := s.Upkeep(ctx, "bp-2"); u.PausedReason != "a conta saiu" || advance(&later) {
		t.Fatalf("pausada, a data não anda: %+v", u)
	}
}

// utc troca as datas por textos comparáveis: o banco devolve outro fuso.
func utc(u cp.Upkeep) string {
	next := u.NextRunAt.UTC()
	u.NextRunAt = nil
	u.UpdatedAt = u.UpdatedAt.UTC()
	return fmt.Sprintf("%+v %s", u, next)
}

func testRuns(t *testing.T, s cp.Store) {
	ana, _ := s.UpsertUser(ctx, cp.User{Subject: "kc|r1", Email: "r1@x.com", Name: "Ana", Role: cp.RoleDev})
	if err := s.CreateBlueprint(ctx, cp.Blueprint{ID: "bp-1", Name: "Api", Source: cp.BlueprintSnapshot, CreatedBy: ana.ID}); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveUpkeep(ctx, cp.Upkeep{BlueprintID: "bp-1", Test: true}); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 20, 6, 0, 0, 0, time.UTC)
	run := func(id string, version int) cp.BlueprintRun {
		return cp.BlueprintRun{ID: id, BlueprintID: "bp-1", Kind: cp.RunTest, Reason: cp.RunByEdit, State: cp.RunQueued, Version: version, ResponsibleID: ana.ID, CreatedAt: at, RepoURL: "https://git/x", RepoBranch: "dev", ConnectionID: "con-1"}
	}
	version := func(n int, status string) *cp.BlueprintVersion {
		return &cp.BlueprintVersion{BlueprintID: "bp-1", Version: n, Status: status, NeedsTest: true, Automatic: n == 2, Log: "ok"}
	}
	if err := s.StartRun(ctx, run("run-1", 1), version(1, cp.VersionBuilding)); err != nil {
		t.Fatal(err)
	}
	if err := s.StartRun(ctx, run("run-2", 2), version(2, cp.VersionTesting)); !errors.Is(err, cp.ErrConflict) {
		t.Fatalf("duas em curso: %v", err)
	}
	if list, _ := s.ListBlueprintVersions(ctx, "bp-1"); len(list) != 1 || !list[0].NeedsTest || list[0].Automatic {
		t.Fatalf("a versão da rodada recusada não fica: %+v", list)
	}

	moved := run("run-1", 1)
	started := at.Add(time.Minute)
	moved.State, moved.StateAt, moved.SandboxID, moved.Attempts, moved.StartedAt = cp.RunTesting, started, "sbx-1", 1, &started
	for want, from := range map[bool]string{false: cp.RunWaiting, true: cp.RunQueued} {
		if ok, err := s.MoveRun(ctx, moved, from); err != nil || ok != want {
			t.Fatalf("de %s: %v %v", from, ok, err)
		}
	}
	active, err := s.ActiveRuns(ctx)
	if err != nil || len(active) != 1 || active[0].State != cp.RunTesting || !active[0].StateAt.Equal(started) || active[0].SandboxID != "sbx-1" || active[0].Attempts != 1 ||
		active[0].RepoURL != "https://git/x" || active[0].RepoBranch != "dev" || active[0].ConnectionID != "con-1" {
		t.Fatalf("em curso: %+v %v", active, err)
	}

	end := at.Add(time.Hour)
	moved.State, moved.FinishedAt, moved.Commit, moved.Error, moved.Log = cp.RunCanceled, &end, "abc", "Cancelada", "saída"
	for _, want := range []bool{true, false} { // a segunda já a encontra encerrada
		if ok, err := s.FinishRun(ctx, moved, cp.RunEnd{Version: cp.VersionFailed, Note: "\nCancelada"}); err != nil || ok != want {
			t.Fatalf("encerrar: %v %v", ok, err)
		}
	}
	if ok, err := s.MoveRun(ctx, moved, cp.RunCanceled); err != nil || ok {
		t.Fatalf("a encerrada não anda: %v %v", ok, err)
	}
	if list, _ := s.ListBlueprintVersions(ctx, "bp-1"); list[0].Status != cp.VersionFailed || list[0].Log != "" {
		t.Fatalf("a versão acompanha, e a lista vem sem o log: %+v", list[0])
	}
	for n, want := range map[int]string{1: "ok\nCancelada", 9: ""} {
		if log, err := s.BlueprintVersionLog(ctx, "bp-1", n); err != nil || log != want {
			t.Fatalf("o log da versão %d: %q %v", n, log, err)
		}
	}
	got, err := s.GetRun(ctx, "bp-1", "run-1")
	if err != nil || got.Log != "saída" || got.Commit != "abc" || got.Error != "Cancelada" || !got.FinishedAt.Equal(end) {
		t.Fatalf("uma rodada: %+v %v", got, err)
	}
	if _, err := s.GetRun(ctx, "bp-2", "run-1"); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("de outro blueprint: %v", err)
	}

	// Uma versão que já terminou não volta atrás com a rodada.
	if err := s.StartRun(ctx, run("run-3", 1), nil); err != nil {
		t.Fatal(err)
	}
	again := run("run-3", 1)
	again.State, again.FinishedAt = cp.RunDone, &end
	if ok, err := s.FinishRun(ctx, again, cp.RunEnd{Version: cp.VersionReady}); err != nil || !ok {
		t.Fatal(ok, err)
	}
	if list, _ := s.ListBlueprintVersions(ctx, "bp-1"); list[0].Status != cp.VersionFailed {
		t.Fatalf("a que falhou não passa a valer: %+v", list[0])
	}

	// O que a responsável salvou e passou a valer já está aceito; o de outra pessoa, não.
	bia, _ := s.UpsertUser(ctx, cp.User{Subject: "kc|r2", Email: "r2@x.com", Name: "Bia", Role: cp.RoleDev})
	for responsible, want := range map[string]string{ana.ID: "novo", bia.ID: "antigo"} {
		if err := s.SaveUpkeep(ctx, cp.Upkeep{BlueprintID: "bp-1", Test: true, ResponsibleID: responsible, Approved: "antigo"}); err != nil {
			t.Fatal(err)
		}
		edit := run("run-"+want, 1)
		if err := s.StartRun(ctx, edit, nil); err != nil {
			t.Fatal(err)
		}
		edit.State, edit.FinishedAt = cp.RunDone, &end
		if ok, err := s.FinishRun(ctx, edit, cp.RunEnd{Approved: "novo"}); err != nil || !ok {
			t.Fatal(ok, err)
		}
		if u, _ := s.Upkeep(ctx, "bp-1"); u.Approved != want {
			t.Fatalf("aceito: %q, e não %q", u.Approved, want)
		}
	}

	// A que espera um teste sem rodada, como a liberada por uma exceção.
	if err := s.CreateBlueprintVersion(ctx, *version(2, cp.VersionTesting)); err != nil {
		t.Fatal(err)
	}
	if list, err := s.UntestedVersions(ctx); err != nil || len(list) != 1 || list[0].Version != 2 || !list[0].Automatic {
		t.Fatalf("sem teste: %+v %v", list, err)
	}
	if ids, err := s.RejectedBlueprints(ctx); err != nil || len(ids) != 0 {
		t.Fatalf("nenhuma recusada: %v %v", ids, err)
	}
	if ok, err := s.SetVersionStatus(ctx, "bp-1", 2, cp.VersionTesting, cp.VersionRejected); err != nil || !ok {
		t.Fatal(ok, err)
	}
	if ids, err := s.RejectedBlueprints(ctx); err != nil || !slices.Equal(ids, []string{"bp-1"}) {
		t.Fatalf("a mais nova foi recusada: %v %v", ids, err)
	}
	if ok, err := s.SetVersionStatus(ctx, "bp-1", 2, cp.VersionRejected, cp.VersionTesting); err != nil || !ok {
		t.Fatal(ok, err)
	}
	for i := range cp.RunsKept + 3 {
		r := run(fmt.Sprintf("run-x%02d", i), 2)
		r.CreatedAt = at.Add(time.Duration(i+1) * time.Hour)
		if err := s.StartRun(ctx, r, nil); err != nil {
			t.Fatal(err)
		}
		if list, _ := s.UntestedVersions(ctx); len(list) != 0 {
			t.Fatalf("com uma rodada, ela não espera: %+v", list)
		}
		r.State, r.FinishedAt, r.Log = cp.RunFailed, &end, "saída"
		if _, err := s.FinishRun(ctx, r, cp.RunEnd{}); err != nil {
			t.Fatal(err)
		}
	}
	list, err := s.ListRuns(ctx, "bp-1")
	if err != nil || len(list) != cp.RunsKept || list[0].ID != fmt.Sprintf("run-x%02d", cp.RunsKept+2) || list[0].Log != "" {
		t.Fatalf("o histórico: %d %+v %v", len(list), list, err)
	}

	if err := s.DeleteBlueprint(ctx, "bp-1"); err != nil {
		t.Fatal(err)
	}
	u, _ := s.Upkeep(ctx, "bp-1")
	if list, _ := s.ListRuns(ctx, "bp-1"); len(list) != 0 || u.Test {
		t.Fatalf("a manutenção sai com o blueprint: %+v %+v", u, list)
	}
}

// Um workspace atualizado passa a valer junto da versão, ou nada muda.
func testSavedWorkspace(t *testing.T, s cp.Store) {
	ana, _ := s.UpsertUser(ctx, cp.User{Subject: "kc|w1", Email: "w1@x.com", Name: "Ana", Role: cp.RoleDev})
	if err := s.CreateBlueprint(ctx, cp.Blueprint{ID: "bp-w", Name: "Api", Source: cp.BlueprintSnapshot, TemplateVolume: "antigo", CreatedBy: ana.ID}); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 20, 6, 0, 0, 0, time.UTC)
	start := func(id string, version int, state string) cp.BlueprintRun {
		t.Helper()
		run := cp.BlueprintRun{ID: id, BlueprintID: "bp-w", Kind: cp.RunWorkspace, Reason: cp.RunByHand, State: cp.RunQueued, Version: version, ResponsibleID: ana.ID, CreatedAt: at}
		if err := s.StartRun(ctx, run, &cp.BlueprintVersion{BlueprintID: "bp-w", Version: version, Status: cp.VersionTesting, Automatic: true}); err != nil {
			t.Fatal(err)
		}
		run.State, run.StateAt, run.Commit, run.Log = state, at, "abc", "saída"
		if ok, err := s.MoveRun(ctx, run, cp.RunQueued); err != nil || !ok {
			t.Fatal(ok, err)
		}
		run.Commit, run.Log = "", "" // como a lista a traz
		run.SandboxID = "sbx-1"
		if ok, err := s.MoveRun(ctx, run, state); err != nil || !ok {
			t.Fatal(ok, err)
		}
		if got, err := s.GetRun(ctx, "bp-w", id); err != nil || got.Commit != "abc" || got.Log != "saída" {
			t.Fatalf("andar não apaga o commit nem a saída: %+v %v", got, err)
		}
		return run
	}
	finish := func(run cp.BlueprintRun, volume string) bool {
		t.Helper()
		end := at.Add(time.Hour)
		run.State, run.FinishedAt = cp.RunDone, &end
		ok, err := s.FinishRun(ctx, run, cp.RunEnd{Version: cp.VersionReady, Workspace: volume})
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}
	inUse := func() string {
		t.Helper()
		list, err := s.ListBlueprints(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return list[slices.IndexFunc(list, func(b cp.Blueprint) bool { return b.ID == "bp-w" })].TemplateVolume
	}
	old := func(before time.Time) []string {
		t.Helper()
		list, err := s.OldWorkspaces(ctx, before)
		if err != nil {
			t.Fatal(err)
		}
		return list
	}
	if err := s.AddOldWorkspace(ctx, "novo", at); err != nil {
		t.Fatal(err)
	}
	if err := s.AddOldWorkspace(ctx, "antigo", at.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	if got := old(at.Add(time.Second)); !slices.Equal(got, []string{"novo"}) {
		t.Fatalf("o que um blueprint usa nunca sai: %v", got)
	}
	if finish(start("run-w1", 1, cp.RunTesting), "novo") || inUse() != "antigo" {
		t.Fatal("só vale o que terminou de ser salvo")
	}
	run, _ := s.GetRun(ctx, "bp-w", "run-w1")
	run.State, run.StateAt = cp.RunSaving, at
	if ok, err := s.MoveRun(ctx, run, cp.RunTesting); err != nil || !ok {
		t.Fatal(ok, err)
	}
	if !finish(run, "novo") || inUse() != "novo" {
		t.Fatal("deveria valer")
	}
	ready, err := s.ReadyBlueprintVersions(ctx)
	if err != nil || len(ready) != 1 || ready[0].Workspace != "novo" {
		t.Fatalf("a versão traz o workspace dela: %+v %v", ready, err)
	}
	if got := old(at.Add(time.Hour)); len(got) != 0 {
		t.Fatalf("o anterior fica pela carência: %v", got)
	}
	if got := old(at.Add(2 * time.Hour)); !slices.Equal(got, []string{"antigo"}) {
		t.Fatalf("depois dela, sai: %v", got)
	}
	if err := s.DropOldWorkspace(ctx, "antigo"); err != nil || len(old(at.Add(2*time.Hour))) != 0 {
		t.Fatal("apagado, sai da lista", err)
	}

	run = start("run-w2", 2, cp.RunSaving)
	if err := s.DeleteBlueprintVersions(ctx, "bp-w"); err != nil {
		t.Fatal(err)
	}
	if finish(run, "tarde") || inUse() != "novo" {
		t.Fatal("sem a versão, nada muda, e o workspace atual fica")
	}
	if active, err := s.ActiveRuns(ctx); err != nil || len(active) != 1 {
		t.Fatalf("a rodada continua, para ser cancelada: %+v %v", active, err)
	}
	if err := s.DeleteBlueprint(ctx, "bp-w"); err != nil {
		t.Fatal(err)
	}
	if finish(run, "tarde") {
		t.Fatal("sem o blueprint, nada termina")
	}
	if got := old(time.Now().Add(time.Hour)); !slices.Contains(got, "novo") {
		t.Fatalf("o workspace que valia ao apagar fica anotado, para sair: %v", got)
	}
}
