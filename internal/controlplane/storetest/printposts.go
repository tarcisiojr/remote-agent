package storetest

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/scm"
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
	for _, id := range []string{"p1", "p2", "p3"} {
		must(s.AddPrint(ctx, cp.Print{ID: id, SandboxID: "sbx-1", MediaType: "image/png", CreatedAt: now}, []byte("x"), nil, 9))
	}
	n := 0
	post := func(print, url string, byAgent bool, at time.Time) (string, error) {
		n++
		id := fmt.Sprintf("ppo-%d", n)
		out, err := s.AddPrintPost(ctx, cp.PrintPost{ID: id, SandboxID: "sbx-1", PrintID: print, Ref: "!1", URL: url, ByAgent: byAgent, CreatedAt: at}, 2, now.Add(-time.Hour), stale)
		if err == nil && out.ID != id {
			t.Errorf("reservou %+v no lugar de %s", out, id)
		}
		return id, err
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
	if _, err := post("p1", "u1", false, now); !errors.Is(err, cp.ErrPrintPending) {
		t.Errorf("o mesmo print a caminho do mesmo MR: %v", err)
	}
	must(s.FinishPrintPost(ctx, first, now))
	must(s.DropPrintPost(ctx, first)) // o que saiu não se desfaz
	expect("saiu", "sbx-1", first)
	if _, err := post("p1", "u1", false, now); !errors.Is(err, cp.ErrPrintPosted) {
		t.Errorf("o que já saiu: %v", err)
	}
	old, err := post("p2", "u1", true, now)
	must(err)
	if _, err := post("p3", "u1", true, now); !errors.Is(err, cp.ErrPrintPostLimit) {
		t.Errorf("o agente passou do limite do MR: %v", err)
	}
	must(s.DropPrintPost(ctx, old)) // o que não saiu devolve a vez
	_, err = post("p2", "u1", true, stale)
	must(err)
	person, err := post("p2", "u1", false, now)
	must(err) // a reserva velha venceu, e a pessoa não tem limite
	must(s.FinishPrintPost(ctx, person, now.Add(time.Second)))
	_, err = post("p3", "u2", true, now)
	must(err) // cada MR tem o limite dele
	_, err = post("p3", "u1", true, now)
	must(err) // nem ela conta no do agente
	expect("os que saíram", "sbx-1", person+" "+first)
	if list, _ := s.PrintPosts(ctx, "sbx-1"); len(list) == 2 && (list[1].PrintID != "p1" || list[1].Ref != "!1" || list[1].URL != "u1" || !list[1].ByAgent || !list[1].CreatedAt.Equal(now) || !list[1].PublishedAt.Equal(now)) {
		t.Errorf("publicação: %+v", list[1])
	}
	if err := s.FinishPrintPost(ctx, "ppo-404", now); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("publicação inexistente: %v", err)
	}
	if _, err := s.AddPrintPost(ctx, cp.PrintPost{ID: "x", SandboxID: "sbx-nada", CreatedAt: now}, 1, stale, stale); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("sandbox inexistente: %v", err)
	}
	link := func(sandbox, url, title string) {
		must(s.PutLink(ctx, sandbox, cp.Link{Kind: cp.LinkChange, Source: cp.ProviderGitLab, Ref: "!1", Title: title, URL: url, State: cp.LinkOpen}))
	}
	link("sbx-1", "https://x/1", "da anterior")
	link("sbx-1", "https://x/2", "da anterior")
	link("sbx-2", "https://x/2", "da nova")
	must(s.MoveWork(ctx, "sbx-1", "sbx-2"))
	if links, err := s.ListLinks(ctx, "sbx-2"); err != nil || len(links) != 2 || links[0].Title == links[1].Title {
		t.Errorf("os vínculos vão junto, e o da nova fica: %+v %v", links, err)
	}
	expect("ficaram na anterior", "sbx-1", "")
	expect("foram com os prints", "sbx-2", person+" "+first)
	must(s.DeleteSandbox(ctx, "sbx-2"))
	expect("somem com a sandbox", "sbx-2", "")
	testUnconfirmedPost(t, s)
	testPostRace(t, s)
	testTriggerPrints(t, s, ana.ID)
}

// O print precisa existir ao reservar; a reserva que parou vence; o que pode ter saído conta
// no limite para sempre e é retomado, e não repetido.
func testUnconfirmedPost(t *testing.T, s cp.Store) {
	ctx := context.Background()
	start := time.Now().UTC().Truncate(time.Millisecond)
	for _, id := range []string{"q1", "q2"} {
		if err := s.AddPrint(ctx, cp.Print{ID: id, SandboxID: "sbx-1", MediaType: "image/png", CreatedAt: start}, []byte("x"), nil, 9); err != nil {
			t.Fatal(err)
		}
	}
	add := func(id, print string, byAgent bool, at, since time.Time) (cp.PrintPost, error) {
		return s.AddPrintPost(ctx, cp.PrintPost{ID: id, SandboxID: "sbx-1", PrintID: print, Ref: "!5", URL: "u5", ByAgent: byAgent, CreatedAt: at}, 1, since, at.Add(-10*time.Minute))
	}
	before := start.Add(-time.Hour)
	if _, err := add("a", "q1", true, start, start); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("print vencido: %v", err)
	}
	if _, err := add("a", "apagado", true, start, before); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("print apagado: %v", err)
	}
	if _, err := add("a", "q1", true, start, before); err != nil {
		t.Fatal(err)
	}
	if _, err := add("b", "q2", true, start.Add(9*time.Minute), before); !errors.Is(err, cp.ErrPrintPostLimit) {
		t.Errorf("a reserva ainda vale: %v", err)
	}
	later := start.Add(11 * time.Minute)
	if _, err := add("b", "q2", true, later, before); err != nil {
		t.Errorf("a reserva venceu e devolve a vez: %v", err)
	}
	if err := s.SendPrintPost(ctx, "a", "/uploads/a", later); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("a reserva vencida não envia mais: %v", err)
	}
	if err := s.SendPrintPost(ctx, "b", "/uploads/b", later); err != nil {
		t.Fatal(err)
	}
	if _, err := add("c", "q2", false, later.Add(9*time.Minute), before); !errors.Is(err, cp.ErrPrintPending) {
		t.Errorf("o comentário pode estar saindo: %v", err)
	}
	day := start.Add(24 * time.Hour)
	if _, err := add("c", "q1", true, day, before); !errors.Is(err, cp.ErrPrintPostLimit) {
		t.Errorf("o que pode ter saído conta: %v", err)
	}
	if got, err := add("c", "q2", true, day, before); err != nil || got.ID != "b" || got.Upload != "/uploads/b" || got.SentAt == nil || !got.SentAt.Equal(day) {
		t.Errorf("retomado: %+v %v", got, err)
	}
	if _, err := add("d", "q2", true, day.Add(time.Minute), before); !errors.Is(err, cp.ErrPrintPending) {
		t.Errorf("retomado há pouco: %v", err)
	}
}

// Pedidos ao mesmo tempo não passam do limite.
func testPostRace(t *testing.T, s cp.Store) {
	ctx := context.Background()
	for i := range 8 {
		if err := s.AddPrint(ctx, cp.Print{ID: fmt.Sprintf("race-%d", i), SandboxID: "sbx-1", MediaType: "image/png", CreatedAt: time.Now()}, []byte("x"), nil, 20); err != nil {
			t.Fatal(err)
		}
	}
	results := make(chan error, 8)
	for i := range cap(results) {
		go func() {
			id := fmt.Sprintf("race-%d", i)
			_, err := s.AddPrintPost(ctx, cp.PrintPost{ID: id, SandboxID: "sbx-1", PrintID: id, Ref: "!9", URL: "u9", ByAgent: true, CreatedAt: time.Now()}, 3, time.Now().Add(-time.Hour), time.Now().Add(-time.Hour))
			results <- err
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
	if err := s.CreateTrigger(ctx, cp.Trigger{ID: "trg-1", Provider: cp.ProviderGitLab, OwnerID: owner, RepoURL: "https://git.example.com/acme/api", Blueprint: "linux", PermissionMode: "auto", Prints: &cp.TriggerPrints{Max: 4, Audience: scm.AudiencePublic}}); err != nil {
		t.Fatal(err)
	}
	for _, next := range []*cp.TriggerPrints{nil, {Max: 2}} {
		got, err := s.GetTrigger(ctx, "trg-1")
		if err != nil || got.Prints == nil && next == nil || got.Prints != nil && *got.Prints != (cp.TriggerPrints{Max: 4, Audience: scm.AudiencePublic}) {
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
