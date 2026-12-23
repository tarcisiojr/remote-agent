package storetest

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
)

func testShares(t *testing.T, s cp.Store) {
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	person := func(name string) string {
		u, err := s.UpsertUser(ctx, cp.User{Subject: "share|" + name, Email: name + "@x.com", Name: name, Role: cp.RoleDev})
		must(err)
		return u.ID
	}
	ana, bia, caio, duda := person("ana"), person("bia"), person("caio"), person("duda")
	for _, team := range []string{"team-a", "team-b"} {
		must(s.CreateTeam(ctx, cp.Team{ID: team, Name: team, Policy: cp.Unrestricted}))
		for _, id := range []string{ana, bia, caio} {
			must(s.AddMember(ctx, team, id, cp.TeamMember))
		}
	}
	for _, id := range []string{"sbx-1", "sbx-2"} {
		must(s.CreateSandbox(ctx, cp.Sandbox{ID: id, OwnerID: ana, Blueprint: "linux", State: cp.StateRunning}, cp.Quota{}))
	}
	at := time.Now().UTC().Truncate(time.Second)
	share := func(id, sandbox, session, user, team string) cp.SessionShare {
		return cp.SessionShare{ID: id, SandboxID: sandbox, Session: session, OwnerID: ana, UserID: user, TeamID: team, Level: cp.ShareWatch, CreatedAt: at, ExpiresAt: at.Add(time.Hour), SessionCreatedAt: at}
	}
	put := func(limit int, shares ...cp.SessionShare) error {
		_, err := s.PutSessionShares(ctx, shares, limit)
		return err
	}
	// ids lê os convites do filtro, na ordem.
	ids := func(f cp.ShareFilter) string {
		t.Helper()
		list, err := s.SessionShares(ctx, f)
		must(err)
		out := []string{}
		for _, o := range list {
			out = append(out, o.ID)
		}
		return strings.Join(out, " ")
	}
	expect := func(what string, f cp.ShareFilter, want string) {
		t.Helper()
		if got := ids(f); got != want {
			t.Errorf("%s: %q, esperado %q", what, got, want)
		}
	}

	must(put(10, share("s1", "sbx-1", "main", bia, "team-a"), share("s2", "sbx-1", "main", caio, "team-a")))
	must(put(10, share("s3", "sbx-1", "outra", bia, "team-b")))
	must(put(10, share("s4", "sbx-2", "main", duda, "")))
	expect("todos", cp.ShareFilter{}, "s1 s2 s3 s4")
	expect("da sessão", cp.ShareFilter{SandboxID: "sbx-1", Session: "main"}, "s1 s2")
	expect("da pessoa", cp.ShareFilter{UserID: bia}, "s1 s3")
	expect("de ninguém", cp.ShareFilter{UserID: "nao"}, "")

	// Convidar de novo troca o prazo e o time, com o mesmo id.
	again := share("novo", "sbx-1", "main", bia, "team-b")
	again.CreatedAt, again.ExpiresAt, again.SessionCreatedAt = at.Add(time.Minute), at.Add(2*time.Hour), at.Add(time.Second)
	saved, err := s.PutSessionShares(ctx, []cp.SessionShare{again}, 2)
	must(err)
	if len(saved) != 1 || saved[0].ID != "s1" {
		t.Fatalf("convite refeito: %+v", saved)
	}
	list, err := s.SessionShares(ctx, cp.ShareFilter{ID: "s1"})
	must(err)
	if len(list) != 1 || list[0].TeamID != "team-b" || !list[0].ExpiresAt.Equal(again.ExpiresAt) || !list[0].CreatedAt.Equal(again.CreatedAt) || !list[0].SessionCreatedAt.Equal(again.SessionCreatedAt) || list[0].OwnerID != ana || list[0].Level != cp.ShareWatch {
		t.Errorf("convite guardado: %+v", list)
	}

	// O convite pelo nome continua sendo, mesmo que o time venha a ser convidado;
	// numa sessão nova, conta só o convite novo.
	for _, step := range []struct {
		byName, want bool
		born         time.Time
	}{{false, false, at}, {true, true, at}, {false, true, at}, {false, false, at.Add(time.Second)}} {
		again.ByName, again.SessionCreatedAt = step.byName, step.born
		saved, err := s.PutSessionShares(ctx, []cp.SessionShare{again}, 2)
		must(err)
		if len(saved) != 1 || saved[0].ByName != step.want {
			t.Errorf("convidar pelo nome=%v: %+v", step.byName, saved)
		}
	}

	// O convite nasce sem nenhuma parte, e abrir uma não abre a outra.
	parts := func(id string) string {
		t.Helper()
		list, err := s.SessionShares(ctx, cp.ShareFilter{ID: id})
		must(err)
		out := []string{}
		for _, team := range []*string{list[0].ChangesTeam, list[0].AttachmentsTeam, list[0].PreviewTeam} {
			if team == nil {
				out = append(out, "não")
			} else {
				out = append(out, "em "+*team)
			}
		}
		return fmt.Sprintf("%s %d", strings.Join(out, ", "), list[0].PreviewPort)
	}
	set := func(id string, p cp.SharePart, team *string, port int, changed bool, want string) {
		t.Helper()
		got, err := s.SetSharePart(ctx, id, p, team, port)
		must(err)
		if now := parts(id); got != changed || now != want {
			t.Errorf("%s em %v: mudou=%v, ficou %q; esperado %v, %q", p, team, got, now, changed, want)
		}
	}
	if got := parts("s1"); got != "não, não, não 0" {
		t.Errorf("convite novo: %s", got)
	}
	set("s1", cp.ShareChanges, new("team-a"), 0, true, "em team-a, não, não 0")
	set("s1", cp.ShareChanges, new("team-b"), 0, false, "em team-b, não, não 0")
	set("s1", cp.ShareAttachments, new(""), 0, true, "em team-b, em , não 0")
	set("s1", cp.ShareChanges, nil, 0, true, "não, em , não 0")
	set("s1", cp.ShareChanges, nil, 0, false, "não, em , não 0")
	// O preview é de uma porta: trocá-la também é mudar.
	set("s1", cp.SharePreview, new("team-a"), 3000, true, "não, em , em team-a 3000")
	set("s1", cp.SharePreview, new("team-a"), 3000, false, "não, em , em team-a 3000")
	set("s1", cp.SharePreview, new("team-a"), 5173, true, "não, em , em team-a 5173")
	set("s1", cp.SharePreview, nil, 5173, true, "não, em , não 0")
	set("s1", cp.SharePreview, nil, 0, false, "não, em , não 0")
	set("s1", cp.SharePreview, new(""), 5173, true, "não, em , em  5173")
	if _, err := s.SetSharePart(ctx, "nao", cp.ShareChanges, nil, 0); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("parte de um convite que não existe: %v", err)
	}
	// Convidar de novo mantém as partes; vencido, ou em outra sessão, não.
	for _, step := range []struct {
		what  string
		at    time.Duration
		born  time.Time
		after string
	}{
		{"em vigor", time.Minute, again.SessionCreatedAt, "não, em , em  5173"},
		{"vencido", 3 * time.Hour, again.SessionCreatedAt, "não, não, não 0"},
		{"outra sessão", 3 * time.Hour, at.Add(time.Hour), "não, não, não 0"},
	} {
		again.CreatedAt, again.ExpiresAt, again.SessionCreatedAt = at.Add(step.at), at.Add(step.at+time.Hour), step.born
		saved, err := s.PutSessionShares(ctx, []cp.SessionShare{again}, 2)
		must(err)
		if got := parts("s1"); got != step.after || (saved[0].AttachmentsTeam != nil) != (step.after != "não, não, não 0") {
			t.Errorf("convidar de novo, %s: %q, devolvido %+v", step.what, got, saved)
		}
		for _, p := range cp.ShareParts[1:] {
			if _, err := s.SetSharePart(ctx, "s1", p, new(""), 5173); err != nil {
				t.Fatal(err)
			}
		}
	}

	// O que não pode ser gravado não deixa nada pela metade.
	for what, c := range map[string]struct {
		err    error
		shares []cp.SessionShare
	}{
		"além do limite":      {cp.ErrConflict, []cp.SessionShare{share("x1", "sbx-2", "main", bia, "team-a"), share("x2", "sbx-2", "main", caio, "team-a")}},
		"sandbox inexistente": {cp.ErrNotFound, []cp.SessionShare{share("x1", "sbx-2", "main", bia, "team-a"), share("x2", "nao", "main", caio, "team-a")}},
		"convidado de fora":   {cp.ErrNotInTeam, []cp.SessionShare{share("x1", "sbx-2", "s", bia, "team-a"), share("x2", "sbx-2", "s", duda, "team-a")}},
	} {
		if err := put(2, c.shares...); !errors.Is(err, c.err) {
			t.Errorf("%s: %v", what, err)
		}
	}
	expect("nada pela metade", cp.ShareFilter{SandboxID: "sbx-2"}, "s4")

	// O limite vale também para quem convida ao mesmo tempo.
	var wg sync.WaitGroup
	for i, id := range []string{bia, caio, duda} {
		wg.Go(func() { _ = put(2, share("j"+string(rune('0'+i)), "sbx-2", "junto", id, "")) })
	}
	wg.Wait()
	if n := len(strings.Fields(ids(cp.ShareFilter{SandboxID: "sbx-2", Session: "junto"}))); n != 2 {
		t.Errorf("convites simultâneos: %d", n)
	}

	remove := func(f cp.ShareFilter) []string {
		t.Helper()
		gone, err := s.DeleteSessionShares(ctx, f)
		must(err)
		out := []string{}
		for _, o := range gone {
			out = append(out, o.ID)
		}
		slices.Sort(out)
		return out
	}
	if got := remove(cp.ShareFilter{}); len(got) != 0 {
		t.Errorf("um filtro vazio apagou %v", got)
	}
	if got := remove(cp.ShareFilter{SandboxID: "sbx-2", Session: "junto"}); len(got) != 2 {
		t.Errorf("apagados: %v", got)
	}

	// Sair do time encerra o convite que ele sustentava, e voltar não o refaz.
	must(s.RemoveMember(ctx, "team-a", caio))
	must(s.AddMember(ctx, "team-a", caio, cp.TeamMember))
	expect("quem saiu e voltou", cp.ShareFilter{UserID: caio}, "")
	expect("os dos outros ficam", cp.ShareFilter{UserID: bia}, "s3 s1")
	must(s.DeleteTeam(ctx, "team-b"))
	expect("time apagado", cp.ShareFilter{UserID: bia}, "")
	must(put(10, share("s5", "sbx-1", "main", bia, "team-a")))
	must(s.RemoveMember(ctx, "team-a", ana))
	expect("a dona saiu do time", cp.ShareFilter{UserID: bia}, "")

	must(s.DeleteSandbox(ctx, "sbx-2"))
	expect("sandbox apagada", cp.ShareFilter{}, "")
}
