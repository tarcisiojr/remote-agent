package storetest

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
)

func testPrintPosts(t *testing.T, s cp.Store) {
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	ana, err := s.UpsertUser(ctx, cp.User{Subject: "a", Email: "ana@x.com", Name: "Ana", Role: cp.RoleDev})
	must(err)
	for _, id := range []string{"sbx-1", "sbx-2"} {
		must(s.CreateSandbox(ctx, cp.Sandbox{ID: id, OwnerID: ana.ID, Blueprint: "linux", State: cp.StateRunning}, cp.Quota{}))
	}
	now := time.Now().UTC().Truncate(time.Millisecond)
	stale := now.Add(-time.Minute)
	n := 0
	post := func(print, url string, byAgent bool, at time.Time) (string, error) {
		n++
		id := fmt.Sprintf("ppo-%d", n)
		return id, s.AddPrintPost(ctx, cp.PrintPost{ID: id, SandboxID: "sbx-1", PrintID: print, Ref: "!1", URL: url, ByAgent: byAgent, CreatedAt: at}, 2, stale)
	}
	expect := func(what, sandbox, want string) {
		t.Helper()
		list, err := s.PrintPosts(ctx, sandbox)
		got := []string{}
		for _, p := range list {
			got = append(got, p.ID)
		}
		if err != nil || list == nil || strings.Join(got, " ") != want {
			t.Errorf("%s: %v %v, esperado %q", what, got, err, want)
		}
	}

	first, err := post("p1", "u1", true, now)
	must(err)
	expect("a caminho ainda não aparece", "sbx-1", "")
	if _, err := post("p1", "u1", false, now); !errors.Is(err, cp.ErrPrintPosted) {
		t.Errorf("o mesmo print a caminho do mesmo MR: %v", err)
	}
	must(s.FinishPrintPost(ctx, first, now))
	must(s.DropPrintPost(ctx, first)) // o que saiu não se desfaz
	expect("saiu", "sbx-1", first)
	old, err := post("p2", "u1", true, now.Add(-time.Hour))
	must(err)
	if _, err := post("p3", "u1", true, now); !errors.Is(err, cp.ErrPrintPostLimit) {
		t.Errorf("o agente passou do limite do MR: %v", err)
	}
	person, err := post("p2", "u1", false, now)
	must(err) // o envio velho parou no meio, e a pessoa não tem limite
	must(s.FinishPrintPost(ctx, person, now.Add(time.Second)))
	_, err = post("p3", "u2", true, now)
	must(err) // cada MR tem o limite dele
	must(s.DropPrintPost(ctx, old))
	_, err = post("p3", "u1", true, now)
	must(err) // o que não saiu devolve a vez
	expect("os que saíram", "sbx-1", person+" "+first)
	if list, _ := s.PrintPosts(ctx, "sbx-1"); len(list) == 2 && (list[1].PrintID != "p1" || list[1].Ref != "!1" || list[1].URL != "u1" || !list[1].ByAgent || !list[1].CreatedAt.Equal(now) || !list[1].PublishedAt.Equal(now)) {
		t.Errorf("publicação: %+v", list[1])
	}
	if err := s.FinishPrintPost(ctx, "ppo-404", now); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("publicação inexistente: %v", err)
	}
	if err := s.AddPrintPost(ctx, cp.PrintPost{ID: "x", SandboxID: "sbx-nada", CreatedAt: now}, 1, stale); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("sandbox inexistente: %v", err)
	}
	must(s.MovePrints(ctx, "sbx-1", "sbx-2"))
	expect("ficaram na anterior", "sbx-1", "")
	expect("foram com os prints", "sbx-2", person+" "+first)
	must(s.DeleteSandbox(ctx, "sbx-2"))
	expect("somem com a sandbox", "sbx-2", "")
	testPostRace(t, s)
	testTriggerPrints(t, s, ana.ID)
}

// Pedidos ao mesmo tempo não passam do limite.
func testPostRace(t *testing.T, s cp.Store) {
	ctx := context.Background()
	results := make(chan error, 8)
	for i := range cap(results) {
		go func() {
			id := fmt.Sprintf("race-%d", i)
			results <- s.AddPrintPost(ctx, cp.PrintPost{ID: id, SandboxID: "sbx-1", PrintID: id, Ref: "!9", URL: "u9", ByAgent: true, CreatedAt: time.Now()}, 3, time.Now())
		}()
	}
	passed := 0
	for range cap(results) {
		if err := <-results; err == nil {
			passed++
		} else if !errors.Is(err, cp.ErrPrintPostLimit) {
			t.Error(err)
		}
	}
	if passed != 3 {
		t.Errorf("%d passaram de um limite de 3", passed)
	}
}

func testTriggerPrints(t *testing.T, s cp.Store, owner string) {
	ctx := context.Background()
	if err := s.CreateTrigger(ctx, cp.Trigger{ID: "trg-1", Provider: cp.ProviderGitLab, OwnerID: owner, RepoURL: "https://git.example.com/acme/api", Blueprint: "linux", PermissionMode: "auto", Prints: &cp.TriggerPrints{Max: 4}}); err != nil {
		t.Fatal(err)
	}
	for _, next := range []*cp.TriggerPrints{nil, {Max: 2}} {
		got, err := s.GetTrigger(ctx, "trg-1")
		if err != nil || got.Prints == nil && next == nil || got.Prints != nil && got.Prints.Max != 4 {
			t.Errorf("antes de %+v: %+v %v", next, got.Prints, err)
		}
		if err := s.SetTriggerPrints(ctx, "trg-1", next); err != nil {
			t.Fatal(err)
		}
	}
	if got, _ := s.GetTrigger(ctx, "trg-1"); got.Prints == nil || got.Prints.Max != 2 {
		t.Errorf("mudado: %+v", got.Prints)
	}
	if err := s.SetTriggerPrints(ctx, "trg-404", nil); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("gatilho inexistente: %v", err)
	}
}
