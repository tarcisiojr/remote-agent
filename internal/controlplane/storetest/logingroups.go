package storetest

import (
	"errors"
	"reflect"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
)

// SSOIssuer é o endereço do SSO da instalação nos testes.
const SSOIssuer = "https://sso.example.com"

// sameRules compara o que a pessoa escreveu, sem o que o store preenche.
func sameRules(a, b cp.LoginGroups) bool {
	return a.Provider == b.Provider && a.Claim == b.Claim && a.AdminGroup == b.AdminGroup && reflect.DeepEqual(a.Links, b.Links)
}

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
	check("sem regras", err == nil && sameRules(none, cp.LoginGroups{Provider: "idp-g", Links: []cp.GroupLink{}}) && none.Stopped == "" && !none.Active())
	noted, err := s.NoteGroupsProblem(ctx, "idp-g", "x", time.Now(), time.Now())
	check("sem regras, não há o que anotar", err == nil && !noted)

	rules := cp.LoginGroups{Provider: "idp-g", Claim: "groups", AdminGroup: "chefia", Links: []cp.GroupLink{
		{Group: "web", TeamID: "tg-b", Role: cp.TeamMember}, {Group: "dados", TeamID: "tg-a", Role: cp.TeamMaintainer}, {Group: "web", TeamID: "tg-a", Role: cp.TeamMember},
	}}
	must(s.PutLoginGroups(ctx, rules))
	must(s.PutLoginGroups(ctx, cp.LoginGroups{Provider: cp.SSOProvider, Claim: "papeis", Links: []cp.GroupLink{{Group: "web", TeamID: "tg-b", Role: cp.TeamMember}}}))
	rules.Sort()
	got, err := s.LoginGroups(ctx, "idp-g")
	check("regras em ordem", err == nil && sameRules(got, rules) && got.Links[0].Group == "dados" && got.Active() && got.Issuer == provider.IssuerURL)
	broken := rules
	broken.Claim, broken.Links = "outro", []cp.GroupLink{{Group: "x", TeamID: "tg-a", Role: cp.TeamMember}, {Group: "x", TeamID: "sumiu", Role: cp.TeamMember}}
	check("time que não existe", errors.Is(s.PutLoginGroups(ctx, broken), cp.ErrNotFound))
	got, _ = s.LoginGroups(ctx, "idp-g")
	check("a troca recusada não muda nada", sameRules(got, rules))

	// Quem grava com a revisão só troca o que viu.
	stale := rules
	stale.Revision = none.Revision
	check("regras que mudaram desde então", errors.Is(s.PutLoginGroups(ctx, stale), cp.ErrPolicyChanged))
	stale.Revision = got.Revision
	must(s.PutLoginGroups(ctx, stale))

	// O problema é sempre o último; o aviso, um por período.
	at := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	for _, c := range []struct {
		at      time.Time
		problem string
		notify  bool
	}{{at, "sem o campo", true}, {at.Add(time.Hour), "não é lista", false}, {at.Add(25 * time.Hour), "sem o campo", true}} {
		notify, err := s.NoteGroupsProblem(ctx, "idp-g", c.problem, c.at, c.at.Add(-24*time.Hour))
		check("anotar em "+c.at.String(), err == nil && notify == c.notify)
		got, _ = s.LoginGroups(ctx, "idp-g")
		check("o último problema", got.Problem == c.problem && got.ProblemAt != nil && got.ProblemAt.Equal(c.at))
	}
	must(s.ClearGroupsProblem(ctx, "idp-g"))
	must(s.ClearGroupsProblem(ctx, "idp-nenhum"))
	got, _ = s.LoginGroups(ctx, "idp-g")
	check("um login apagou o problema", got.Problem == "" && got.ProblemAt == nil)
	noted, _ = s.NoteGroupsProblem(ctx, "idp-g", "de novo", at.Add(26*time.Hour), at.Add(2*time.Hour))
	check("apagar o problema não adianta o aviso", !noted)
	must(s.PutLoginGroups(ctx, rules))
	got, _ = s.LoginGroups(ctx, "idp-g")
	check("guardar apaga o problema", got.Problem == "" && got.ProblemAt == nil)
	noted, _ = s.NoteGroupsProblem(ctx, "idp-g", "de novo", at.Add(27*time.Hour), at.Add(3*time.Hour))
	check("e recomeça os avisos", noted)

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
	got, _ = s.LoginGroups(ctx, "idp-g")
	check("provedor desligado", got.Stopped == cp.GroupsDisabled && !member("tg-a", ana.ID).Fixed)
	provider.Enabled = true
	must(s.PutLoginProvider(ctx, provider))
	provider.IssuerURL = "https://outro.example.com"
	must(s.PutLoginProvider(ctx, provider))
	moved, _ := s.LoginGroups(ctx, "idp-g")
	check("outro endereço para os grupos e guarda as regras", moved.Stopped == cp.GroupsMoved && !moved.Active() && sameRules(moved, rules))
	check("grupos parados", !member("tg-a", ana.ID).Fixed)
	confirm := rules
	confirm.Revision = got.Revision
	check("quem não viu o endereço novo não confirma por engano", errors.Is(s.PutLoginGroups(ctx, confirm), cp.ErrPolicyChanged))
	confirm.Revision = moved.Revision
	must(s.PutLoginGroups(ctx, confirm))
	check("conferidas, voltam a valer", member("tg-a", ana.ID).Fixed)
	unlinked := rules
	unlinked.Links = []cp.GroupLink{{Group: "web", TeamID: "tg-b", Role: cp.TeamMember}}
	must(s.PutLoginGroups(ctx, unlinked))
	check("ligação desfeita", member("tg-a", ana.ID).FromGroup && !member("tg-a", ana.ID).Fixed)
	must(s.SetMemberRole(ctx, "tg-a", ana.ID, cp.TeamMaintainer))
	m = member("tg-a", ana.ID)
	check("mudar o papel à mão não a solta do grupo", m.Role == cp.TeamMaintainer && m.FromGroup)
	check("sem a ligação, o grupo não põe ninguém", errors.Is(s.PutGroupMember(ctx, "tg-a", ana.ID, "idp-g", cp.TeamMember), cp.ErrNotFound))
	check("nem com outro papel", errors.Is(s.PutGroupMember(ctx, "tg-b", ana.ID, "idp-g", cp.TeamMaintainer), cp.ErrNotFound))
	check("outro provedor não a tira", errors.Is(s.RemoveGroupMember(ctx, "tg-a", ana.ID, cp.SSOProvider), cp.ErrNotFound))
	check("nem o grupo tira quem foi incluída à mão", errors.Is(s.RemoveGroupMember(ctx, "tg-a", bia.ID, "idp-g"), cp.ErrNotFound))
	must(s.RemoveGroupMember(ctx, "tg-a", ana.ID, "idp-g"))
	check("o dela a tira", member("tg-a", ana.ID).UserID == "")

	must(s.PutGroupMember(ctx, "tg-b", bia.ID, cp.SSOProvider, cp.TeamMember))
	check("o SSO da instalação não está cadastrado", member("tg-b", bia.ID).Fixed)

	must(s.DeleteTeam(ctx, "tg-b"))
	got, _ = s.LoginGroups(ctx, "idp-g")
	check("o time leva as ligações dele", len(got.Links) == 0 && got.Claim == "groups")
	must(s.DeleteLoginProvider(ctx, "idp-g"))
	got, _ = s.LoginGroups(ctx, "idp-g")
	check("o provedor leva as regras", got.Claim == "")
}

// testLastAdminWhoEnters confere que quem não tem como entrar não conta como o
// administrador que resta.
func testLastAdminWhoEnters(t *testing.T, s cp.Store) {
	own, err := s.CreateLocalUser(ctx, cp.User{Subject: "local|chefe@x.com", Email: "chefe@x.com", Name: "Chefe", Role: cp.RoleAdmin}, "h")
	sso, err2 := s.UpsertUser(ctx, cp.User{Subject: "sso-admin", Email: "sso@x.com", Name: "SSO", Role: cp.RoleAdmin})
	if err := errors.Join(err, err2, s.SetLocalLogin(ctx, false)); err != nil {
		t.Fatal(err)
	}
	if err := s.SetUserAccess(ctx, sso.ID, cp.RoleDev, false); !errors.Is(err, cp.ErrLastAdmin) {
		t.Errorf("sobraria só quem não entra: %v", err)
	}
	if u, err := s.UpsertUser(ctx, cp.User{Subject: "sso-admin", Email: "sso@x.com", Name: "SSO", Role: cp.RoleDev}); err != nil || u.Role != cp.RoleAdmin {
		t.Errorf("nem pelo login: %+v %v", u, err)
	}
	if err := errors.Join(s.SetLocalLogin(ctx, true), s.SetUserAccess(ctx, sso.ID, cp.RoleDev, false), s.SetLocalLogin(ctx, false)); err != nil {
		t.Errorf("com o login por senha, há outra pessoa: %v", err)
	}
	if err := s.SetUserAccess(ctx, own.ID, cp.RoleDev, false); !errors.Is(err, cp.ErrLastAdmin) {
		t.Errorf("sem ninguém que entre, a última conta fica: %v", err)
	}
}

// RunSSOGroups confere o que muda quando a instalação troca de SSO, ou fica sem ele. set
// muda o endereço do SSO, como uma instalação reiniciada com outra configuração.
func RunSSOGroups(t *testing.T, s cp.Store, set func(issuer string)) {
	ana, err := s.UpsertUser(ctx, cp.User{Subject: "ana", Email: "ana@x.com", Name: "Ana", Role: cp.RoleDev})
	rules := cp.LoginGroups{Provider: cp.SSOProvider, Claim: "groups", Links: []cp.GroupLink{{Group: "web", TeamID: "t-sso", Role: cp.TeamMember}}}
	set(SSOIssuer)
	if err := errors.Join(err, s.CreateTeam(ctx, cp.Team{ID: "t-sso", Name: "SSO", Policy: cp.Unrestricted}),
		s.PutLoginGroups(ctx, rules), s.PutGroupMember(ctx, "t-sso", ana.ID, cp.SSOProvider, cp.TeamMember)); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		issuer  string
		stopped cp.GroupsStop
	}{{SSOIssuer, ""}, {"https://outro.example.com", cp.GroupsMoved}, {"", cp.GroupsAbsent}, {SSOIssuer, ""}} {
		set(c.issuer)
		got, err := s.LoginGroups(ctx, cp.SSOProvider)
		if err != nil || got.Stopped != c.stopped || !sameRules(got, rules) {
			t.Errorf("SSO em %q: %+v %v", c.issuer, got, err)
		}
		if list, err := s.ListMembers(ctx, "t-sso"); err != nil || len(list) != 1 || list[0].Fixed != (c.stopped == "") {
			t.Errorf("SSO em %q: %+v %v", c.issuer, list, err)
		}
	}
	// Regras guardadas sem SSO não valem para o que vier depois.
	set("")
	if err := s.PutLoginGroups(ctx, rules); err != nil {
		t.Fatal(err)
	}
	set(SSOIssuer)
	if got, _ := s.LoginGroups(ctx, cp.SSOProvider); got.Stopped != cp.GroupsMoved {
		t.Errorf("guardadas sem SSO: %+v", got)
	}
}
