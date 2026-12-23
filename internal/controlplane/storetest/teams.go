package storetest

import (
	"errors"
	"reflect"
	"slices"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
)

func testTeams(t *testing.T, s cp.Store) {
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
	org, err := s.Organization(ctx)
	check("organização de fábrica", err == nil && org.Revision != "" && reflect.DeepEqual(cp.Organization{Name: org.Name, Policy: org.Policy}, cp.DefaultOrganization))
	first := org.Revision
	org = cp.Organization{Name: "Acme"}
	must(s.SetOrganization(ctx, org))

	// Quem viu as regras de antes não troca as de agora; quem viu as de agora, sim.
	check("a organização mudou desde então", errors.Is(s.SetOrganization(ctx, cp.Organization{Name: "Velha", Revision: first}), cp.ErrPolicyChanged))
	org, err = s.Organization(ctx)
	check("a recusa não muda nada", err == nil && org.Name == "Acme" && org.Revision != first)
	must(s.SetOrganization(ctx, org))

	testSecurityRules(t, s)
	must(s.SetOrganization(ctx, cp.Organization{Name: "Acme"}))
	org, err = s.Organization(ctx)
	must(err)

	// Os repositórios: abertos de fábrica, e à parte do nome e das regras.
	rule, err := s.OrganizationRepos(ctx)
	check("a organização libera todos os repositórios", err == nil && rule.Equal(cp.AllRepos))
	must(s.SetOrganizationRepos(ctx, cp.AllRepos, cp.RepoRule{Only: []string{"gitlab.com/acme"}}))
	check("quem viu a lista antiga da organização não a troca", errors.Is(s.SetOrganizationRepos(ctx, cp.AllRepos, cp.AllRepos), cp.ErrRepoRuleChanged))
	must(s.SetOrganization(ctx, org))
	rule, err = s.OrganizationRepos(ctx)
	check("a lista da organização", err == nil && rule.Equal(cp.RepoRule{Only: []string{"gitlab.com/acme"}}))

	ana, _ := s.UpsertUser(ctx, cp.User{Subject: "kc|t1", Email: "ana@x.com", Name: "Ana", Role: cp.RoleAdmin})
	bia, _ := s.UpsertUser(ctx, cp.User{Subject: "kc|t2", Email: "bia@x.com", Name: "bia", Role: cp.RoleDev})
	check("sem times", ana.Teams != nil && len(ana.Teams) == 0)

	must(s.CreateTeam(ctx, cp.Team{ID: "team-b", Name: "Web", Policy: cp.Unrestricted}))
	must(s.CreateTeam(ctx, cp.Team{ID: "team-a", Name: "dados"}))
	check("nome repetido", errors.Is(s.CreateTeam(ctx, cp.Team{ID: "team-c", Name: "WEB"}), cp.ErrConflict))
	check("renomear para um que existe", errors.Is(s.UpdateTeam(ctx, cp.Team{ID: "team-a", Name: "web"}), cp.ErrConflict))
	check("time que não existe", errors.Is(s.UpdateTeam(ctx, cp.Team{ID: "nao", Name: "x"}), cp.ErrNotFound) && errors.Is(s.DeleteTeam(ctx, "nao"), cp.ErrNotFound))
	before, err := s.GetTeam(ctx, "team-a")
	must(err)
	must(s.UpdateTeam(ctx, cp.Team{ID: "team-a", Name: "Dados", Policy: cp.TeamPolicy{NoWebhooks: true}, Revision: before.Revision}))
	check("o time mudou desde então", errors.Is(s.UpdateTeam(ctx, before), cp.ErrPolicyChanged))
	before.ID = "nao"
	check("com revisão, um time que não existe", errors.Is(s.UpdateTeam(ctx, before), cp.ErrNotFound))
	must(s.UpdateTeam(ctx, cp.Team{ID: "team-a", Name: "Dados", Policy: cp.TeamPolicy{}}))

	rule, err = s.TeamRepos(ctx, "team-a")
	check("o time novo só segue a organização", err == nil && rule.Equal(cp.AllRepos))
	must(s.SetTeamRepos(ctx, "team-a", cp.AllRepos, cp.RepoRule{Only: []string{}}))
	check("nem a do time", errors.Is(s.SetTeamRepos(ctx, "team-a", cp.AllRepos, cp.AllRepos), cp.ErrRepoRuleChanged))
	must(s.UpdateTeam(ctx, cp.Team{ID: "team-a", Name: "Dados"}))
	rule, err = s.TeamRepos(ctx, "team-a")
	other, _ := s.TeamRepos(ctx, "team-b")
	check("uma lista vazia não é o mesmo que todos", err == nil && !rule.All && rule.Only != nil && other.All)
	_, err = s.TeamRepos(ctx, "nao")
	check("lista de um time que não existe", errors.Is(err, cp.ErrNotFound) && errors.Is(s.SetTeamRepos(ctx, "nao", cp.AllRepos, cp.AllRepos), cp.ErrNotFound))

	must(s.AddMember(ctx, "team-b", bia.ID, cp.TeamMember))
	must(s.AddMember(ctx, "team-b", ana.ID, cp.TeamMember))
	check("incluir quem já está no time", errors.Is(s.AddMember(ctx, "team-b", ana.ID, cp.TeamMaintainer), cp.ErrConflict))
	must(s.SetMemberRole(ctx, "team-b", ana.ID, cp.TeamMaintainer))
	check("mudar o papel de quem não está no time", errors.Is(s.SetMemberRole(ctx, "team-a", bia.ID, cp.TeamMember), cp.ErrNotFound))
	must(s.AddMember(ctx, "team-a", ana.ID, cp.TeamMember))
	check("time ou pessoa que não existe", errors.Is(s.AddMember(ctx, "nao", ana.ID, cp.TeamMember), cp.ErrNotFound) &&
		errors.Is(s.AddMember(ctx, "team-a", "nao", cp.TeamMember), cp.ErrNotFound))
	members, err := s.ListMembers(ctx, "team-b")
	check("membros por nome", err == nil && slices.Equal(members, []cp.Member{
		{UserID: ana.ID, Name: "Ana", Email: "ana@x.com", Role: cp.TeamMaintainer}, {UserID: bia.ID, Name: "bia", Email: "bia@x.com", Role: cp.TeamMember},
	}))
	web, err := s.GetTeam(ctx, "team-b")
	check("time", err == nil && web.Name == "Web" && web.Members == 2 && reflect.DeepEqual(web.Policy, cp.Unrestricted) && !web.CreatedAt.IsZero())
	_, err = s.GetTeam(ctx, "nao")
	check("ler um time que não existe", errors.Is(err, cp.ErrNotFound))
	list, err := s.ListTeams(ctx)
	check("times por nome", err == nil && len(list) == 2 && list[0].Name == "Dados" && list[1].Members == 2)

	// A pessoa vem com os times por todos os caminhos em que é lida.
	want := []cp.Membership{
		{TeamID: "team-a", Name: "Dados", Role: cp.TeamMember},
		{TeamID: "team-b", Name: "Web", Role: cp.TeamMaintainer, Team: cp.Unrestricted},
	}
	must(s.CreateWebSession(ctx, "tk-times", ana.ID, time.Now().Add(time.Hour)))
	byID, _ := s.GetUser(ctx, ana.ID)
	bySession, _ := s.WebSessionUser(ctx, "tk-times", time.Now())
	byLogin, _ := s.UpsertUser(ctx, cp.User{Subject: "kc|t1", Email: "ana@x.com", Name: "Ana", Role: cp.RoleAdmin})
	for how, u := range map[string]cp.User{"id": byID, "sessão": bySession, "login": byLogin} {
		check("times da pessoa pelo "+how, reflect.DeepEqual(u.Teams, want))
	}

	testTeamResources(t, s, ana, bia)

	// Nunca sem administrador, nem quando é o provedor de login que rebaixa.
	kept, err := s.UpsertUser(ctx, cp.User{Subject: "kc|t1", Email: "ana@x.com", Name: "Ana Maria", Role: cp.RoleDev})
	check("o provedor rebaixa o último admin", err == nil && kept.Role == cp.RoleAdmin && kept.Name == "Ana Maria")
	bia, err = s.UpsertUser(ctx, cp.User{Subject: "kc|t2", Email: "bia@x.com", Name: "bia", Role: cp.RoleAuditor})
	check("o provedor muda o papel de quem não é o último admin", err == nil && bia.Role == cp.RoleAuditor)
	check("rebaixar o último admin", errors.Is(s.SetUserAccess(ctx, ana.ID, cp.RoleAuditor, false), cp.ErrConflict))
	check("bloquear o último admin", errors.Is(s.SetUserAccess(ctx, ana.ID, cp.RoleAdmin, true), cp.ErrConflict))
	must(s.SetUserAccess(ctx, bia.ID, cp.RoleAdmin, true))
	check("um admin bloqueado não conta", errors.Is(s.SetUserAccess(ctx, ana.ID, cp.RoleDev, false), cp.ErrConflict))
	must(s.SetUserAccess(ctx, bia.ID, cp.RoleAdmin, false))
	must(s.SetUserAccess(ctx, ana.ID, cp.RoleAuditor, false))
	ana, _ = s.GetUser(ctx, ana.ID)
	check("auditor", ana.Role == cp.RoleAuditor)
}

// testTeamResources confere quem alcança os recursos do time e o que acontece
// com eles quando a pessoa sai ou o time acaba.
func testTeamResources(t *testing.T, s cp.Store, ana, bia cp.User) {
	add := func(id, owner, team string) []error {
		return []error{
			s.CreateSandbox(ctx, cp.Sandbox{ID: id, OwnerID: owner, TeamID: team, Blueprint: "linux", State: cp.StateRunning}, cp.Quota{}),
			s.CreateTrigger(ctx, cp.Trigger{ID: id, Provider: "gitlab", OwnerID: owner, TeamID: team, AllowedUsers: []string{}}),
			s.CreateMemory(ctx, cp.Memory{ID: id, OwnerID: owner, TeamID: team, Title: id, Summary: "s", Content: "c"}),
		}
	}
	for _, r := range [][3]string{{"res-ana", ana.ID, "team-b"}, {"res-bia", bia.ID, "team-b"}, {"res-so-bia", bia.ID, ""}, {"res-dados", ana.ID, "team-a"}} {
		for i, err := range add(r[0], r[1], r[2]) {
			if err != nil {
				t.Fatalf("%s, recurso %d: %v", r[0], i, err)
			}
		}
	}
	// A origem do workspace não é um time em que ela esteja: não prende nem some.
	origin := cp.Sandbox{ID: "res-origem", OwnerID: bia.ID, OriginTeam: "team-a", Blueprint: "linux", State: cp.StateRunning}
	if err := s.CreateSandbox(ctx, origin, cp.Quota{}); err != nil {
		t.Fatal(err)
	}
	if sb, err := s.GetSandbox(ctx, origin.ID); err != nil || sb.OriginTeam != "team-a" || sb.TeamID != "" {
		t.Errorf("origem: %+v %v", sb, err)
	}
	if err := s.DeleteSandbox(ctx, origin.ID); err != nil {
		t.Fatal(err)
	}
	for i, err := range add("res-fora", bia.ID, "team-a") {
		if !errors.Is(err, cp.ErrInvalidInput) {
			t.Errorf("recurso %d num time de que a dona não faz parte: %v", i, err)
		}
	}
	for _, b := range []cp.Blueprint{
		{ID: "bp-ana", CreatedBy: ana.ID, TeamID: "team-b", Private: true, Source: cp.BlueprintSnapshot},
		{ID: "bp-bia", CreatedBy: bia.ID, TeamID: "team-b", OriginTeam: "team-b", Private: true, Source: cp.BlueprintSnapshot},
	} {
		if err := s.CreateBlueprint(ctx, b); err != nil {
			t.Fatal(err)
		}
	}

	for name, b := range map[string]cp.Blueprint{
		"de que a dona não faz parte": {ID: "bp-fora", CreatedBy: bia.ID, TeamID: "team-a"},
		"que não existe":              {ID: "bp-fora", CreatedBy: bia.ID, TeamID: "nao"},
	} {
		if err := s.CreateBlueprint(ctx, b); !errors.Is(err, cp.ErrInvalidInput) {
			t.Errorf("blueprint num time %s: %v", name, err)
		}
	}

	expect := func(when string, reach cp.Reach, want ...string) {
		t.Helper()
		sandboxes, err1 := s.ListSandboxes(ctx, reach)
		triggers, err2 := s.ListTriggers(ctx, reach)
		memories, err3 := s.ListMemories(ctx, reach)
		if err := errors.Join(err1, err2, err3); err != nil {
			t.Fatal(err)
		}
		got := map[string][]string{"sandboxes": {}, "gatilhos": {}, "notas": {}}
		for _, r := range sandboxes {
			got["sandboxes"] = append(got["sandboxes"], r.ID+"="+r.TeamID)
		}
		for _, r := range triggers {
			got["gatilhos"] = append(got["gatilhos"], r.ID+"="+r.TeamID)
		}
		for _, r := range memories {
			got["notas"] = append(got["notas"], r.ID+"="+r.TeamID)
		}
		slices.Sort(want)
		for kind, list := range got {
			slices.Sort(list)
			if !slices.Equal(list, want) {
				t.Errorf("%s, %s: %v, esperado %v", when, kind, list, want)
			}
		}
	}
	ofBia := cp.Reach{OwnerID: bia.ID, TeamIDs: []string{"team-b"}}
	expect("a Bia e o time dela", ofBia, "res-ana=team-b", "res-bia=team-b", "res-so-bia=")
	expect("só os da Bia", cp.OwnedBy(bia.ID), "res-bia=team-b", "res-so-bia=")
	expect("todos", cp.Everything, "res-ana=team-b", "res-bia=team-b", "res-so-bia=", "res-dados=team-a")
	expect("ninguém", cp.Reach{})

	if m, err := s.GetMemory(ctx, "res-ana"); err != nil || m.TeamID != "team-b" || m.OwnerID != ana.ID || m.Content != "c" {
		t.Errorf("GetMemory: %+v %v", m, err)
	}
	if _, err := s.GetMemory(ctx, "nao"); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("nota que não existe: %v", err)
	}
	// O agendamento troca de time, mas só para um do dono, e leva a sandbox das execuções.
	if err := s.CreateTask(ctx, cp.Task{ID: "tsk-time", TriggerID: "res-ana", OwnerID: ana.ID, SandboxID: "res-ana", State: cp.TaskDone}); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateSchedule(ctx, cp.Trigger{TeamID: "team-b"}, cp.Trigger{ID: "res-ana", TeamID: "team-a"}); err != nil {
		t.Fatal(err)
	}
	if tr, _ := s.GetTrigger(ctx, "res-ana"); tr.TeamID != "team-a" {
		t.Errorf("time do agendamento: %+v", tr)
	}
	if err := s.UpdateSchedule(ctx, cp.Trigger{TeamID: "team-b"}, cp.Trigger{ID: "res-bia", TeamID: "team-a"}); !errors.Is(err, cp.ErrInvalidInput) {
		t.Errorf("agendamento num time alheio: %v", err)
	}
	if sb, _ := s.GetSandbox(ctx, "res-ana"); sb.TeamID != "team-a" {
		t.Errorf("a sandbox das execuções não acompanhou o agendamento: %+v", sb)
	}
	if sb, _ := s.GetSandbox(ctx, "res-dados"); sb.TeamID != "team-a" {
		t.Errorf("mexeu na sandbox de outro agendamento: %+v", sb)
	}
	// Quem editava a versão antiga não desfaz a troca de time nem a do que roda.
	for name, old := range map[string]cp.Trigger{
		"time": {TeamID: "team-b"}, "repositório": {TeamID: "team-a", RepoURL: "x"}, "blueprint": {TeamID: "team-a", Blueprint: "x"},
		"modo de permissão": {TeamID: "team-a", PermissionMode: "x"},
	} {
		if err := s.UpdateSchedule(ctx, old, cp.Trigger{ID: "res-ana", TeamID: "team-b"}); !errors.Is(err, cp.ErrConflict) {
			t.Errorf("edição sobre outro %s: %v", name, err)
		}
	}
	if err := s.UpdateSchedule(ctx, cp.Trigger{TeamID: "team-a"}, cp.Trigger{ID: "res-ana", TeamID: "team-b"}); err != nil {
		t.Fatal(err)
	}

	blueprintTeams := func() string {
		list, _ := s.ListBlueprints(ctx)
		out := ""
		for _, b := range list {
			out += b.ID + "=" + b.TeamID + "<" + b.OriginTeam + ";"
		}
		return out
	}
	// Quem sai leva o que é seu; o dos outros fica.
	if err := s.RemoveMember(ctx, "team-b", bia.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.RemoveMember(ctx, "team-b", bia.ID); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("tirar quem já saiu: %v", err)
	}
	expect("depois que a Bia saiu", cp.Everything, "res-ana=team-b", "res-bia=", "res-so-bia=", "res-dados=team-a")
	if got := blueprintTeams(); got != "bp-ana=team-b<;bp-bia=<team-b;" {
		t.Errorf("blueprints depois que a Bia saiu: %s", got)
	}
	if err := s.DeleteTeam(ctx, "team-b"); err != nil {
		t.Fatal(err)
	}
	expect("sem o time", cp.Everything, "res-ana=", "res-bia=", "res-so-bia=", "res-dados=team-a")
	if got := blueprintTeams(); got != "bp-ana=<;bp-bia=<team-b;" {
		t.Errorf("blueprints sem o time: %s", got)
	}
}

// testSecurityRules: as regras de segurança da organização mudam juntas ou não mudam.
func testSecurityRules(t *testing.T, s cp.Store) {
	t.Helper()
	ctx := t.Context()
	read := func() cp.SecurityRules {
		t.Helper()
		r, err := s.SecurityRules(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	first := read()
	if want := (cp.SecurityRules{APITokens: cp.DefaultAPITokenPolicy, Profiles: cp.DefaultProfilePolicy}); !reflect.DeepEqual(first, want) {
		t.Fatalf("regras de fábrica: %+v", first)
	}
	next := first
	next.NoWebhooks, next.Sandbox.Docker = true, new(false)
	next.APITokens.Enabled, next.Profiles.Commands = true, true
	if err := s.SetSecurityRules(ctx, next, first.Revision(), cp.AuditEntry{Action: "organization.policy_apply", Detail: "teste"}); err != nil {
		t.Fatal(err)
	}
	if got := read(); !reflect.DeepEqual(got, next) {
		t.Fatalf("depois de gravar: %+v", got)
	}

	// Uma mudança em qualquer das partes, por outra tela, recusa quem viu a de antes.
	for name, change := range map[string]func() error{
		"tokens":      func() error { return s.SetAPITokenPolicy(ctx, cp.DefaultAPITokenPolicy) },
		"skills":      func() error { return s.SetProfilePolicy(ctx, cp.DefaultProfilePolicy) },
		"organização": func() error { return s.SetOrganization(ctx, cp.Organization{Name: "Acme"}) },
	} {
		seen := read()
		if err := change(); err != nil {
			t.Fatal(err)
		}
		now := read()
		if err := s.SetSecurityRules(ctx, next, seen.Revision(), cp.AuditEntry{Action: "organization.policy_apply", Detail: "teste"}); !errors.Is(err, cp.ErrPolicyChanged) {
			t.Errorf("%s mudaram desde então: %v", name, err)
		}
		if got := read(); !reflect.DeepEqual(got, now) {
			t.Errorf("%s: a recusa mudou %+v para %+v", name, now, got)
		}
	}

	// De dois pedidos com a mesma revisão, só um grava.
	seen, results := read(), make(chan error, 8)
	for i := range cap(results) {
		go func() {
			r := seen
			r.APITokens.MaxDays = i + 1
			results <- s.SetSecurityRules(ctx, r, seen.Revision(), cp.AuditEntry{Action: "organization.policy_apply", Detail: "teste"})
		}()
	}
	won := 0
	for range cap(results) {
		if err := <-results; err == nil {
			won++
		} else if !errors.Is(err, cp.ErrPolicyChanged) {
			t.Error(err)
		}
	}
	if won != 1 {
		t.Errorf("%d pedidos simultâneos gravaram", won)
	}
	// A auditoria entra com a mudança, e a recusa não deixa rastro: a primeira e a que venceu.
	log, err := s.PageAudit(ctx, cp.PageQuery{Limit: 200})
	written := 0
	for _, a := range log {
		if a.Action == "organization.policy_apply" && a.Detail == "teste" {
			written++
		}
	}
	if err != nil || written != 2 {
		t.Errorf("%d registros na auditoria, e não 2: %v", written, err)
	}
	if err := s.SetSecurityRules(ctx, first, read().Revision(), cp.AuditEntry{Action: "organization.policy_apply"}); err != nil {
		t.Fatal(err)
	}
}
