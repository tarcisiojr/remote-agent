package storetest

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
)

func testProfiles(t *testing.T, s cp.Store) {
	check := func(what string, ok bool) {
		t.Helper()
		if !ok {
			t.Errorf("%s", what)
		}
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	ana, _ := s.UpsertUser(ctx, cp.User{Subject: "p1", Email: "ana@x.com", Name: "Ana", Role: cp.RoleDev})
	bia, _ := s.UpsertUser(ctx, cp.User{Subject: "p2", Email: "bia@x.com", Name: "Bia", Role: cp.RoleDev})
	must(s.CreateTeam(ctx, cp.Team{ID: "team-p", Name: "Perfis"}))

	policy, err := s.ProfilePolicy(ctx)
	check("regras de fábrica", err == nil && policy == cp.DefaultProfilePolicy)
	team, err := s.TeamProfilePolicy(ctx, "team-p")
	check("regras de fábrica do time", err == nil && team == cp.DefaultTeamProfilePolicy)
	policy.Commands, policy.MaxSkills, policy.MaxLevelKB = true, 2, 1
	must(s.SetProfilePolicy(ctx, policy))
	must(s.SetTeamProfilePolicy(ctx, "team-p", cp.TeamProfilePolicy{Commands: true}))
	saved, _ := s.ProfilePolicy(ctx)
	team, _ = s.TeamProfilePolicy(ctx, "team-p")
	check("regras gravadas", saved == policy && team == cp.TeamProfilePolicy{Commands: true})
	_, err = s.TeamProfilePolicy(ctx, "nao")
	check("regras de um time que não existe", errors.Is(err, cp.ErrNotFound) && errors.Is(s.SetTeamProfilePolicy(ctx, "nao", team), cp.ErrNotFound))

	org, ofTeam, ofAna := cp.ProfileRef{Level: cp.ProfileOrg}, cp.ProfileRef{Level: cp.ProfileTeam, TeamID: "team-p"}, cp.ProfileRef{Level: cp.ProfilePerson, OwnerID: ana.ID}
	item := func(id string, ref cp.ProfileRef, name string, version, size int) cp.ProfileItem {
		return cp.ProfileItem{
			ID: id, ProfileRef: ref, Kind: cp.ProfileSkill, Name: name, Description: "d", Enabled: true, Version: version,
			Hash: fmt.Sprint(id, version), Size: size, AuthorID: ana.ID, Files: map[string]string{"SKILL.md": fmt.Sprint("v", version)},
		}
	}
	must(s.SaveProfileItem(ctx, item("i-org", org, "deploy", 1, 100), policy))
	must(s.SaveProfileItem(ctx, item("i-time", ofTeam, "deploy", 1, 100), policy))
	must(s.SaveProfileItem(ctx, item("i-ana", ofAna, "testes", 1, 500), policy))
	text := item("i-texto", ofAna, "", 1, 100)
	text.Kind = cp.ProfileInstructions
	must(s.SaveProfileItem(ctx, text, policy))

	check("nome repetido no perfil", errors.Is(s.SaveProfileItem(ctx, item("i-x", org, "deploy", 1, 1), policy), cp.ErrConflict))
	check("passa do tamanho", errors.Is(s.SaveProfileItem(ctx, item("i-ana", ofAna, "testes", 2, 925), policy), cp.ErrProfileFull))
	check("versão que não é a seguinte", errors.Is(s.SaveProfileItem(ctx, item("i-ana", ofAna, "testes", 3, 1), policy), cp.ErrProfileStale))
	must(s.SaveProfileItem(ctx, item("i-ana2", ofAna, "outra", 1, 1), policy))
	check("passa do número de skills", errors.Is(s.SaveProfileItem(ctx, item("i-ana3", ofAna, "mais", 1, 1), policy), cp.ErrProfileFull))
	must(s.SetProfileItemState(ctx, "i-ana", false, true))
	must(s.SaveProfileItem(ctx, item("i-ana", ofAna, "provas", 2, 924-1), policy))
	check("nome de outra skill", errors.Is(s.SaveProfileItem(ctx, item("i-ana", ofAna, "outra", 3, 1), policy), cp.ErrConflict))

	list, err := s.ListProfileItems(ctx, []cp.ProfileRef{org, ofAna, {Level: cp.ProfilePerson, OwnerID: bia.ID}}, false)
	ids := []string{}
	for _, i := range list {
		ids = append(ids, i.ID)
		check("a lista não traz o conteúdo", i.Files == nil)
	}
	check(fmt.Sprintf("itens dos perfis pedidos: %v %v", ids, err), slices.Equal(ids, []string{"i-org", "i-texto", "i-ana2", "i-ana"}))
	list, _ = s.ListProfileItems(ctx, []cp.ProfileRef{ofTeam}, true)
	check("com o conteúdo", len(list) == 1 && list[0].Files["SKILL.md"] == "v1" && list[0].ProfileRef == ofTeam)
	now, err := s.GetProfileItem(ctx, "i-ana", 0)
	check("em vigor", err == nil && now.Version == 2 && now.Name == "provas" && now.Files["SKILL.md"] == "v2" && !now.Enabled && now.Required && !now.SavedAt.IsZero())
	old, err := s.GetProfileItem(ctx, "i-ana", 1)
	check("anterior", err == nil && old.Version == 1 && old.Name == "testes" && old.Files["SKILL.md"] == "v1" && !old.Enabled)
	_, err = s.GetProfileItem(ctx, "i-ana", 9)
	check("versão que não existe", errors.Is(err, cp.ErrNotFound))

	for v := 2; v <= cp.KeptProfileVersions+3; v++ {
		must(s.SaveProfileItem(ctx, item("i-org", org, "deploy", v, 10), policy))
	}
	versions, err := s.ProfileVersions(ctx, "i-org")
	check("só as últimas versões", err == nil && len(versions) == cp.KeptProfileVersions && versions[0].Version == cp.KeptProfileVersions+3 && versions[0].Name == "deploy")

	must(s.DismissProfileItem(ctx, bia.ID, "i-org", true))
	must(s.DismissProfileItem(ctx, bia.ID, "i-org", true))
	must(s.DismissProfileItem(ctx, bia.ID, "i-time", true))
	must(s.DismissProfileItem(ctx, bia.ID, "i-time", false))
	must(s.DismissProfileItem(ctx, bia.ID, "nao-existe", true))
	gone, err := s.DismissedProfileItems(ctx, bia.ID)
	check("dispensadas", err == nil && slices.Equal(gone, []string{"i-org"}))
	must(s.DeleteProfileItem(ctx, "i-org"))
	gone, _ = s.DismissedProfileItems(ctx, bia.ID)
	check("apagar leva a dispensa", len(gone) == 0)
	check("apagar de novo", errors.Is(s.DeleteProfileItem(ctx, "i-org"), cp.ErrNotFound) && errors.Is(s.SetProfileItemState(ctx, "i-org", true, true), cp.ErrNotFound))
	must(s.DeleteTeam(ctx, "team-p"))
	_, err = s.GetProfileItem(ctx, "i-time", 0)
	check("o perfil some com o time", errors.Is(err, cp.ErrNotFound))

	testSandboxProfile(t, s, ana)
	testPlaybooks(t, s)
	testProfileRace(t, s, bia)
}

func testSandboxProfile(t *testing.T, s cp.Store, owner cp.User) {
	p := cp.SandboxProfile{SandboxID: "sbx-perfil", OfferedHash: "h1", OfferedLayers: []cp.ProfileLayer{{Level: cp.ProfileOrg, ItemID: "i", Version: 3, Hash: "x"}}}
	if err := s.SetSandboxProfile(ctx, p); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("sandbox que não existe: %v", err)
	}
	if err := s.CreateSandbox(ctx, cp.Sandbox{ID: p.SandboxID, OwnerID: owner.ID, Blueprint: "linux", State: cp.StateRunning}, cp.Quota{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SandboxProfile(ctx, p.SandboxID); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("antes de buscar: %v", err)
	}
	if err := s.SetSandboxProfile(ctx, p); err != nil {
		t.Fatal(err)
	}
	if got, err := s.SandboxProfile(ctx, p.SandboxID); err != nil || got.OfferedHash != "h1" || got.OfferedLayers[0].Version != 3 || !got.AppliedAt.IsZero() {
		t.Errorf("oferecido: %+v %v", got, err)
	}
	p.AppliedHash, p.AppliedLayers, p.Error, p.AppliedAt = "h1", p.OfferedLayers, "faltou uma", time.Now().UTC()
	p.FailureAuditedAt, p.MCP = p.AppliedAt, true
	if err := s.SetSandboxProfile(ctx, p); err != nil {
		t.Fatal(err)
	}
	if got, err := s.SandboxProfile(ctx, p.SandboxID); err != nil || got.AppliedHash != "h1" || len(got.AppliedLayers) != 1 || got.Error == "" || got.AppliedAt.IsZero() || got.FailureAuditedAt.IsZero() || !got.MCP {
		t.Errorf("aplicado: %+v %v", got, err)
	}
	if err := s.DeleteSandbox(ctx, p.SandboxID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SandboxProfile(ctx, p.SandboxID); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("some com a sandbox: %v", err)
	}
}

// testProfileRace grava ao mesmo tempo mais do que cabe: o limite vale na soma.
func testProfileRace(t *testing.T, s cp.Store, owner cp.User) {
	limits := cp.ProfilePolicy{MaxSkills: 100, MaxLevelKB: 1}
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			_ = s.SaveProfileItem(ctx, cp.ProfileItem{
				ID: fmt.Sprint("corrida-", i), ProfileRef: cp.ProfileRef{Level: cp.ProfilePerson, OwnerID: owner.ID}, Kind: cp.ProfileSkill,
				Name: fmt.Sprint("s", i), Version: 1, Size: 400, AuthorID: owner.ID, Files: map[string]string{"SKILL.md": strings.Repeat("x", 400)},
			}, limits)
		})
	}
	wg.Wait()
	list, err := s.ListProfileItems(ctx, []cp.ProfileRef{{Level: cp.ProfilePerson, OwnerID: owner.ID}}, false)
	if err != nil || len(list) != 2 {
		t.Errorf("gravações simultâneas passaram do limite: %d itens, %v", len(list), err)
	}
}

func testPlaybooks(t *testing.T, s cp.Store) {
	owner, _ := s.UpsertUser(ctx, cp.User{Subject: "p3", Email: "caio@x.com", Name: "Caio", Role: cp.RoleDev})
	check := func(what string, ok bool) {
		t.Helper()
		if !ok {
			t.Errorf("%s", what)
		}
	}
	limits := cp.DefaultProfilePolicy
	limits.MaxPlaybooks, limits.MaxLevelKB = 1, 1
	item := func(id, kind, name string, size int) cp.ProfileItem {
		return cp.ProfileItem{ID: id, ProfileRef: cp.ProfileRef{Level: cp.ProfilePerson, OwnerID: owner.ID}, Kind: kind, Name: name, Enabled: true, Version: 1, Size: size, Files: map[string]string{"a": "b"}}
	}
	check("não ocupa o tamanho do perfil", s.SaveProfileItem(ctx, item("p-1", cp.ProfilePlaybook, "igual", 5000), limits) == nil)
	check("mesmo nome de uma skill", s.SaveProfileItem(ctx, item("p-s", cp.ProfileSkill, "igual", 10), limits) == nil)
	check("passa do número de playbooks", errors.Is(s.SaveProfileItem(ctx, item("p-2", cp.ProfilePlaybook, "outro", 1), limits), cp.ErrProfileFull))
	check("nome repetido", errors.Is(s.SaveProfileItem(ctx, item("p-3", cp.ProfilePlaybook, "igual", 1), cp.DefaultProfilePolicy), cp.ErrConflict))

	check("conta", s.CountPlaybookUse(ctx, "p-1") == nil && s.CountPlaybookUse(ctx, "p-1") == nil)
	check("só playbooks contam", errors.Is(s.CountPlaybookUse(ctx, "p-s"), cp.ErrNotFound) && errors.Is(s.CountPlaybookUse(ctx, "nao"), cp.ErrNotFound))
	got, err := s.GetProfileItem(ctx, "p-1", 0)
	check(fmt.Sprintf("usos: %+v %v", got, err), err == nil && got.Uses == 2)
	next := item("p-1", cp.ProfilePlaybook, "igual", 1)
	next.Version = 2
	check("versão nova", s.SaveProfileItem(ctx, next, limits) == nil)
	got, _ = s.GetProfileItem(ctx, "p-1", 0)
	check("uma versão nova não zera a contagem", got.Uses == 2 && got.Version == 2)

	pinned := &cp.TriggerPlaybook{ID: "p-1", Version: 1, Values: map[string]string{"a": "b"}, Event: map[string]string{}, Content: cp.Playbook{Name: "igual", Text: "x"}}
	check("gatilho com playbook", s.CreateTrigger(ctx, cp.Trigger{ID: "trg-p", Provider: "gitlab", OwnerID: owner.ID, Blueprint: "linux", Instructions: "x", Playbook: pinned}) == nil)
	list, err := s.PlaybookTriggers(ctx, "p-1")
	check("onde está em uso", err == nil && len(list) == 1 && list[0].ID == "trg-p" && list[0].Playbook.Version == 1 && list[0].Playbook.Content.Text == "x")
	check("apagar", s.DeleteProfileItem(ctx, "p-1") == nil)
	kept, _ := s.GetTrigger(ctx, "trg-p")
	check("o gatilho guarda a cópia", kept.Playbook != nil && kept.Playbook.Content.Name == "igual")
	newer := *pinned
	newer.Version = 2
	check("aceita a versão nova", s.SetTriggerInstructions(ctx, kept, "x2", &newer) == nil)
	check("quem leu a versão antes não a desfaz", errors.Is(s.SetTriggerInstructions(ctx, kept, "x", pinned), cp.ErrConflict))
	moved := kept
	moved.Name = "outro"
	check("nem pelo agendamento", errors.Is(s.UpdateSchedule(ctx, kept, moved), cp.ErrConflict))
	kept, _ = s.GetTrigger(ctx, "trg-p")
	check("segue na nova", kept.Instructions == "x2" && kept.Playbook.Version == 2)
	check("solta o playbook", s.SetTriggerInstructions(ctx, kept, "y", nil) == nil)
	check("quem a leu com playbook não grava mais", errors.Is(s.SetTriggerInstructions(ctx, kept, "x", &newer), cp.ErrConflict))
	kept, _ = s.GetTrigger(ctx, "trg-p")
	check("sem playbook", kept.Playbook == nil && kept.Instructions == "y")

	check("pedido de uma sandbox que não existe", errors.Is(s.SetFirstPrompt(ctx, "nao", cp.FirstPrompt{Text: "x"}), cp.ErrNotFound))
	check("sandbox", s.CreateSandbox(ctx, cp.Sandbox{ID: "sbx-pedido", OwnerID: owner.ID, Blueprint: "linux", State: cp.StateRunning}, cp.Quota{}) == nil)
	_, err = s.FirstPrompt(ctx, "sbx-pedido")
	check("sem pedido", errors.Is(err, cp.ErrNotFound))
	one, two := cp.FirstPrompt{Text: "um"}, cp.FirstPrompt{Text: "dois", Agent: "claude"}
	check("guarda e troca", s.SetFirstPrompt(ctx, "sbx-pedido", one) == nil && s.SetFirstPrompt(ctx, "sbx-pedido", two) == nil)
	saved, _ := s.FirstPrompt(ctx, "sbx-pedido")
	check("o último", saved == two)
	var taken atomic.Int32
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if p, err := s.TakeFirstPrompt(ctx, "sbx-pedido"); err == nil && p == two {
				taken.Add(1)
			}
		})
	}
	wg.Wait()
	check("só uma sessão o retira", taken.Load() == 1)
	_ = s.SetFirstPrompt(ctx, "sbx-pedido", one)
	check("some com a sandbox", s.DeleteSandbox(ctx, "sbx-pedido") == nil)
	_, err = s.FirstPrompt(ctx, "sbx-pedido")
	check("sumiu", errors.Is(err, cp.ErrNotFound))
}
