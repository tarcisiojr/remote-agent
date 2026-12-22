package teams_test

import (
	"errors"
	"strings"
	"testing"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/storetest"
	"remote-agents/internal/controlplane/teams"
)

func TestListasDaOrganizacaoEDoTime(t *testing.T) {
	e := cptest.Setup(t, nil, nil)
	s := teams.New(e.Store, e.Svc, cptest.NoAccounts{})
	e.Team(t, "web", map[*cp.User]cp.TeamRole{&e.Ana: cp.TeamMaintainer, &e.Bia: cp.TeamMember})
	rule := cp.RepoRule{Only: []string{"https://GitLab.com/acme/", "gitlab.com/acme"}}
	open := cp.RepoRuleChange{Only: rule.Only, Previous: cp.AllRepos}

	// Só quem administra muda; o maintainer e o membro do time veem a do time.
	for name, u := range map[string]cp.User{"maintainer": e.Ana, "membro": e.Bia} {
		_, err1 := s.OrganizationRepos(ctx, u)
		_, err2 := s.SetOrganizationRepos(ctx, u, open)
		_, err3 := s.OrganizationImpact(ctx, u, rule)
		for _, err := range []error{err1, err2, err3} {
			if !errors.Is(err, cp.ErrForbidden) {
				t.Errorf("%s na organização: %v", name, err)
			}
		}
		_, err1 = s.SetTeamRepos(ctx, u, "web", open)
		_, err2 = s.TeamImpact(ctx, u, "web", rule)
		if !errors.Is(err1, cp.ErrNotFound) || !errors.Is(err2, cp.ErrNotFound) {
			t.Errorf("%s no time: %v %v", name, err1, err2)
		}
		if got, err := s.TeamRepos(ctx, u, "web"); err != nil || !got.All {
			t.Errorf("%s lendo a do time: %+v %v", name, got, err)
		}
	}
	if got, err := s.SetOrganizationRepos(ctx, e.Admin, open); err != nil || strings.Join(got.Only, " ") != "gitlab.com/acme" {
		t.Errorf("organização: %+v %v", got, err)
	}
	if got, err := s.SetTeamRepos(ctx, e.Admin, "web", cp.RepoRuleChange{Previous: cp.AllRepos}); err != nil || got.All || got.Only == nil {
		t.Errorf("time: %+v %v", got, err)
	}
	// Quem ainda vê a lista aberta não desfaz o que outra pessoa acabou de fechar.
	stale := cp.RepoRuleChange{All: true, Previous: cp.AllRepos}
	_, stale1 := s.SetOrganizationRepos(ctx, e.Admin, stale)
	_, stale2 := s.SetTeamRepos(ctx, e.Admin, "web", stale)
	if !errors.Is(stale1, cp.ErrRepoRuleChanged) || !errors.Is(stale2, cp.ErrRepoRuleChanged) {
		t.Errorf("lista que mudou no meio: %v %v", stale1, stale2)
	}
	bad := cp.RepoRule{Only: []string{"acme"}}
	_, err1 := s.SetOrganizationRepos(ctx, e.Admin, cp.RepoRuleChange{Only: bad.Only, Previous: cp.AllRepos})
	_, err2 := s.SetTeamRepos(ctx, e.Admin, "web", cp.RepoRuleChange{Only: bad.Only})
	_, err3 := s.OrganizationImpact(ctx, e.Admin, bad)
	for _, err := range []error{err1, err2, err3} {
		if !errors.Is(err, cp.ErrInvalidInput) {
			t.Errorf("sem servidor: %v", err)
		}
	}
	// Mudar o nome ou as regras do time e da organização não mexe nas listas.
	if _, err := s.Update(ctx, e.Admin, "web", "Web", teams.PolicyChange{MaintainersEdit: true}, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetOrganization(ctx, e.Admin, "Acme", teams.PolicyChange{}, ""); err != nil {
		t.Fatal(err)
	}
	org, err := s.OrganizationRepos(ctx, e.Admin)
	team, err2 := s.TeamRepos(ctx, e.Admin, "web")
	if err := errors.Join(err, err2); err != nil || org.All || team.All {
		t.Errorf("as listas reabriram: %+v %+v %v", org, team, err)
	}
	if got := audited(t, e); !strings.Contains(got, "Ops organization.repositories (só 1: gitlab.com/acme)") || !strings.Contains(got, "Ops team.repositories (só 0: )") {
		t.Errorf("auditoria: %s", got)
	}
}

func TestImpactoSoContaQuantidades(t *testing.T) {
	e := cptest.Setup(t, nil, nil)
	db := storetest.NewFaulty(e.Store)
	s := teams.New(db, e.Svc, cptest.NoAccounts{})
	e.Team(t, "web", map[*cp.User]cp.TeamRole{&e.Ana: cp.TeamMember})
	sandbox := func(id, team, repo, pool string, state cp.SandboxState) error {
		return e.Store.CreateSandbox(ctx, cp.Sandbox{ID: id, OwnerID: e.Ana.ID, TeamID: team, RepoURL: repo, Pool: pool, State: state}, cp.Quota{})
	}
	trigger := func(id, team, provider, repo string) error {
		return e.Store.CreateTrigger(ctx, cp.Trigger{ID: id, OwnerID: e.Ana.ID, TeamID: team, Provider: provider, RepoURL: repo})
	}
	const api, other = "https://gitlab.com/acme/api", "https://gitlab.com/outro/x"
	err := errors.Join(
		sandbox("a", "web", api, "", cp.StateRunning), sandbox("b", "", api, "", cp.StateSuspended), sandbox("c", "", other, "", cp.StateRunning),
		sandbox("sem-repo", "web", "", "", cp.StateRunning), sandbox("reserva", "web", other, "t", cp.StateSuspended), sandbox("saindo", "web", other, "", cp.StateDeleting),
		trigger("t", "web", cp.ProviderGitLab, api), trigger("u", "", cp.ProviderGitLab, other), trigger("s", "web", cp.ProviderSchedule, other), trigger("sem", "web", cp.ProviderSchedule, ""),
	)
	if err != nil {
		t.Fatal(err)
	}
	acme, none := cp.RepoRule{Only: []string{"gitlab.com/acme"}}, cp.RepoRule{}
	for name, c := range map[string]struct {
		rule      cp.RepoRule
		org, team teams.RepoImpact
	}{
		"todos":  {cp.AllRepos, teams.RepoImpact{}, teams.RepoImpact{}},
		"grupo":  {acme, teams.RepoImpact{Sandboxes: 1, Triggers: 1, Schedules: 1}, teams.RepoImpact{Schedules: 1}},
		"nenhum": {none, teams.RepoImpact{Sandboxes: 3, Triggers: 2, Schedules: 1}, teams.RepoImpact{Sandboxes: 1, Triggers: 1, Schedules: 1}},
	} {
		org, err1 := s.OrganizationImpact(ctx, e.Admin, c.rule)
		team, err2 := s.TeamImpact(ctx, e.Admin, "web", c.rule)
		if err := errors.Join(err1, err2); err != nil || org != c.org || team != c.team {
			t.Errorf("%s: %+v %+v %v", name, org, team, err)
		}
	}
	for _, method := range []string{"OrganizationRepos", "TeamRepos", "ListSandboxes", "ListTriggers"} {
		db.Fail(method)
		_, err1 := s.OrganizationImpact(ctx, e.Admin, acme)
		_, err2 := s.TeamImpact(ctx, e.Admin, "web", acme)
		if !errors.Is(errors.Join(err1, err2), storetest.ErrInjected) {
			t.Errorf("%s: %v %v", method, err1, err2)
		}
	}
	change := cp.RepoRuleChange{Only: acme.Only, Previous: cp.AllRepos}
	for method, run := range map[string]func() error{
		"SetOrganizationRepos": func() error { _, err := s.SetOrganizationRepos(ctx, e.Admin, change); return err },
		"SetTeamRepos":         func() error { _, err := s.SetTeamRepos(ctx, e.Admin, "web", change); return err },
	} {
		db.Fail(method)
		if err := run(); !errors.Is(err, storetest.ErrInjected) {
			t.Errorf("%s: %v", method, err)
		}
	}
	if strings.Contains(audited(t, e), "repositories") {
		t.Error("o que falhou não vai para a auditoria")
	}
}
