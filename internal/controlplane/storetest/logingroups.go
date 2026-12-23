package storetest

import (
	"errors"
	"reflect"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
)

func testLoginGroups(t *testing.T, s cp.Store) {
	check := func(what string, ok bool) {
		t.Helper()
		if !ok {
			t.Errorf("%s: não confere", what)
		}
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	ana, err := s.UpsertUser(ctx, cp.User{Subject: "idp-g|ana", Email: "ana@x.com", Name: "Ana", Role: cp.RoleDev})
	must(err)
	bia, err := s.UpsertUser(ctx, cp.User{Subject: "idp-g|bia", Email: "bia@x.com", Name: "Bia", Role: cp.RoleDev})
	must(err)
	for _, id := range []string{"tg-a", "tg-b"} {
		must(s.CreateTeam(ctx, cp.Team{ID: id, Name: id, Policy: cp.Unrestricted}))
	}
	provider := cp.LoginProvider{ID: "idp-g", Name: "Acme", Kind: cp.LoginOIDC, IssuerURL: "https://login.example.com", ClientID: "c", Allowed: []string{}, Enabled: true}
	must(s.PutLoginProvider(ctx, provider))

	none, err := s.LoginGroups(ctx, "idp-g")
	check("sem regras", err == nil && reflect.DeepEqual(none, cp.LoginGroups{Provider: "idp-g", Links: []cp.GroupLink{}}))
	noted, err := s.NoteGroupsProblem(ctx, "idp-g", "x", time.Now(), time.Now())
	check("sem regras, não há o que anotar", err == nil && !noted)

	rules := cp.LoginGroups{Provider: "idp-g", Claim: "groups", AdminGroup: "chefia", Links: []cp.GroupLink{
		{Group: "web", TeamID: "tg-b", Role: cp.TeamMember}, {Group: "dados", TeamID: "tg-a", Role: cp.TeamMaintainer}, {Group: "web", TeamID: "tg-a", Role: cp.TeamMember},
	}}
	must(s.PutLoginGroups(ctx, rules))
	must(s.PutLoginGroups(ctx, cp.LoginGroups{Provider: cp.SSOProvider, Claim: "papeis", Links: []cp.GroupLink{{Group: "web", TeamID: "tg-b", Role: cp.TeamMember}}}))
	rules.Sort()
	got, err := s.LoginGroups(ctx, "idp-g")
	check("regras em ordem", err == nil && reflect.DeepEqual(got, rules) && got.Links[0].Group == "dados")
	broken := rules
	broken.Claim, broken.Links = "outro", []cp.GroupLink{{Group: "x", TeamID: "tg-a", Role: cp.TeamMember}, {Group: "x", TeamID: "sumiu", Role: cp.TeamMember}}
	check("time que não existe", errors.Is(s.PutLoginGroups(ctx, broken), cp.ErrNotFound))
	got, _ = s.LoginGroups(ctx, "idp-g")
	check("a troca recusada não muda nada", reflect.DeepEqual(got, rules))

	// Uma anotação por período, e guardar de novo a apaga.
	at := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	for _, c := range []struct {
		at    time.Time
		first bool
	}{{at, true}, {at.Add(time.Hour), false}, {at.Add(25 * time.Hour), true}} {
		noted, err := s.NoteGroupsProblem(ctx, "idp-g", "sem o campo", c.at, c.at.Add(-24*time.Hour))
		check("anotar em "+c.at.String(), err == nil && noted == c.first)
	}
	got, _ = s.LoginGroups(ctx, "idp-g")
	check("o problema", got.Problem == "sem o campo" && got.ProblemAt != nil && got.ProblemAt.Equal(at.Add(25*time.Hour)))
	must(s.PutLoginGroups(ctx, rules))
	got, _ = s.LoginGroups(ctx, "idp-g")
	check("guardar apaga o problema", got.Problem == "" && got.ProblemAt == nil)

	member := func(teamID, userID string) cp.Member {
		t.Helper()
		list, err := s.ListMembers(ctx, teamID)
		must(err)
		for _, m := range list {
			if m.UserID == userID {
				return m
			}
		}
		return cp.Member{}
	}
	must(s.AddMember(ctx, "tg-a", bia.ID, cp.TeamMember))
	check("quem foi incluída à mão não muda", errors.Is(s.PutGroupMember(ctx, "tg-a", bia.ID, "idp-g", cp.TeamMaintainer), cp.ErrConflict))
	m := member("tg-a", bia.ID)
	check("à mão", m.Role == cp.TeamMember && !m.FromGroup && !m.Fixed)
	check("time que acabou", errors.Is(s.PutGroupMember(ctx, "sumiu", ana.ID, "idp-g", cp.TeamMember), cp.ErrNotFound))

	must(s.PutGroupMember(ctx, "tg-a", ana.ID, "idp-g", cp.TeamMember))
	must(s.PutGroupMember(ctx, "tg-a", ana.ID, "idp-g", cp.TeamMaintainer))
	m = member("tg-a", ana.ID)
	check("pelo grupo", m.Role == cp.TeamMaintainer && m.FromGroup && m.Fixed)
	who, _ := s.GetUser(ctx, ana.ID)
	check("a pessoa sabe de onde veio o time", len(who.Teams) == 1 && who.Teams[0].FromGroup == "idp-g")
	check("outro provedor não a toma", errors.Is(s.PutGroupMember(ctx, "tg-a", ana.ID, cp.SSOProvider, cp.TeamMember), cp.ErrConflict))

	// Deixa de ser fixa quando ninguém mais responde por ela, para não ficar presa.
	must(s.UnsureGroups(ctx, ana.ID, cp.SSOProvider))
	check("a dúvida de outro provedor não conta", member("tg-a", ana.ID).Fixed)
	must(s.UnsureGroups(ctx, ana.ID, "idp-g"))
	m = member("tg-a", ana.ID)
	check("na dúvida, ela fica e pode ser tirada", m.FromGroup && !m.Fixed)
	must(s.PutGroupMember(ctx, "tg-a", ana.ID, "idp-g", cp.TeamMember))
	check("o login seguinte confirma", member("tg-a", ana.ID).Fixed)
	provider.Enabled = false
	must(s.PutLoginProvider(ctx, provider))
	check("provedor desligado", !member("tg-a", ana.ID).Fixed)
	provider.Enabled = true
	must(s.PutLoginProvider(ctx, provider))
	must(s.PauseLoginGroups(ctx, "idp-g"))
	got, _ = s.LoginGroups(ctx, "idp-g")
	check("pausar guarda as ligações", got.Claim == "" && got.AdminGroup == "" && len(got.Links) == 3)
	check("grupos parados", !member("tg-a", ana.ID).Fixed)
	must(s.PauseLoginGroups(ctx, "idp-nenhum"))
	unlinked := rules
	unlinked.Links = []cp.GroupLink{{Group: "web", TeamID: "tg-b", Role: cp.TeamMember}}
	must(s.PutLoginGroups(ctx, unlinked))
	check("ligação desfeita", member("tg-a", ana.ID).FromGroup && !member("tg-a", ana.ID).Fixed)
	must(s.SetMemberRole(ctx, "tg-a", ana.ID, cp.TeamMaintainer))
	check("mudar à mão a faz ser como as outras", !member("tg-a", ana.ID).FromGroup)

	must(s.PutGroupMember(ctx, "tg-b", bia.ID, cp.SSOProvider, cp.TeamMember))
	check("o SSO da instalação não está cadastrado", member("tg-b", bia.ID).Fixed)

	must(s.DeleteTeam(ctx, "tg-b"))
	got, _ = s.LoginGroups(ctx, "idp-g")
	check("o time leva as ligações dele", len(got.Links) == 0 && got.Claim == "groups")
	must(s.DeleteLoginProvider(ctx, "idp-g"))
	got, _ = s.LoginGroups(ctx, "idp-g")
	check("o provedor leva as regras", got.Claim == "")
}
