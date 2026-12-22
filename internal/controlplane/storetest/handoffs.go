package storetest

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
)

func testHandoffs(t *testing.T, s cp.Store) {
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	person := func(name string) string {
		u, err := s.UpsertUser(ctx, cp.User{Subject: "hof|" + name, Email: name + "@x.com", Name: name, Role: cp.RoleDev})
		must(err)
		return u.ID
	}
	ana, bia, caio := person("ana"), person("bia"), person("caio")
	must(s.CreateTeam(ctx, cp.Team{ID: "team-a", Name: "team-a", Policy: cp.Unrestricted}))
	join := func(people ...string) {
		t.Helper()
		for _, id := range people {
			must(s.AddMember(ctx, "team-a", id, cp.TeamMember))
		}
	}
	join(ana, bia, caio)
	at := time.Now().UTC().Truncate(time.Second)
	source := func(id string) {
		t.Helper()
		must(s.CreateSandbox(ctx, cp.Sandbox{ID: id, OwnerID: ana, Blueprint: "linux", State: cp.StateRunning}, cp.Quota{}))
	}
	offer := func(id, sandbox, user, team string) cp.Handoff {
		return cp.Handoff{ID: id, SandboxID: sandbox, OwnerID: ana, UserID: user, TeamID: team, Title: "Login", Branch: "login", Commit: "abc", Summary: "feito\nfalta", CreatedAt: at, ExpiresAt: at.Add(time.Hour)}
	}
	ids := func(f cp.HandoffFilter) string {
		t.Helper()
		list, err := s.Handoffs(ctx, f)
		must(err)
		out := []string{}
		for _, h := range list {
			out = append(out, h.ID)
		}
		return strings.Join(out, " ")
	}
	expect := func(what string, f cp.HandoffFilter, want string) {
		t.Helper()
		if got := ids(f); got != want {
			t.Errorf("%s: %q, esperado %q", what, got, want)
		}
	}
	accept := func(id, sandbox, user string, now time.Time, quota cp.Quota) error {
		return s.AcceptHandoff(ctx, id, now, cp.Sandbox{ID: sandbox, OwnerID: user, Blueprint: "linux", State: cp.StateProvisioning},
			cp.SandboxBrief{SandboxID: sandbox, FromID: ana, FromName: "Ana", Text: "feito\nfalta", CreatedAt: at}, quota)
	}
	absent := func(id string) {
		t.Helper()
		if _, err := s.GetSandbox(ctx, id); !errors.Is(err, cp.ErrNotFound) {
			t.Errorf("a sandbox %s não deveria existir: %v", id, err)
		}
	}

	source("sbx-1")
	source("sbx-2")
	first := offer("h1", "sbx-1", bia, "team-a")
	must(s.PutHandoff(ctx, first))
	must(s.PutHandoff(ctx, offer("h2", "sbx-2", caio, "")))
	if got, err := s.Handoffs(ctx, cp.HandoffFilter{ID: "h1"}); err != nil || len(got) != 1 || !got[0].CreatedAt.Equal(at) || !got[0].ExpiresAt.Equal(at.Add(time.Hour)) {
		t.Fatalf("oferta: %+v %v", got, err)
	} else if got[0].CreatedAt, got[0].ExpiresAt = first.CreatedAt, first.ExpiresAt; got[0] != first {
		t.Errorf("a oferta mudou no banco: %+v", got[0])
	}
	expect("todas", cp.HandoffFilter{}, "h1 h2")
	expect("da sandbox", cp.HandoffFilter{SandboxID: "sbx-2"}, "h2")
	expect("da pessoa", cp.HandoffFilter{UserID: bia}, "h1")
	expect("de outra pessoa", cp.HandoffFilter{ID: "h1", UserID: caio}, "")

	for what, c := range map[string]struct {
		offer cp.Handoff
		err   error
	}{
		"segunda oferta da sandbox":     {offer("h3", "sbx-1", caio, ""), cp.ErrConflict},
		"sandbox que não existe":        {offer("h3", "sbx-x", bia, ""), cp.ErrNotFound},
		"time de que ela não participa": {offer("h3", "sbx-1", person("duda"), "team-a"), cp.ErrNotInTeam},
	} {
		if c.err == cp.ErrNotInTeam {
			source("sbx-3")
			c.offer.SandboxID = "sbx-3"
		}
		if err := s.PutHandoff(ctx, c.offer); !errors.Is(err, c.err) {
			t.Errorf("%s: %v", what, err)
		}
	}

	// Nenhuma recusa gasta a oferta nem deixa uma sandbox.
	for what, c := range map[string]struct {
		id, user string
		now      time.Time
		quota    cp.Quota
		err      error
	}{
		"de outra pessoa":      {"h1", caio, at, cp.Quota{}, cp.ErrHandoffGone},
		"vencida":              {"h1", bia, at.Add(time.Hour), cp.Quota{}, cp.ErrHandoffGone},
		"que não existe":       {"h9", bia, at, cp.Quota{}, cp.ErrHandoffGone},
		"id de sandbox em uso": {"h1", bia, at, cp.Quota{}, cp.ErrConflict},
	} {
		id := "sbx-novo"
		if c.err == cp.ErrConflict {
			id = "sbx-1"
		}
		if err := accept(c.id, id, c.user, c.now, c.quota); !errors.Is(err, c.err) {
			t.Errorf("oferta %s: %v", what, err)
		}
	}
	must(s.CreateSandbox(ctx, cp.Sandbox{ID: "sbx-da-bia", OwnerID: bia, Blueprint: "linux", State: cp.StateRunning}, cp.Quota{}))
	var full *cp.RunningLimitError
	if err := accept("h1", "sbx-novo", bia, at, cp.Quota{Running: 1}); !errors.As(err, &full) {
		t.Errorf("com o limite de ligadas: %v", err)
	}
	if err := accept("h1", "sbx-novo", bia, at, cp.Quota{Owned: 1}); !errors.Is(err, cp.ErrConflict) {
		t.Errorf("com o limite de sandboxes: %v", err)
	}
	absent("sbx-novo")
	expect("depois das recusas", cp.HandoffFilter{}, "h1 h2")

	// Muitos cliques criam uma só.
	var made atomic.Int32
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Go(func() {
			switch err := accept("h1", fmt.Sprintf("sbx-b%d", i), bia, at, cp.Quota{Owned: 50, Running: 50}); {
			case err == nil:
				made.Add(1)
			case !errors.Is(err, cp.ErrHandoffGone):
				t.Errorf("aceite repetido: %v", err)
			}
		})
	}
	wg.Wait()
	mine, err := s.ListSandboxes(ctx, cp.Reach{OwnerID: bia})
	must(err)
	if made.Load() != 1 || len(mine) != 2 {
		t.Fatalf("aceites: %d, sandboxes da Bia: %d", made.Load(), len(mine))
	}
	given := mine[0].ID
	if given == "sbx-da-bia" {
		given = mine[1].ID
	}
	brief, err := s.SandboxBrief(ctx, given)
	if err != nil || brief.FromID != ana || brief.FromName != "Ana" || brief.Text != "feito\nfalta" || brief.SandboxID != given || !brief.CreatedAt.Equal(at) {
		t.Errorf("resumo: %+v %v", brief, err)
	}
	if _, err := s.SandboxBrief(ctx, "sbx-da-bia"); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("sandbox sem resumo: %v", err)
	}

	// Aceitar e cancelar ao mesmo tempo: só um vence.
	for i := range 10 {
		sandbox, id := fmt.Sprintf("sbx-c%d", i), fmt.Sprintf("hc%d", i)
		source(sandbox)
		must(s.PutHandoff(ctx, offer(id, sandbox, bia, "")))
		var accepted, cancelled bool
		wg.Go(func() { accepted = accept(id, sandbox+"-nova", bia, at, cp.Quota{}) == nil })
		wg.Go(func() {
			gone, err := s.DeleteHandoffs(ctx, cp.HandoffFilter{ID: id})
			cancelled = err == nil && len(gone) == 1
		})
		wg.Wait()
		if accepted == cancelled {
			t.Errorf("aceite %v e cancelamento %v", accepted, cancelled)
		}
	}

	// A origem apagada depois do aceite não mexe na nova; antes, leva a oferta.
	must(s.DeleteSandbox(ctx, "sbx-1"))
	if _, err := s.SandboxBrief(ctx, given); err != nil {
		t.Errorf("a sandbox nova dependia da origem: %v", err)
	}
	must(s.DeleteSandbox(ctx, "sbx-2"))
	expect("origem apagada", cp.HandoffFilter{}, "")
	must(s.DeleteSandbox(ctx, given))
	if _, err := s.SandboxBrief(ctx, given); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("o resumo ficou depois da sandbox: %v", err)
	}

	// Sair do time encerra a oferta que ele sustentava, e voltar não a refaz.
	for _, who := range []string{ana, bia} {
		must(s.PutHandoff(ctx, offer("ht", "sbx-3", bia, "team-a")))
		must(s.RemoveMember(ctx, "team-a", caio))
		expect("saiu quem não tem a ver", cp.HandoffFilter{}, "ht")
		must(s.RemoveMember(ctx, "team-a", who))
		join(who, caio)
		expect("um dos dois saiu e voltou", cp.HandoffFilter{}, "")
	}
	must(s.PutHandoff(ctx, offer("ht", "sbx-3", bia, "team-a")))
	must(s.DeleteTeam(ctx, "team-a"))
	expect("time apagado", cp.HandoffFilter{}, "")

	must(s.PutHandoff(ctx, offer("hf", "sbx-3", bia, "")))
	if gone, err := s.DeleteHandoffs(ctx, cp.HandoffFilter{}); err != nil || len(gone) != 0 {
		t.Errorf("um filtro vazio apagou %v %v", gone, err)
	}
	if gone, err := s.DeleteHandoffs(ctx, cp.HandoffFilter{ID: "hf", UserID: bia}); err != nil || len(gone) != 1 || gone[0].Summary != "feito\nfalta" {
		t.Errorf("apagada: %+v %v", gone, err)
	}
}
