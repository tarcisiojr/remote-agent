package access_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/access"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/storetest"
)

// groupPlatform guarda os avisos a quem administra.
type groupPlatform struct {
	cp.Auditor
	notices []string
}

// Audit, como o banco, não grava nada para quem já desistiu.
func (p *groupPlatform) Audit(ctx context.Context, actor cp.User, action, resource, detail string) {
	if ctx.Err() == nil {
		p.Auditor.Audit(ctx, actor, action, resource, detail)
	}
}

func (p *groupPlatform) NotifyAdmins(_ context.Context, text string) {
	p.notices = append(p.notices, text)
}

// followed guarda para que times cada login mandou a pessoa.
type followed struct{ calls []map[string]cp.TeamRole }

func (f *followed) FollowGroups(ctx context.Context, _ cp.User, _ string, want map[string]cp.TeamRole, _ []string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if _, limited := ctx.Deadline(); !limited {
		return errors.New("sem prazo")
	}
	f.calls = append(f.calls, want)
	return nil
}

func TestRegrasDosGrupos(t *testing.T) {
	ctx := context.Background()
	a, db, l, _ := setupLogins(t)
	g := access.NewGroups(db, &groupPlatform{Auditor: a.Svc}, &followed{})
	if err := a.Store.CreateTeam(ctx, cp.Team{ID: "web", Name: "Web"}); err != nil {
		t.Fatal(err)
	}
	link := func(group, team string, role cp.TeamRole) cp.GroupLink {
		return cp.GroupLink{Group: group, TeamID: team, Role: role}
	}
	for name, r := range map[string]cp.LoginGroups{
		"campo enorme":            {Claim: strings.Repeat("x", 201)},
		"campo com quebra":        {Claim: "a\nb"},
		"administrador sem campo": {AdminGroup: "chefia"},
		"administrador enorme":    {Claim: "g", AdminGroup: strings.Repeat("x", 257)},
		"grupo vazio":             {Claim: "g", Links: []cp.GroupLink{link(" ", "web", cp.TeamMember)}},
		"sem time":                {Claim: "g", Links: []cp.GroupLink{link("a", "", cp.TeamMember)}},
		"papel desconhecido":      {Claim: "g", Links: []cp.GroupLink{link("a", "web", "dono")}},
		"repetida":                {Claim: "g", Links: []cp.GroupLink{link("a", "web", cp.TeamMember), link(" a ", "web", cp.TeamMaintainer)}},
		"time que não existe":     {Claim: "g", Links: []cp.GroupLink{link("a", "nada", cp.TeamMember)}},
		"ligações demais":         {Claim: "g", Links: make([]cp.GroupLink, 501)},
	} {
		r.Provider = cp.SSOProvider
		if _, err := g.SetRules(ctx, a.Admin, r); !errors.Is(err, cp.ErrInvalidInput) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := g.SetRules(ctx, a.Ana, cp.LoginGroups{Provider: cp.SSOProvider}); !errors.Is(err, cp.ErrForbidden) {
		t.Errorf("quem não administra: %v", err)
	}
	if _, err := g.SetRules(ctx, a.Admin, cp.LoginGroups{Provider: "idp-nada"}); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("provedor que não existe: %v", err)
	}
	google, err := l.SaveProvider(ctx, a.Admin, cp.LoginProvider{Name: "Google", Kind: cp.LoginGoogle, IssuerURL: "https://accounts.google.com", ClientID: "c"}, "s")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := g.Rules(ctx, google.ID); !errors.Is(err, cp.ErrInvalidInput) {
		t.Errorf("o Google não informa grupos: %v", err)
	}

	acme, err := l.SaveProvider(ctx, a.Admin, cp.LoginProvider{Name: "Acme", Kind: cp.LoginOIDC, IssuerURL: "https://login.example.com", ClientID: "c", Enabled: true}, "s")
	if err != nil {
		t.Fatal(err)
	}
	saved, err := g.SetRules(ctx, a.Admin, cp.LoginGroups{Provider: acme.ID, Claim: " groups ", AdminGroup: "chefia", Links: []cp.GroupLink{link(" web ", "web", cp.TeamMember)}})
	if err != nil || saved.Claim != "groups" || saved.Links[0].Group != "web" {
		t.Fatalf("%+v %v", saved, err)
	}
	if _, err := g.SetRules(ctx, a.Admin, saved); err != nil {
		t.Fatal(err)
	}
	many := cp.LoginGroups{Provider: acme.ID, Claim: "groups"}
	for i := range 25 {
		many.Links = append(many.Links, link(strings.Repeat("g", i+1), "web", cp.TeamMember))
	}
	if _, err := g.SetRules(ctx, a.Admin, many); err != nil {
		t.Fatal(err)
	}
	list, _ := a.Store.PageAudit(ctx, cp.PageQuery{Limit: 10, Asc: true, Filters: []cp.Filter{{Field: "action", Op: cp.OpEq, Values: []any{"login.groups_update"}}}})
	if len(list) != 3 || list[0].Detail != `Acme: campo de "" para "groups"; grupo de administradores de "" para "chefia"; ligou "web" a web (member)` ||
		list[1].Detail != "Acme: sem mudanças" || !strings.HasSuffix(list[2].Detail, "; e mais 7") {
		t.Errorf("auditoria: %+v", list)
	}
	for _, method := range []string{"ListLoginProviders", "LoginGroups", "PutLoginGroups"} {
		db.Fail(method)
		if _, err := g.SetRules(ctx, a.Admin, saved); !errors.Is(err, storetest.ErrInjected) {
			t.Errorf("%s: %v", method, err)
		}
		if _, err := g.Read(ctx, acme.ID, nil); method != "PutLoginGroups" && !errors.Is(err, storetest.ErrInjected) {
			t.Errorf("ler sem %s: %v", method, err)
		}
	}
	db.Fail()

	// Um grupo de mesmo nome noutro servidor não é o que foi ligado.
	acme.Name = "Acme SSO"
	if _, err := l.SaveProvider(ctx, a.Admin, acme, ""); err != nil {
		t.Fatal(err)
	}
	if r, _ := g.Rules(ctx, acme.ID); r.Claim != "groups" {
		t.Errorf("mudar o nome não para os grupos: %+v", r)
	}
	acme.IssuerURL = "https://outro.example.com"
	db.Fail("LoginGroups")
	if _, err := l.SaveProvider(ctx, a.Admin, acme, "s2"); !errors.Is(err, storetest.ErrInjected) {
		t.Errorf("sem ler os grupos: %v", err)
	}
	db.Fail()
	if _, err := l.SaveProvider(ctx, a.Admin, acme, "s2"); err != nil {
		t.Fatal(err)
	}
	r, _ := g.Rules(ctx, acme.ID)
	if r.Stopped != cp.GroupsMoved || len(r.Links) != 25 {
		t.Errorf("outro servidor: %+v", r)
	}
	if wanted, err := g.Wanted(ctx, acme.ID); wanted || err != nil {
		t.Errorf("grupos parados não são pedidos: %v %v", wanted, err)
	}
	if reading, err := g.Read(ctx, acme.ID, map[string]any{"groups": []any{}}); err != nil || reading.Role(cp.RoleAdmin) != cp.RoleAdmin {
		t.Errorf("parados, não mexem no papel: %v", err)
	}
	stale := r
	stale.Revision = "outra"
	if _, err := g.SetRules(ctx, a.Admin, stale); !errors.Is(err, cp.ErrPolicyChanged) {
		t.Errorf("um formulário velho: %v", err)
	}
	if r, err := g.SetRules(ctx, a.Admin, r); err != nil || !r.Active() {
		t.Errorf("conferidas: %+v %v", r, err)
	}
	list, _ = a.Store.PageAudit(ctx, cp.PageQuery{Limit: 50, Asc: true})
	var moved, checked bool
	for _, e := range list {
		moved = moved || e.Action == "login.provider_update" && strings.HasSuffix(e.Detail, "https://outro.example.com; os grupos ligados a times pararam até alguém os conferir")
		checked = checked || e.Action == "login.groups_update" && strings.Contains(e.Detail, "conferiu as regras para o endereço novo")
	}
	if !moved || !checked {
		t.Errorf("auditoria: %v %v em %+v", moved, checked, list)
	}
}

func TestPapelPelosGrupos(t *testing.T) {
	ctx := context.Background()
	a, db, _, _ := setupLogins(t)
	g := access.NewGroups(db, &groupPlatform{Auditor: a.Svc}, &followed{})
	in, out, absent := map[string]any{"groups": []any{"chefia"}}, map[string]any{"groups": []any{}}, map[string]any{}
	for _, c := range []struct {
		name       string
		adminGroup string
		claims     map[string]any
		from, want cp.Role
	}{
		{"opção desligada", "", in, cp.RoleDev, cp.RoleDev},
		{"opção desligada, papel da lista", "", in, "", ""},
		{"no grupo", "chefia", in, "", cp.RoleAdmin},
		{"fora do grupo", "chefia", out, "", cp.RoleDev},
		{"nome com outra caixa", "Chefia", in, "", cp.RoleDev},
		{"o papel do provedor basta", "chefia", out, cp.RoleAdmin, cp.RoleAdmin},
		{"sem o campo, fica como está", "chefia", absent, cp.RoleDev, ""},
	} {
		if err := a.Store.PutLoginGroups(ctx, cp.LoginGroups{Provider: cp.SSOProvider, Claim: "groups", AdminGroup: c.adminGroup}); err != nil {
			t.Fatal(err)
		}
		r, err := g.Read(ctx, cp.SSOProvider, c.claims)
		if err != nil || r.Role(c.from) != c.want {
			t.Errorf("%s: %q %v", c.name, r.Role(c.from), err)
		}
	}
}

func TestCampoIlegivelNaoEhNenhumGrupo(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := context.Background()
		a, db := cptest.SetupFaulty(t, nil)
		platform, teams := &groupPlatform{Auditor: a.Svc}, &followed{}
		g := access.NewGroups(db, platform, teams)
		if err := errors.Join(
			a.Store.CreateTeam(ctx, cp.Team{ID: "web", Name: "Web"}), a.Store.CreateTeam(ctx, cp.Team{ID: "dados", Name: "Dados"}),
		); err != nil {
			t.Fatal(err)
		}
		enter := func(claims map[string]any) error {
			t.Helper()
			r, err := g.Read(ctx, cp.SSOProvider, claims)
			if err != nil {
				t.Fatal(err)
			}
			gone, cancel := context.WithCancel(ctx)
			cancel() // a pessoa derruba a conexão logo depois de o provedor responder
			return g.Follow(gone, a.Ana, r)
		}
		if err := enter(map[string]any{"groups": []any{"web"}}); err != nil || len(teams.calls) != 0 {
			t.Fatalf("sem o nome do campo, os grupos não valem: %v %v", teams.calls, err)
		}
		if err := a.Store.PutLoginGroups(ctx, cp.LoginGroups{Provider: cp.SSOProvider, Claim: "groups", Links: []cp.GroupLink{
			{Group: "web", TeamID: "web", Role: cp.TeamMember}, {Group: "cuida", TeamID: "web", Role: cp.TeamMaintainer}, {Group: "dados", TeamID: "dados", Role: cp.TeamMember},
		}}); err != nil {
			t.Fatal(err)
		}
		fixed := func() bool {
			list, _ := a.Store.ListMembers(ctx, "web")
			return list[0].Fixed
		}
		for name, claims := range map[string]map[string]any{
			"ausente":         {},
			"nulo":            {"groups": nil},
			"texto":           {"groups": "web"},
			"objeto":          {"groups": map[string]any{"web": true}},
			"lista de outros": {"groups": []any{"web", 1.0}},
			"demais":          {"groups": []any{}, "_claim_names": map[string]any{"groups": "src1"}},
		} {
			if err := a.Store.PutGroupMember(ctx, "web", a.Ana.ID, cp.SSOProvider, cp.TeamMember); err != nil || !fixed() {
				t.Fatalf("preparo: %v", err)
			}
			if err := enter(claims); err != nil || len(teams.calls) != 0 || fixed() {
				t.Errorf("%s: %v %v fixa=%v", name, teams.calls, err, fixed())
			}
		}
		if len(platform.notices) != 1 || !strings.Contains(platform.notices[0], "SSO da instalação") || !strings.Contains(platform.notices[0], "Ninguém saiu") {
			t.Errorf("um aviso por dia: %q", platform.notices)
		}
		if r, _ := g.Rules(ctx, cp.SSOProvider); r.Problem == "" {
			t.Error("o problema não aparece")
		}
		time.Sleep(25 * time.Hour)
		if err := enter(nil); err != nil || len(platform.notices) != 2 {
			t.Errorf("no dia seguinte avisa de novo: %q %v", platform.notices, err)
		}
		list, _ := a.Store.PageAudit(ctx, cp.PageQuery{Limit: 50, Filters: []cp.Filter{{Field: "action", Op: cp.OpEq, Values: []any{"login.groups_unread"}}}})
		if len(list) != 7 || list[0].ActorID != a.Ana.ID {
			t.Errorf("cada login sem os grupos vai para a auditoria: %+v", list)
		}
		for _, method := range []string{"UnsureGroups", "NoteGroupsProblem"} {
			db.Fail(method)
			if err := enter(nil); !errors.Is(err, storetest.ErrInjected) {
				t.Errorf("%s: %v", method, err)
			}
		}
		db.Fail()

		db.Fail("ClearGroupsProblem")
		if err := enter(map[string]any{"groups": []any{}}); !errors.Is(err, storetest.ErrInjected) {
			t.Errorf("ClearGroupsProblem: %v", err)
		}
		db.Fail()
		if err := enter(map[string]any{"groups": []any{"cuida", "web", "de fora"}}); err != nil || len(teams.calls) != 1 || len(teams.calls[0]) != 1 || teams.calls[0]["web"] != cp.TeamMaintainer {
			t.Errorf("dois grupos no mesmo time dão o papel maior: %v %v", teams.calls, err)
		}
		if r, _ := g.Rules(ctx, cp.SSOProvider); r.Problem != "" {
			t.Errorf("os grupos voltaram, e o problema ficou: %+v", r)
		}
		if err := enter(map[string]any{"groups": []any{}}); err != nil || len(teams.calls) != 2 || len(teams.calls[1]) != 0 {
			t.Errorf("a lista vazia tira de todos: %v %v", teams.calls, err)
		}
		a.Svc.Wait()
	})
}
