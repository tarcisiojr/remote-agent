package scim_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/access"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/scim"
	"remote-agents/internal/controlplane/storetest"
	"remote-agents/internal/controlplane/teams"
)

// groupScene é a cena com os times e a regra dos grupos montados como na instalação.
type groupScene struct {
	*scene
	groups *access.Groups
	caller scim.Caller
	left   []string // time e pessoa de cada saída, com o que acabou junto
}

func setupGroups(t *testing.T, leaves int) *groupScene {
	t.Helper()
	c := &groupScene{scene: setup(t)}
	c.caller = c.on("", 0)
	_, err := c.s.Configure(ctx, c.Admin, c.provider, scim.Settings{Enabled: true, MaxLeaves: &leaves})
	c.must(err)
	people := teams.New(c.db, c.Svc, cptest.NoAccounts{})
	people.Leaving = func(_ context.Context, teamID, userID string) func(context.Context) {
		return func(context.Context) { c.left = append(c.left, teamID+" "+c.account(userID).Name) }
	}
	c.groups = access.NewGroups(c.db, c.notices, people)
	c.s.Follow, c.groups.KeptAdmin, c.groups.Behind = c.groups.Sync, c.s.KeptAdmin, c.s.Behind
	for _, id := range []string{"web", "dados"} {
		c.must(c.Store.CreateTeam(ctx, cp.Team{ID: id, Name: id, Policy: cp.Unrestricted}))
	}
	return c
}

func groupBody(name string, members ...string) []byte {
	for i, m := range members {
		members[i] = fmt.Sprintf(`{"value":%q}`, m)
	}
	return []byte(fmt.Sprintf(`{"schemas":["urn:ietf:params:scim:schemas:core:2.0:Group"],"displayName":%q,"members":[%s]}`, name, strings.Join(members, ",")))
}

func (c *groupScene) group(name string, members ...string) scim.Group {
	c.Helper()
	g, err := c.s.CreateGroup(ctx, c.caller, groupBody(name, members...), base)
	c.must(err)
	return g
}

// link liga grupos aos times; admin é o grupo dos administradores, ou nenhum.
func (c *groupScene) link(admin scim.Group, links ...cp.GroupLink) {
	c.Helper()
	_, err := c.groups.SetRules(ctx, c.Admin, cp.LoginGroups{Provider: c.provider, Source: cp.GroupsFromSCIM, AdminGroup: admin.DisplayName, AdminGroupID: admin.ID, Links: links})
	c.must(err)
}

func to(g scim.Group, team string) cp.GroupLink {
	return cp.GroupLink{Group: g.DisplayName, GroupID: g.ID, TeamID: team, Role: cp.TeamMember}
}

func (c *groupScene) patch(g scim.Group, ops string) error {
	return c.s.PatchGroup(ctx, c.caller, g.ID, patchOf(ops))
}

func (c *groupScene) teamsOf(id string) string {
	c.Helper()
	var out []string
	for _, m := range c.account(id).Teams {
		out = append(out, m.TeamID)
	}
	return strings.Join(out, " ")
}

func without(id string) string {
	return fmt.Sprintf(`{"op":"remove","path":"members[value eq \"%s\"]"}`, id)
}
func with(id string) string {
	return fmt.Sprintf(`{"op":"Add","path":"members","value":[{"value":%q}]}`, id)
}

func TestGrupoMudaOsTimesNaHora(t *testing.T) {
	c := setupGroups(t, 10)
	ana, bia := c.person("ana", cp.RoleDev), c.person("bia", cp.RoleDev)
	a, b := c.create(c.caller, "ana").ID, c.create(c.caller, "bia").ID
	web := c.group("Web", a)
	if c.teamsOf(ana.ID) != "" {
		t.Fatal("sem ligação, um grupo não dá time")
	}
	c.link(scim.Group{}, to(web, "web"))
	if c.teamsOf(ana.ID) != "web" {
		t.Fatal("ligar põe quem já está no grupo")
	}
	c.must(c.Store.AddMember(ctx, "web", bia.ID, cp.TeamMaintainer))
	c.must(c.patch(web, with(b)))
	c.must(c.patch(web, without(a)+","+without(b)))
	if c.teamsOf(ana.ID) != "" || !slices.Equal(c.left, []string{"web ana"}) {
		t.Errorf("sair do grupo é sair do time, como à mão: %q %v", c.teamsOf(ana.ID), c.left)
	}
	if c.teamsOf(bia.ID) != "web" {
		t.Error("quem foi incluída à mão continua")
	}
	audited := len(c.audited())
	c.must(c.patch(web, without(a)))
	if len(c.audited()) != audited {
		t.Error("repetir não vai de novo para a auditoria")
	}

	// Sem conta, entra no time ao entrar na plataforma; ligada antes do primeiro login.
	caio := c.create(c.caller, "caio").ID
	c.must(c.patch(web, with(caio)))
	acc := c.person("caio", cp.RoleDev)
	enter := func(u cp.User) {
		t.Helper()
		r, err := c.groups.Read(ctx, c.provider, map[string]any{"groups": []any{"Dados"}})
		c.must(err)
		if r.Role(cp.RoleDev) != cp.RoleDev {
			t.Error("no SCIM, o token não decide pelo grupo")
		}
		u, err = c.s.Met(ctx, u, map[string]any{"sub": u.Name})
		c.must(err)
		c.must(c.groups.Follow(ctx, u, r))
	}
	enter(acc)
	if c.teamsOf(acc.ID) != "web" {
		t.Error("não entrou no time no primeiro login")
	}
	if wanted, err := c.groups.Wanted(ctx, c.provider); wanted || err != nil {
		t.Error("com o SCIM, o login não pede os grupos")
	}

	// Mudar a ligação não tira na hora; o próximo login tira.
	dados := c.group("Dados", caio)
	c.link(scim.Group{}, to(dados, "dados"))
	if c.teamsOf(acc.ID) != "dados web" {
		t.Errorf("mudar a ligação tirou alguém: %q", c.teamsOf(acc.ID))
	}
	c.must(c.patch(dados, `{"op":"replace","path":"externalId","value":"d"}`))
	if c.teamsOf(acc.ID) != "dados web" {
		t.Error("nem um aviso do provedor tira quem ficou sem ligação")
	}
	enter(acc)
	if c.teamsOf(acc.ID) != "dados" {
		t.Errorf("o login não tirou: %q", c.teamsOf(acc.ID))
	}

	// Outra pessoa que o provedor não mandou não perde nem ganha.
	enter(c.person("solta", cp.RoleDev))
	c.must(c.s.DeleteGroup(ctx, c.caller, dados.ID))
	if c.teamsOf(acc.ID) != "" {
		t.Error("apagar o grupo tira quem estava por ele")
	}
	got := strings.Join(c.audited(), "\n")
	for _, want := range []string{"directory.group_create SCIM de Acme <b>: Web, com 1", "directory.group_update SCIM de Acme <b>: Web, saíram 2", "directory.group_delete SCIM de Acme <b>: Dados, com 1"} {
		if !strings.Contains(got, want) {
			t.Errorf("sem %q em\n%s", want, got)
		}
	}
}

func TestReligarDevolveOTime(t *testing.T) {
	c := setupGroups(t, 10)
	ana := c.person("ana", cp.RoleDev)
	u := c.create(c.caller, "ana", `"active":false`)
	web := c.group("Web", u.ID)
	c.link(scim.Group{}, to(web, "web"))
	if c.teamsOf(ana.ID) != "" {
		t.Error("desligada não entra")
	}
	_, err := c.s.Patch(ctx, c.caller, u.ID, patchOf(turnOn), base)
	c.must(err)
	if c.teamsOf(ana.ID) != "web" {
		t.Error("ligada, entra")
	}
	// Recriada no provedor, é outra pessoa para os grupos.
	c.must(c.s.Delete(ctx, c.caller, u.ID))
	c.create(c.caller, "ana")
	if c.teamsOf(ana.ID) != "" {
		t.Error("o registro novo não está em grupo nenhum")
	}
}

func TestGrupoRenomeadoERecriado(t *testing.T) {
	c := setupGroups(t, 0)
	ana, bia := c.person("ana", cp.RoleDev), c.person("bia", cp.RoleDev)
	a, b := c.create(c.caller, "ana").ID, c.create(c.caller, "bia").ID
	web := c.group("Web", a)
	c.link(scim.Group{}, to(web, "web"))
	c.must(c.patch(web, `{"op":"replace","value":{"id":"x","displayName":"Toda a empresa"}},`+with(b)))
	if c.teamsOf(ana.ID) != "web" || c.teamsOf(bia.ID) != "" {
		t.Errorf("renomeado: %q %q", c.teamsOf(ana.ID), c.teamsOf(bia.ID))
	}
	if n := len(c.notices.sent); n != 1 || !strings.Contains(c.notices.sent[0], "passou a se chamar") {
		t.Errorf("%v", c.notices.sent)
	}
	c.must(c.patch(web, `{"op":"replace","path":"displayName","value":"Web"}`))
	if c.teamsOf(bia.ID) != "web" {
		t.Error("com o nome de volta, vale de novo")
	}
	c.must(c.s.DeleteGroup(ctx, c.caller, web.ID))
	c.group("Web", a)
	if c.teamsOf(ana.ID) != "" || !strings.Contains(strings.Join(c.notices.sent, "\n"), "não herda a ligação") {
		t.Errorf("recriado: %q %v", c.teamsOf(ana.ID), c.notices.sent)
	}
	c.group("Outro")
}

func TestFreioDosGrupos(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := setupGroups(t, 1)
		ana, bia := c.person("ana", cp.RoleDev), c.person("bia", cp.RoleDev)
		a, b := c.create(c.caller, "ana").ID, c.create(c.caller, "bia").ID
		web := c.group("Web", a, b)
		c.link(scim.Group{}, to(web, "web"))
		_, err := c.s.ReplaceGroup(ctx, c.caller, web.ID, groupBody("Web"), base)
		scimErr(t, err, 429, "")
		scimErr(t, c.s.DeleteGroup(ctx, c.caller, web.ID), 429, "")
		if e := scim.AsError(err); e.Retry == 0 || c.teamsOf(ana.ID) != "web" || c.teamsOf(bia.ID) != "web" {
			t.Error("a recusa mudou alguma coisa")
		}
		v, _ := c.s.Show(ctx, c.Admin, c.provider)
		if got := strings.Join(c.audited(), "\n"); !strings.Contains(got, `directory.refused SCIM de Acme <b>: o freio segurou uma mudança no grupo "Web"`) || !strings.Contains(v.Problem, "o freio") || len(c.notices.sent) != 1 {
			t.Errorf("%s\n%s\n%v", got, v.Problem, c.notices.sent)
		}
		// Sem members, um PUT não esvazia o grupo.
		_, err = c.s.ReplaceGroup(ctx, c.caller, web.ID, []byte(`{"displayName":"Web"}`), base)
		if c.must(err); c.teamsOf(ana.ID) != "web" {
			t.Error("um campo esquecido esvaziou o time")
		}
		c.must(c.patch(web, without(a)))
		c.must(c.patch(web, with(a)))
		scimErr(t, c.patch(web, without(b)), 429, "")
		time.Sleep(cp.BrakeWindow + time.Second)
		c.must(c.patch(web, without(b)))
		c.Svc.Wait()
	})
}

func TestAdministradorPeloGrupo(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := setupGroups(t, 0)
		ana := c.person("ana", cp.RoleDev)
		a := c.create(c.caller, "ana").ID
		chiefs := c.group("Chefia", a)
		c.link(scim.Group{})
		if c.account(ana.ID).Role != cp.RoleDev {
			t.Fatal("sem a opção, o grupo não dá o papel")
		}
		c.link(chiefs)
		if c.account(ana.ID).Role != cp.RoleAdmin {
			t.Fatal("com a opção, dá")
		}
		if err := c.logins.SetAccess(ctx, c.Admin, ana.ID, cp.RoleDev, false); !errors.Is(err, cp.ErrConflict) {
			t.Errorf("o papel vem do provedor: %v", err)
		}
		sessions := access.NewSessions(c.db, c.notices, cptest.QuietLog())
		again, err := sessions.SignIn(ctx, ana.Subject, ana.Email, ana.Name, cp.RoleDev)
		if err != nil || again.Role != cp.RoleAdmin {
			t.Errorf("o token não tira o papel do grupo: %+v %v", again, err)
		}
		c.must(c.patch(chiefs, without(a)))
		if c.account(ana.ID).Role != cp.RoleDev {
			t.Error("sair do grupo rebaixa")
		}

		// O último que entra não é rebaixado, e quem administra é avisado uma vez por dia.
		c.must(c.patch(chiefs, with(a)))
		c.must(c.Store.SetUserAccess(ctx, c.Admin.ID, cp.RoleDev, false))
		c.must(c.patch(chiefs, without(a)))
		c.must(c.s.Maintain(ctx))
		if c.account(ana.ID).Role != cp.RoleAdmin || len(c.notices.sent) != 1 || !strings.Contains(c.notices.sent[0], "é o último que consegue entrar") {
			t.Errorf("%s %v", c.account(ana.ID).Role, c.notices.sent)
		}
		time.Sleep(25 * time.Hour)
		c.must(c.s.Maintain(ctx))
		if len(c.notices.sent) != 2 {
			t.Errorf("no dia seguinte, de novo: %v", c.notices.sent)
		}
		c.must(c.Store.SetUserAccess(ctx, c.Admin.ID, cp.RoleAdmin, false))
		c.must(c.s.Maintain(ctx))
		if c.account(ana.ID).Role != cp.RoleDev {
			t.Error("havendo outro, a rotina o rebaixa")
		}
		list, _ := c.Store.PageAudit(ctx, cp.PageQuery{Limit: 200})
		if n := len(slices.DeleteFunc(list, func(e cp.AuditEntry) bool {
			return e.Action != "person.access" || !strings.Contains(e.Detail, "pelo grupo") || e.Target != ana.Email
		})); n != 4 {
			t.Errorf("cada mudança de papel vai para a auditoria: %d", n)
		}
		c.Svc.Wait()
	})
}

// O processo para no meio, ou o banco falha: o provedor não precisa repetir.
func TestOQueParouNoMeioTermina(t *testing.T) {
	c := setupGroups(t, 0)
	ana, bia := c.person("ana", cp.RoleDev), c.person("bia", cp.RoleDev)
	a, b := c.create(c.caller, "ana").ID, c.create(c.caller, "bia").ID
	web := c.group("Web", a, b)
	c.link(scim.Group{}, to(web, "web"))
	for _, method := range []string{"RemoveGroupMember", "GroupGaps", "GroupStanding", "GetUser"} {
		c.db.Fail(method)
		if err := c.patch(web, without(a)); err != nil {
			t.Errorf("%s: o grupo foi guardado: %v", method, err)
		}
		if err := c.s.Maintain(ctx); !errors.Is(err, storetest.ErrInjected) {
			t.Errorf("%s: a rotina conta a falha: %v", method, err)
		}
		c.db.Fail()
		if c.teamsOf(ana.ID) != "web" || c.teamsOf(bia.ID) != "web" {
			t.Fatalf("%s: preparo", method)
		}
		if c.must(c.s.Maintain(ctx)); c.teamsOf(ana.ID) != "" {
			t.Errorf("%s: não terminou", method)
		}
		c.must(c.patch(web, with(a)))
	}
	if !strings.Contains(strings.Join(c.notices.sent, "\n"), "tenta de novo sozinha") {
		t.Error(c.notices.sent)
	}
	// Um pedido que não terminou chama a rotina, sem esperar o intervalo.
	running, stop := context.WithCancel(ctx)
	rounds := make(meter)
	c.s.Meter = rounds
	go c.s.Watch(running, time.Hour)
	c.must(<-rounds)
	late := true
	c.s.Follow = func(ctx context.Context, provider, accountID string) error {
		if late {
			late = false
			return context.DeadlineExceeded
		}
		return c.groups.Sync(ctx, provider, accountID)
	}
	told := len(c.notices.sent)
	c.must(c.patch(web, without(a)))
	c.must(<-rounds)
	stop()
	if len(c.notices.sent) != told {
		t.Error("só demorar não é um problema")
	}
	if c.teamsOf(ana.ID) != "" {
		t.Error("a rotina não terminou")
	}
	c.db.Fail("GroupGaps")
	if _, err := c.groups.SetRules(ctx, c.Admin, cp.LoginGroups{Provider: c.provider, Source: cp.GroupsFromSCIM}); err != nil {
		t.Errorf("as regras valem mesmo assim: %v", err)
	}
}

type meter chan error

func (m meter) Routine(_ string, err error) { m <- err }

func TestProtocoloDosGrupos(t *testing.T) {
	c := setupGroups(t, 0)
	g, err := c.s.CreateGroup(ctx, c.caller, []byte(`{"displayName":"Web","externalId":"w","members":[{"value":"scu-2","type":"User"},{"value":"scu-1"},{"value":"scu-1"}]}`), base)
	if err != nil || g.ExternalID != "w" || len(*g.Members) != 2 || g.Meta.Location != base+"/Groups/"+g.ID || (*g.Members)[0].Ref != base+"/Users/scu-1" {
		t.Fatalf("%+v %v", g, err)
	}
	now := func() string {
		t.Helper()
		got, err := c.s.GetGroup(ctx, c.caller, g.ID, "", base)
		c.must(err)
		out := got.DisplayName + "/" + got.ExternalID
		for _, m := range *got.Members {
			out += " " + m.Value
		}
		return out
	}
	const core = "urn:ietf:params:scim:schemas:core:2.0:Group"
	for _, p := range []struct{ ops, want string }{
		{`{"op":"add","path":"members","value":[{"value":"scu-3"},{"value":"scu-1"}]}`, "Web/w scu-1 scu-2 scu-3"},
		{`{"op":"add","value":{"members":[{"value":"scu-4"}],"schemas":[],"meta":{}}}`, "Web/w scu-1 scu-2 scu-3 scu-4"},
		{`{"op":"Remove","path":"members","value":[{"value":"scu-3"},{"value":"scu-9"}]}`, "Web/w scu-1 scu-2 scu-4"},
		{`{"op":"remove","path":"Members[Value EQ \"scu-4\"]"}`, "Web/w scu-1 scu-2"},
		{`{"op":"remove","path":"` + core + `:members","value":{"value":"scu-2"}}`, "Web/w scu-1"},
		{`{"op":"replace","path":"members","value":[{"value":"scu-7"}]},{"op":"replace","path":"displayName","value":"Site"},{"op":"remove","path":"externalId"}`, "Site/ scu-7"},
		{`{"op":"replace","value":{"displayName":"Web","externalId":"w","urn:acme:extra":{"a":1}}}`, "Web/w scu-7"},
		{`{"op":"remove","path":"members"}`, "Web/w"},
	} {
		if err := c.patch(g, p.ops); err != nil || now() != p.want {
			t.Errorf("%s: %q %v", p.ops, now(), err)
		}
	}
	many := make([]string, 5001)
	for i := range many {
		many[i] = fmt.Sprint("m", i)
	}
	big := string(groupBody("Grande", many...))
	list := big[strings.Index(big, "["+`{"value"`):]
	list = list[:len(list)-1]
	for _, p := range []struct{ ops, kind string }{
		{`{"op":"move","path":"members"}`, "invalidSyntax"},
		{`{"op":"remove"}`, "noTarget"},
		{`{"op":"add","value":[1]}`, "invalidValue"},
		{`{"op":"add","value":{"cor":"azul"}}`, "invalidPath"},
		{`{"op":"add","path":"members"}`, "invalidValue"},
		{`{"op":"replace","path":"members","value":null}`, "invalidValue"},
		{`{"op":"add","path":"members","value":"scu-1"}`, "invalidValue"},
		{`{"op":"add","path":"members","value":[{"value":""}]}`, "invalidValue"},
		{`{"op":"add","path":"members","value":[{"value":"a\u0000"}]}`, "invalidValue"},
		{`{"op":"add","path":"members","value":` + list + `}`, "invalidValue"},
		{`{"op":"add","path":"members[value eq \"x\"]","value":"x"}`, "invalidPath"},
		{`{"op":"remove","path":"members[type eq \"User\"]"}`, "invalidPath"},
		{`{"op":"replace","path":"id","value":"x"}`, "mutability"},
		{`{"op":"replace","path":"displayName","value":1}`, "invalidValue"},
		{`{"op":"remove","path":"displayName"}`, "invalidValue"},
		{`{"op":"replace","path":"externalId","value":"a\nb"}`, "invalidValue"},
	} {
		scimErr(t, c.patch(g, p.ops), 400, p.kind)
	}
	if now() != "Web/w" {
		t.Errorf("uma recusa mudou o grupo: %s", now())
	}
	c.must(c.patch(g, `{"op":"add","path":"members","value":`+strings.Replace(list, `{"value":"m0"},`, "", 1)+`}`))
	scimErr(t, c.patch(g, with("mais-um")), 400, "invalidValue")
	most := `{"op":"remove","path":"members","value":` + strings.Replace(list, `{"value":"m0"},`, "", 1) + `}`
	one := `{"op":"add","path":"members","value":[{"value":"m1"}]}`
	scimErr(t, c.patch(g, most+","+one), 400, "invalidValue") // cabe no grupo, e não num pedido
	_, err = c.s.CreateGroup(ctx, c.caller, []byte(big), base)
	scimErr(t, err, 400, "invalidValue")
	_, err = c.s.CreateGroup(ctx, c.caller, groupBody("WEB"), base)
	scimErr(t, err, 409, "uniqueness")
	_, err = c.s.CreateGroup(ctx, c.caller, []byte(`{}`), base)
	scimErr(t, err, 400, "invalidValue")
	_, err = c.s.CreateGroup(ctx, c.caller, []byte(`[`), base)
	scimErr(t, err, 400, "invalidSyntax")
	_, err = c.s.ReplaceGroup(ctx, c.caller, g.ID, []byte(`[`), base)
	scimErr(t, err, 400, "invalidSyntax")
	scimErr(t, c.s.PatchGroup(ctx, c.caller, g.ID, []byte(`{}`)), 400, "invalidSyntax")
	for _, id := range []string{"scg-nada", "a b"} {
		_, err := c.s.GetGroup(ctx, c.caller, id, "", base)
		scimErr(t, err, 404, "")
		scimErr(t, c.s.PatchGroup(ctx, c.caller, id, patchOf(with("a"))), 404, "")
		scimErr(t, c.s.DeleteGroup(ctx, c.caller, id), 404, "")
	}

	c.group("Dados")
	if light, err := c.s.GetGroup(ctx, c.caller, g.ID, "Members", base); err != nil || light.Members != nil {
		t.Errorf("sem os membros: %+v %v", light, err)
	}
	for _, q := range []struct {
		filter string
		total  int
	}{{"", 2}, {`displayName eq "web"`, 1}, {core + `:externalId eq "w"`, 1}, {`id eq "` + g.ID + `"`, 1}, {`displayName eq "x"`, 0}} {
		list, err := c.s.FindGroups(ctx, c.caller, scim.Query{Filter: q.filter}, base)
		if err != nil || list.TotalResults != q.total {
			t.Errorf("%s: %+v %v", q.filter, list, err)
		}
	}
	for _, q := range []scim.Query{{Filter: `members eq "a"`}, {Filter: `userName eq "a"`}} {
		_, err := c.s.FindGroups(ctx, c.caller, q, base)
		scimErr(t, err, 400, "invalidFilter")
	}
	for _, f := range []struct {
		method string
		do     func() error
	}{
		{"FindDirectoryGroups", func() error { _, err := c.s.FindGroups(ctx, c.caller, scim.Query{}, base); return err }},
		{"FindDirectoryGroups", func() error { _, err := c.s.GetGroup(ctx, c.caller, g.ID, "", base); return err }},
		{"FindDirectoryGroups", func() error { _, err := c.s.CreateGroup(ctx, c.caller, groupBody("x"), base); return err }},
		{"CreateDirectoryGroup", func() error { _, err := c.s.CreateGroup(ctx, c.caller, groupBody("x"), base); return err }},
		{"ChangeDirectoryGroup", func() error { return c.s.DeleteGroup(ctx, c.caller, g.ID) }},
		{"ReceivedGroups", func() error { _, err := c.groups.Rules(ctx, c.provider); return err }},
	} {
		c.db.Fail(f.method)
		if err := f.do(); !errors.Is(err, storetest.ErrInjected) {
			t.Errorf("%s: %v", f.method, err)
		}
	}
	c.db.Fail("LoginGroups") // só não confere se o nome estava ligado
	if err := c.patch(g, `{"op":"replace","path":"displayName","value":"Novo"}`); err != nil {
		t.Error(err)
	}
}

// Quando o SCIM passa a valer, ele não sabe de quem o provedor não mandou, e o token deixa de contar.
func TestDoLoginParaOSCIM(t *testing.T) {
	c := setupGroups(t, 0)
	solta := c.person("solta", cp.RoleAuditor)
	set := func(r cp.LoginGroups) {
		t.Helper()
		r.Provider = c.provider
		_, err := c.groups.SetRules(ctx, c.Admin, r)
		c.must(err)
	}
	enter := func(groups ...any) access.Reading {
		t.Helper()
		r, err := c.groups.Read(ctx, c.provider, map[string]any{"groups": groups})
		c.must(err)
		c.must(c.groups.Follow(ctx, c.account(solta.ID), r))
		return r
	}
	web := c.group("Web")
	set(cp.LoginGroups{Claim: "groups", Links: []cp.GroupLink{{Group: "Web", TeamID: "web", Role: cp.TeamMember}}})
	enter("Web")
	if c.teamsOf(solta.ID) != "web" {
		t.Fatal("preparo")
	}
	set(cp.LoginGroups{Source: cp.GroupsFromSCIM, Claim: "groups", AdminGroup: "Web", AdminGroupID: web.ID, Links: []cp.GroupLink{to(web, "web")}})
	if r := enter("Web"); r.Role(cp.RoleDev) != cp.RoleDev {
		t.Error("o token deu o papel de administrador")
	}
	if r := enter(); r.Role(cp.RoleAuditor) != cp.RoleAuditor {
		t.Error("o token tirou o papel")
	}
	if c.teamsOf(solta.ID) != "web" {
		t.Error("saiu do time quem o provedor nunca mandou")
	}
}

func TestLimiteDeGrupos(t *testing.T) {
	c := setupGroups(t, 0)
	for i := range 1000 {
		_, err := c.db.CreateDirectoryGroup(ctx, cp.DirectoryGroup{ID: fmt.Sprint("scg-", i), Provider: c.provider, Name: fmt.Sprint("g", i), CreatedAt: time.Unix(0, 0)})
		c.must(err)
	}
	_, err := c.s.CreateGroup(ctx, c.caller, groupBody("mais um"), base)
	scimErr(t, err, 403, "")
}

func TestRegrasDosGruposDoSCIM(t *testing.T) {
	c := setupGroups(t, 0)
	web := c.group("Web", "scu-nada")
	set := func(r cp.LoginGroups) (cp.LoginGroups, error) {
		r.Provider = c.provider
		return c.groups.SetRules(ctx, c.Admin, r)
	}
	for name, r := range map[string]cp.LoginGroups{
		"outra fonte":    {Source: "ldap"},
		"admin estranho": {Source: cp.GroupsFromSCIM, AdminGroup: "x", AdminGroupID: "a\x00"},
		"grupo estranho": {Source: cp.GroupsFromSCIM, Links: []cp.GroupLink{{Group: "x", GroupID: "a\x00", TeamID: "web", Role: cp.TeamMember}}},
	} {
		if _, err := set(r); !errors.Is(err, cp.ErrInvalidInput) {
			t.Errorf("%s: %v", name, err)
		}
	}
	saved, err := set(cp.LoginGroups{Source: cp.GroupsFromSCIM, Links: []cp.GroupLink{to(web, "web")}})
	if err != nil || len(saved.Received) != 1 || saved.Received[0].Pending[cp.MemberUnknown] != 1 {
		t.Fatalf("%+v %v", saved, err)
	}
	back, err := set(cp.LoginGroups{Source: cp.GroupsFromLogin, Claim: "groups", AdminGroup: "Chefia", AdminGroupID: web.ID, Links: []cp.GroupLink{to(web, "web")}})
	if err != nil || back.Source != cp.GroupsFromLogin || back.Links[0].GroupID != "" || back.AdminGroupID != "" {
		t.Errorf("de volta ao login: %+v %v", back, err)
	}
	list, _ := c.Store.PageAudit(ctx, cp.PageQuery{Limit: 1, Filters: []cp.Filter{{Field: "action", Op: cp.OpEq, Values: []any{"login.groups_update"}}}})
	if len(list) != 1 || !strings.Contains(list[0].Detail, "os grupos vêm do login") {
		t.Errorf("%+v", list)
	}
	_, err = c.s.Configure(ctx, c.Admin, c.provider, scim.Settings{})
	c.must(err)
	if _, err := set(cp.LoginGroups{Source: cp.GroupsFromSCIM}); !errors.Is(err, cp.ErrConflict) {
		t.Errorf("sem o SCIM ligado: %v", err)
	}
	wrong := -1
	if _, err := c.s.Configure(ctx, c.Admin, c.provider, scim.Settings{Enabled: true, MaxLeaves: &wrong}); !errors.Is(err, cp.ErrInvalidInput) {
		t.Errorf("freio negativo: %v", err)
	}
}

func TestPapelDoGrupoNaoFicaPreso(t *testing.T) {
	for name, stop := range map[string]func(c *groupScene){
		"opção desligada": func(c *groupScene) { c.link(scim.Group{}) },
		"SCIM desligado": func(c *groupScene) {
			_, err := c.s.Configure(ctx, c.Admin, c.provider, scim.Settings{})
			c.must(err)
		},
	} {
		t.Run(name, func(t *testing.T) {
			c := setupGroups(t, 0)
			ana := c.person("ana", cp.RoleDev)
			c.link(c.group("Chefia", c.create(c.caller, "ana").ID))
			fixed := func() bool {
				t.Helper()
				list, err := c.logins.People(ctx)
				c.must(err)
				return list[slices.IndexFunc(list, func(u cp.User) bool { return u.ID == ana.ID })].ExternalRole
			}
			if err := c.logins.SetAccess(ctx, c.Admin, ana.ID, cp.RoleDev, false); !errors.Is(err, cp.ErrConflict) || !fixed() {
				t.Fatalf("enquanto o grupo responde: %v", err)
			}
			stop(c)
			if c.account(ana.ID).Role != cp.RoleAdmin || fixed() {
				t.Error("desligar não rebaixa ninguém, e libera a mudança à mão")
			}
			c.db.Fail("LoginGroups")
			if err := c.logins.SetAccess(ctx, c.Admin, ana.ID, cp.RoleDev, false); !errors.Is(err, storetest.ErrInjected) {
				t.Errorf("sem saber quem responde: %v", err)
			}
			if _, err := c.logins.People(ctx); !errors.Is(err, storetest.ErrInjected) {
				t.Errorf("a lista, sem saber: %v", err)
			}
			c.db.Fail()
			c.must(c.logins.SetAccess(ctx, c.Admin, ana.ID, cp.RoleDev, false))
			if c.account(ana.ID).Role != cp.RoleDev || fixed() {
				t.Error("mudado à mão")
			}
			c.must(c.logins.SetAccess(ctx, c.Admin, ana.ID, cp.RoleAuditor, false))
		})
	}
}

func TestAuditoriaDoGrupoRecriado(t *testing.T) {
	c := setupGroups(t, 0)
	c.person("ana", cp.RoleDev)
	first := c.group("Chefia")
	c.link(first)
	c.must(c.s.DeleteGroup(ctx, c.caller, first.ID))
	second := c.group("Chefia", c.create(c.caller, "ana").ID)
	c.link(second)
	list, _ := c.Store.PageAudit(ctx, cp.PageQuery{Limit: 1, Filters: []cp.Filter{{Field: "action", Op: cp.OpEq, Values: []any{"login.groups_update"}}}})
	if len(list) != 1 || !strings.Contains(list[0].Detail, `passou a ser outro "Chefia"`) || !strings.Contains(list[0].Detail, second.ID) {
		t.Errorf("%+v", list)
	}
}

// Quem não tem conta não muda time nenhum, e quem foi desligada já foi cortada: nenhuma das duas
// respostas espera um acerto dos times em curso.
func TestAPessoaNaoEsperaOsTimes(t *testing.T) {
	c := setupGroups(t, 0)
	ana := c.person("ana", cp.RoleDev)
	a := c.create(c.caller, "ana").ID
	var asked []string
	c.s.Follow = func(_ context.Context, _, accountID string) error {
		asked = append(asked, accountID)
		return nil
	}
	caio := c.create(c.caller, "caio").ID
	_, err := c.s.Patch(ctx, c.caller, caio, patchOf(`{"op":"replace","path":"displayName","value":"Caio"}`), base)
	c.must(err)
	_, err = c.s.Patch(ctx, c.caller, a, patchOf(turnOff), base)
	c.must(err)
	if len(asked) != 0 || !c.account(ana.ID).Disabled {
		t.Errorf("esperou os times de %q", asked)
	}
	rounds := make(meter)
	c.s.Meter = rounds
	running, stop := context.WithCancel(ctx)
	defer stop()
	go c.s.Watch(running, time.Hour)
	c.must(<-rounds)
	_, err = c.s.Patch(ctx, c.caller, a, patchOf(turnOff), base)
	c.must(err)
	c.must(<-rounds) // a rotina acerta o resto, sem esperar o intervalo
}

func TestCadaGrupoRenomeadoTemOSeuAviso(t *testing.T) {
	c := setupGroups(t, 0)
	var groups []scim.Group
	var links []cp.GroupLink
	for i := range 12 {
		g := c.group(fmt.Sprint("g", i))
		groups, links = append(groups, g), append(links, to(g, "web"))
	}
	c.link(scim.Group{}, links...)
	for i, g := range groups {
		c.must(c.patch(g, fmt.Sprintf(`{"op":"replace","path":"displayName","value":"novo %d"}`, i)))
		c.must(c.patch(g, fmt.Sprintf(`{"op":"replace","path":"displayName","value":"outro %d"}`, i)))
	}
	sent := c.notices.sent
	if len(sent) != 10 || !strings.Contains(sent[0], "novo 0") || !strings.Contains(sent[1], "novo 1") || strings.Contains(sent[8], "Pode haver outras") || !strings.Contains(sent[9], "Pode haver outras") {
		t.Errorf("%d: %s", len(sent), strings.Join(sent, "\n"))
	}
	if n := strings.Count(strings.Join(c.audited(), "\n"), "directory.refused"); n != 12 {
		t.Errorf("a auditoria tem cada grupo: %d", n)
	}
}

// Um pedido de quem não conhece a origem não troca o SCIM pelo token, nem apaga a escolha.
func TestPedidoAntigoNaoTrocaAOrigem(t *testing.T) {
	c := setupGroups(t, 0)
	web, chiefs := c.group("Web"), c.group("Chefia")
	c.link(chiefs, to(web, "web"))
	plain := func(name string) cp.GroupLink { return cp.GroupLink{Group: name, TeamID: "web", Role: cp.TeamMember} }
	for name, r := range map[string]cp.LoginGroups{
		"ligação de antes":              {Claim: "groups", Links: []cp.GroupLink{plain("Web")}},
		"ligação nova":                  {Links: []cp.GroupLink{plain("Outro")}},
		"administradores de antes":      {AdminGroup: "Chefia"},
		"com a origem, sem a escolha":   {Source: cp.GroupsFromSCIM, Links: []cp.GroupLink{plain("Web")}},
		"com a origem, administradores": {Source: cp.GroupsFromSCIM, AdminGroup: "Chefia"},
	} {
		r.Provider = c.provider
		if _, err := c.groups.SetRules(ctx, c.Admin, r); !errors.Is(err, cp.ErrConflict) || !strings.Contains(err.Error(), "groupId") {
			t.Errorf("%s: %v", name, err)
		}
	}
	now, err := c.groups.Rules(ctx, c.provider)
	c.must(err)
	if now.Source != cp.GroupsFromSCIM || now.AdminGroupID != chiefs.ID || len(now.Links) != 1 || now.Links[0].GroupID != web.ID {
		t.Fatalf("a recusa mudou as regras: %+v", now)
	}
	saved, err := c.groups.SetRules(ctx, c.Admin, cp.LoginGroups{Provider: c.provider, Links: []cp.GroupLink{to(web, "web")}})
	if err != nil || saved.Source != cp.GroupsFromSCIM || saved.Links[0].GroupID != web.ID {
		t.Errorf("com os ids, vale sem dizer a origem: %+v %v", saved, err)
	}
	// Uma ligação que ninguém conferiu continua à espera, e pode ser salva assim.
	_, err = c.groups.SetRules(ctx, c.Admin, cp.LoginGroups{Provider: c.provider, Source: cp.GroupsFromSCIM, Links: []cp.GroupLink{to(web, "web"), plain("Antiga")}})
	c.must(err)
	_, err = c.groups.SetRules(ctx, c.Admin, cp.LoginGroups{Provider: c.provider, Source: cp.GroupsFromLogin, Claim: "groups", Links: []cp.GroupLink{plain("Web")}})
	c.must(err)
}
