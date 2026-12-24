package storetest

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
)

// groupScene é um provedor que manda pessoas e grupos por SCIM, com dois times.
type groupScene struct{ *scimScene }

func newGroupScene(t *testing.T, s cp.Store, maxLeaves int) *groupScene {
	d := cp.NewDirectory("")
	d.MaxLeaves = maxLeaves
	c := &groupScene{newSCIMScene(t, s, d)}
	for _, id := range []string{"web", "dados"} {
		c.must(s.CreateTeam(ctx, cp.Team{ID: id, Name: id, Policy: cp.Unrestricted}))
	}
	return c
}

// person é alguém que já entrou e que o provedor mandou.
func (c *groupScene) person(name string) (account cp.User, member string) {
	c.Helper()
	u := c.enter("idp-s|"+name, cp.RoleDev)
	return u, c.sent(name, true).User.ID
}

func (c *groupScene) group(id, name string, members ...string) cp.DirectoryGroup {
	c.Helper()
	c.n++
	out, err := c.CreateDirectoryGroup(ctx, cp.DirectoryGroup{ID: id, Provider: "idp-s", Name: name, Members: members, CreatedAt: c.at.Add(time.Duration(c.n) * time.Second)})
	c.must(err)
	return out.Group
}

func (c *groupScene) members(id string, members ...string) (cp.DirectoryGroupChange, error) {
	return c.ChangeDirectoryGroup(ctx, "idp-s", id, c.at, func(g *cp.DirectoryGroup) error { g.Members = members; return nil })
}

func (c *groupScene) rename(id, name string) {
	c.Helper()
	_, err := c.ChangeDirectoryGroup(ctx, "idp-s", id, c.at, func(g *cp.DirectoryGroup) error { g.Name = name; return nil })
	c.must(err)
}

func (c *groupScene) rules(adminID, admin string, links ...cp.GroupLink) error {
	return c.PutLoginGroups(ctx, cp.LoginGroups{Provider: "idp-s", Source: cp.GroupsFromSCIM, AdminGroup: admin, AdminGroupID: adminID, Links: links})
}

func (c *groupScene) gaps(accountID string) []string {
	c.Helper()
	list, err := c.GroupGaps(ctx, "idp-s", accountID, 100)
	c.must(err)
	return list
}

func (c *groupScene) standing(accountID string) cp.GroupStanding {
	c.Helper()
	out, err := c.GroupStanding(ctx, "idp-s", accountID)
	c.must(err)
	return out
}

func (c *groupScene) in(teamID, accountID string) (cp.Member, bool) {
	c.Helper()
	list, err := c.ListMembers(ctx, teamID)
	c.must(err)
	i := slices.IndexFunc(list, func(m cp.Member) bool { return m.UserID == accountID })
	if i < 0 {
		return cp.Member{}, false
	}
	return list[i], true
}

func link(group, id, team string, role cp.TeamRole) cp.GroupLink {
	return cp.GroupLink{Group: group, GroupID: id, TeamID: team, Role: role}
}

func testDirectoryGroups(t *testing.T, s cp.Store) {
	c := newGroupScene(t, s, 0)
	ana, a := c.person("ana")
	bia, b := c.person("bia")
	c.group("scg-1", "Web", b, a, a, "scu-nada")
	_, err := s.CreateDirectoryGroup(ctx, cp.DirectoryGroup{ID: "scg-x", Provider: "idp-s", Name: "WEB", CreatedAt: c.at})
	c.check("nome repetido, sem ligar para maiúsculas", errors.Is(err, cp.ErrConflict))
	c.must(func() error {
		_, err := s.CreateDirectoryGroup(ctx, cp.DirectoryGroup{ID: "scg-2", Provider: "idp-s", Name: "Dados", ExternalID: "e", CreatedAt: c.at.Add(time.Hour)})
		return err
	}())
	_, err = s.CreateDirectoryGroup(ctx, cp.DirectoryGroup{ID: "scg-x", Provider: "idp-s", Name: "Outro", ExternalID: "e", CreatedAt: c.at})
	c.check("identificador repetido", errors.Is(err, cp.ErrConflict))
	_, err = s.ChangeDirectoryGroup(ctx, "idp-s", "scg-2", c.at, func(g *cp.DirectoryGroup) error { g.Name = "web"; return nil })
	c.check("mudar para um nome repetido", errors.Is(err, cp.ErrConflict))
	_, err = s.ChangeDirectoryGroup(ctx, cp.SSOProvider, "scg-1", c.at, nil)
	c.check("o grupo é de outro provedor", errors.Is(err, cp.ErrNotFound))
	no := errors.New("não")
	_, err = s.ChangeDirectoryGroup(ctx, "idp-s", "scg-1", c.at, func(g *cp.DirectoryGroup) error { g.Members = nil; return no })
	c.check("a mudança recusada", errors.Is(err, no))
	for _, q := range []struct {
		q       cp.DirectoryQuery
		n, of   int
		members int
	}{
		{cp.DirectoryQuery{Limit: 9}, 2, 2, 0}, {cp.DirectoryQuery{}, 0, 2, 0}, {cp.DirectoryQuery{Offset: 1, Limit: 9}, 1, 2, 0},
		{cp.DirectoryQuery{Field: cp.DirectoryByID, Value: "scg-1", Limit: 1}, 1, 1, 3}, {cp.DirectoryQuery{Field: cp.DirectoryByID, Value: "scg-9", Limit: 1}, 0, 0, 0},
		{cp.DirectoryQuery{Field: cp.DirectoryByID, Value: "scg-1"}, 0, 1, 0},
		{cp.DirectoryQuery{Field: cp.DirectoryByName, Value: "wEB", Limit: 9}, 1, 1, 0}, {cp.DirectoryQuery{Field: cp.DirectoryByExternalID, Value: "e", Limit: 9}, 1, 1, 0},
	} {
		list, total, err := s.FindDirectoryGroups(ctx, "idp-s", q.q)
		c.check(fmt.Sprintf("busca %+v", q.q), err == nil && len(list) == q.n && total == q.of && (len(list) == 0 || len(list[0].Members) == q.members))
	}
	d, _ := s.Directory(ctx, "idp-s")
	c.check("um grupo também é um aviso", d.LastChangeAt != nil && d.LastChangeAt.Equal(c.at.Add(time.Hour)))

	// Só valem os grupos que alguém escolheu, com o nome que viu.
	c.check("sem ligação, ninguém entra", len(c.gaps("")) == 0 && !c.standing(ana.ID).Known)
	c.check("grupo que não existe", errors.Is(c.rules("", "", link("Web", "scg-9", "web", cp.TeamMember)), cp.ErrPolicyChanged))
	c.check("grupo de outro provedor", errors.Is(s.PutLoginGroups(ctx, cp.LoginGroups{Provider: cp.SSOProvider, Source: cp.GroupsFromSCIM, Links: []cp.GroupLink{link("Web", "scg-1", "web", cp.TeamMember)}}), cp.ErrPolicyChanged))
	c.check("nome que não é o dele", errors.Is(c.rules("", "", link("web", "scg-1", "web", cp.TeamMember)), cp.ErrPolicyChanged))
	c.check("grupo de administradores que não existe", errors.Is(c.rules("scg-9", "x"), cp.ErrPolicyChanged))
	c.must(c.rules("", "", link("Web", "scg-1", "web", cp.TeamMember)))
	got, _ := s.LoginGroups(ctx, "idp-s")
	c.check("as regras", got.ActiveSCIM() && got.SCIM && got.Links[0].GroupID == "scg-1")
	c.check("quem falta entrar", slices.Equal(c.gaps(""), slices.Sorted(slices.Values([]string{ana.ID, bia.ID}))) && slices.Equal(c.gaps(bia.ID), []string{bia.ID}))
	c.check("os times dela", maps.Equal(c.standing(ana.ID).Teams, map[string]cp.TeamRole{"web": cp.TeamMember}))
	c.check("papel que o grupo não dá", errors.Is(s.PutGroupMember(ctx, "web", ana.ID, "idp-s", cp.TeamMaintainer), cp.ErrNotFound))
	chief, _ := s.UpsertUser(ctx, cp.User{Subject: "idp-chefe|1", Email: "x@example.com", Name: "x", Role: cp.RoleAdmin})
	c.check("quem não está no grupo não entra", errors.Is(s.PutGroupMember(ctx, "web", chief.ID, "idp-s", cp.TeamMember), cp.ErrNotFound))
	c.must(s.PutGroupMember(ctx, "web", ana.ID, "idp-s", cp.TeamMember))
	m, _ := c.in("web", ana.ID)
	c.check("pelo grupo", m.FromGroup && m.Fixed && slices.Equal(m.Via, []string{"Web"}))
	c.check("quem ainda está no grupo não sai por ele", errors.Is(s.RemoveGroupMember(ctx, "web", ana.ID, "idp-s"), cp.ErrNotFound))
	c.must(s.AddMember(ctx, "web", bia.ID, cp.TeamMember))
	m, _ = c.in("web", bia.ID)
	c.check("à mão, nada falta", len(c.gaps("")) == 0 && !m.FromGroup && len(m.Via) == 0)

	// Desligado, em conflito ou sem conta: não entra, e quem já está fica até sair do grupo.
	gil, g := c.person("gil")
	_, err = c.members("scg-1", a, b, g)
	c.must(err)
	_, err = c.turn(g, false, c.at)
	c.must(err)
	c.check("desligada não entra", len(c.gaps(gil.ID)) == 0 && errors.Is(s.PutGroupMember(ctx, "web", gil.ID, "idp-s", cp.TeamMember), cp.ErrNotFound))
	_, err = c.turn(a, false, c.at)
	c.must(err)
	c.check("desligada, quem está fica", len(c.gaps(ana.ID)) == 0 && c.standing(ana.ID).Holds("web"))
	_, err = c.turn(a, true, c.at)
	c.must(err)

	c.check("desligada, o grupo não a põe", len(c.standing(gil.ID).Teams) == 0 && c.standing(gil.ID).Holds("web"))

	// Nem uma apagada, nem alguém de outro provedor com o ID na lista.
	leo, l := c.person("leo")
	zoe := c.enter("zoe", cp.RoleDev)
	c.must(s.PutDirectory(ctx, cp.Directory{Provider: cp.SSOProvider, Enabled: true, Claim: "sub"}))
	other, err := s.CreateDirectoryUser(ctx, cp.DirectoryUser{ID: "scu-zoe", Provider: cp.SSOProvider, ExternalID: "zoe", UserName: "zoe", Active: true, CreatedAt: c.at})
	c.must(err)
	_, err = s.MeetDirectory(ctx, cp.SSOProvider, zoe.ID, "zoe", c.at)
	c.must(err)
	_, err = c.members("scg-1", a, b, l, other.User.ID)
	c.must(err)
	c.check("a do outro provedor existe e tem conta", slices.Equal(c.gaps(""), []string{leo.ID}))
	c.check("a do outro provedor não entra", errors.Is(s.PutGroupMember(ctx, "web", zoe.ID, "idp-s", cp.TeamMember), cp.ErrNotFound))
	met, err := s.MeetDirectory(ctx, "idp-s", c.enter("idp-s|outra", cp.RoleDev).ID, "leo", c.at)
	c.check("em conflito não entra", err == nil && met.User.Conflict && len(c.gaps("")) == 0 && errors.Is(s.PutGroupMember(ctx, "web", leo.ID, "idp-s", cp.TeamMember), cp.ErrNotFound))
	c.remove(l)
	c.check("apagada não entra", len(c.gaps("")) == 0 && errors.Is(s.PutGroupMember(ctx, "web", leo.ID, "idp-s", cp.TeamMember), cp.ErrNotFound))

	// Outro nome: quem está fica, quem sai sai, e ninguém entra até alguém conferir.
	eva, e := c.person("eva")
	c.rename("scg-1", "Toda a empresa")
	_, err = c.members("scg-1", a, b, e)
	c.must(err)
	c.check("renomeado, ninguém entra", len(c.gaps("")) == 0 && len(c.standing(eva.ID).Teams) == 0 && errors.Is(s.PutGroupMember(ctx, "web", eva.ID, "idp-s", cp.TeamMember), cp.ErrNotFound))
	m, _ = c.in("web", ana.ID)
	c.check("renomeado, quem está fica, sem o grupo responder", m.FromGroup && !m.Fixed && errors.Is(s.RemoveGroupMember(ctx, "web", ana.ID, "idp-s"), cp.ErrNotFound))
	c.must(c.rules("", "", link("Web", "scg-1", "web", cp.TeamMember)))
	c.check("guardar o resto não confere o nome", len(c.gaps("")) == 0)
	c.must(c.rules("", "", link("Toda a empresa", "scg-1", "web", cp.TeamMaintainer)))
	c.check("conferido, vale para todos", slices.Contains(c.gaps(""), eva.ID) && slices.Contains(c.gaps(""), ana.ID))
	c.must(s.PutGroupMember(ctx, "web", ana.ID, "idp-s", cp.TeamMaintainer))

	// Apagado e recriado com o mesmo nome, é outro grupo.
	out, err := s.ChangeDirectoryGroup(ctx, "idp-s", "scg-1", c.at, nil)
	c.check("apagar conta quem sai", err == nil && out.Leaving == 1 && out.Removed == 3)
	c.group("scg-3", "Toda a empresa", e)
	c.check("o recriado não herda a ligação", slices.Equal(c.gaps(""), []string{ana.ID}))
	c.must(s.RemoveGroupMember(ctx, "web", ana.ID, "idp-s"))
	c.check("todos em dia", len(c.gaps("")) == 0)

	// Dois grupos no mesmo time: vale o papel maior, e sair de um não tira do outro.
	c.group("scg-4", "Cuida", a)
	_, err = c.members("scg-3", a)
	c.must(err)
	c.must(c.rules("", "", link("Toda a empresa", "scg-3", "web", cp.TeamMember), link("Cuida", "scg-4", "web", cp.TeamMaintainer)))
	c.check("o papel maior", c.standing(ana.ID).Teams["web"] == cp.TeamMaintainer)
	c.must(s.PutGroupMember(ctx, "web", ana.ID, "idp-s", cp.TeamMaintainer))
	m, _ = c.in("web", ana.ID)
	c.check("os dois grupos", slices.Equal(m.Via, []string{"Cuida", "Toda a empresa"}))
	out, err = c.members("scg-4")
	c.check("sair de um não é sair do time", err == nil && out.Leaving == 0 && slices.Equal(c.gaps(""), []string{ana.ID}) && c.standing(ana.ID).Teams["web"] == cp.TeamMember)
	c.must(s.PutGroupMember(ctx, "web", ana.ID, "idp-s", cp.TeamMember))

	// Mudar as ligações não tira ninguém na hora.
	c.must(c.rules("", "", link("Toda a empresa", "scg-3", "dados", cp.TeamMember)))
	m, _ = c.in("web", ana.ID)
	now := c.standing(ana.ID)
	c.check("sem ligação, fica sem confirmação", m.FromGroup && !m.Fixed && slices.Equal(now.Unsure, []string{"web"}) && !now.Holds("web") && slices.Equal(c.gaps(""), []string{ana.ID}))
	c.must(s.PutGroupMember(ctx, "dados", ana.ID, "idp-s", cp.TeamMember))
	c.check("e não é uma pendência", len(c.gaps("")) == 0)
	c.must(s.RemoveGroupMember(ctx, "web", ana.ID, "idp-s"))

	// Uma ligação feita pelo nome, para o login, espera alguém escolher o grupo.
	c.must(c.rules("", "", link("Toda a empresa", "", "dados", cp.TeamMember)))
	_, err = c.members("scg-3")
	c.must(err)
	m, _ = c.in("dados", ana.ID)
	c.check("sem escolher, ninguém entra nem sai", len(c.gaps("")) == 0 && !m.Fixed && slices.Equal(c.standing(ana.ID).Keep, []string{"dados"}))

	// Do login, os grupos recebidos não valem.
	c.must(s.PutLoginGroups(ctx, cp.LoginGroups{Provider: "idp-s", Source: cp.GroupsFromLogin, Claim: "groups", Links: []cp.GroupLink{link("x", "", "dados", cp.TeamMember)}}))
	c.check("uma fonte só", len(c.gaps("")) == 0 && !c.standing(ana.ID).Known)
	c.must(s.RemoveGroupMember(ctx, "dados", ana.ID, "idp-s"))
}

func testGroupsStop(t *testing.T, s cp.Store) {
	c := newGroupScene(t, s, 0)
	ana, a := c.person("ana")
	c.group("scg-1", "Web", a)
	c.must(c.rules("scg-1", "Web", link("Web", "scg-1", "web", cp.TeamMember)))
	c.must(s.PutGroupMember(ctx, "web", ana.ID, "idp-s", cp.TeamMember))
	provider := cp.LoginProvider{ID: "idp-s", Name: "Acme", Kind: cp.LoginOIDC, IssuerURL: "https://login.example.com", ClientID: "c", Allowed: []string{}}
	c.must(s.PutLoginProvider(ctx, provider))
	got, _ := s.LoginGroups(ctx, "idp-s")
	m, _ := c.in("web", ana.ID)
	c.check("com o login desligado, o provedor ainda avisa", got.ActiveSCIM() && m.Fixed)
	d, _ := s.Directory(ctx, "idp-s")
	d.Enabled = false
	c.must(s.PutDirectory(ctx, d))
	got, _ = s.LoginGroups(ctx, "idp-s")
	m, _ = c.in("web", ana.ID)
	c.check("sem o SCIM, param", got.Stopped == cp.GroupsNoSCIM && !m.Fixed && len(c.gaps("")) == 0 && errors.Is(s.SetGroupAdmin(ctx, ana.ID, "idp-s", true), cp.ErrNotFound))
	d.Enabled = true
	c.must(s.PutDirectory(ctx, d))

	provider.IssuerURL = "https://outro.example.com"
	c.must(s.PutLoginProvider(ctx, provider))
	got, _ = s.LoginGroups(ctx, "idp-s")
	c.check("outro endereço os para", got.Stopped == cp.GroupsMoved && len(c.gaps("")) == 0)
	c.must(s.PutDirectory(ctx, d))
	got, _ = s.LoginGroups(ctx, "idp-s")
	_, total, _ := s.FindDirectoryGroups(ctx, "idp-s", cp.DirectoryQuery{})
	c.check("o SCIM conferido apaga os grupos e solta as ligações, que ainda esperam", total == 0 && got.Stopped == cp.GroupsMoved && got.Links[0].GroupID == "" && got.AdminGroupID == "")
	c.must(c.rules("", "", got.Links...))
	m, in := c.in("web", ana.ID)
	c.check("quem estava fica", in && !m.Fixed && len(c.gaps("")) == 0)
	c.group("scg-2", "Web")
	c.must(s.DeleteLoginProvider(ctx, "idp-s"))
	_, total, _ = s.FindDirectoryGroups(ctx, "idp-s", cp.DirectoryQuery{})
	c.check("o provedor leva os grupos", total == 0)
}

func testLeavesBrake(t *testing.T, s cp.Store) {
	c := newGroupScene(t, s, 2)
	var accounts []cp.User
	var ids []string
	for i := range 5 {
		u, id := c.person(fmt.Sprint("p", i))
		accounts, ids = append(accounts, u), append(ids, id)
	}
	c.group("scg-1", "Web", ids...)
	c.group("scg-2", "Dados", ids[4])
	c.must(c.rules("", "", link("Web", "scg-1", "web", cp.TeamMember), link("Dados", "scg-2", "dados", cp.TeamMember)))
	for _, u := range accounts {
		c.must(s.PutGroupMember(ctx, "web", u.ID, "idp-s", cp.TeamMember))
	}
	c.must(s.PutGroupMember(ctx, "dados", accounts[4].ID, "idp-s", cp.TeamMember))
	_, err := c.members("scg-1")
	list, _, _ := s.FindDirectoryGroups(ctx, "idp-s", cp.DirectoryQuery{Field: cp.DirectoryByID, Value: "scg-1", Limit: 1})
	c.check("esvaziar é recusado inteiro", errors.Is(err, cp.ErrLeavesBrake) && len(list[0].Members) == 5 && len(c.gaps("")) == 0)
	_, err = s.ChangeDirectoryGroup(ctx, "idp-s", "scg-1", c.at, nil)
	c.check("apagar também", errors.Is(err, cp.ErrLeavesBrake))
	out, err := c.members("scg-1", ids[1:]...)
	c.check("uma pessoa", err == nil && out.Leaving == 1 && slices.Equal(c.gaps(""), []string{accounts[0].ID}))
	c.must(s.RemoveGroupMember(ctx, "web", accounts[0].ID, "idp-s"))
	_, err = c.members("scg-1", ids...)
	c.must(err)
	c.must(s.PutGroupMember(ctx, "web", accounts[0].ID, "idp-s", cp.TeamMember))
	_, err = c.members("scg-1", ids[0], ids[1], ids[2])
	c.check("voltar não devolve a cota", errors.Is(err, cp.ErrLeavesBrake))
	out, err = c.members("scg-1", ids[1:]...)
	c.check("a mesma pessoa conta uma vez", err == nil && out.Leaving == 1)
	c.must(s.RemoveGroupMember(ctx, "web", accounts[0].ID, "idp-s"))
	out, err = c.members("scg-1", ids[1], ids[2], ids[3])
	c.check("dois times, uma pessoa", err == nil && out.Leaving == 1)
	out, err = s.ChangeDirectoryGroup(ctx, "idp-s", "scg-2", c.at, nil)
	c.check("de outro grupo, a mesma pessoa", err == nil && out.Leaving == 1)
	_, err = c.members("scg-1", ids[1], ids[2])
	c.check("a cota acabou", errors.Is(err, cp.ErrLeavesBrake))
	_, err = c.ChangeDirectoryGroup(ctx, "idp-s", "scg-1", c.at.Add(cp.BrakeWindow), func(g *cp.DirectoryGroup) error { g.Members = ids[1:3]; return nil })
	c.check("uma hora depois", err == nil)
	d, _ := s.Directory(ctx, "idp-s")
	c.check("o limite é guardado", d.MaxLeaves == 2)
	d.MaxLeaves = 0
	c.must(s.PutDirectory(ctx, d))
	_, err = c.members("scg-1")
	c.check("sem limite", err == nil)
}

func testGroupAdmin(t *testing.T, s cp.Store) {
	c := newGroupScene(t, s, 0)
	ana, a := c.person("ana")
	eva, e := c.person("eva")
	c.must(s.SetUserAccess(ctx, eva.ID, cp.RoleAdmin, false))
	c.group("scg-1", "Chefia", a, e)
	c.must(c.rules("", ""))
	c.check("sem a opção, nenhum grupo dá o papel", len(c.gaps("")) == 0 && c.standing(ana.ID).Admin == nil && errors.Is(s.SetGroupAdmin(ctx, ana.ID, "idp-s", true), cp.ErrNotFound))
	c.must(c.rules("scg-1", "Chefia"))
	c.check("só falta a quem não é", slices.Equal(c.gaps(""), []string{ana.ID}))
	c.must(s.SetGroupAdmin(ctx, ana.ID, "idp-s", true))
	c.check("pelo grupo", c.account(ana.ID).Role == cp.RoleAdmin && c.account(ana.ID).AdminGroup == "idp-s" && c.account(ana.ID).ExternalRole)
	again, err := s.UpsertUser(ctx, cp.User{Subject: ana.Subject, Email: ana.Email, Name: ana.Name, Role: cp.RoleDev})
	c.check("o token não o tira", err == nil && again.Role == cp.RoleAdmin && again.ExternalRole)
	c.check("quem está no grupo não o perde", errors.Is(s.SetGroupAdmin(ctx, ana.ID, "idp-s", false), cp.ErrNotFound))

	c.rename("scg-1", "Todos")
	bia, novo := c.person("bia")
	_, err = c.members("scg-1", a, e, novo)
	c.must(err)
	c.check("renomeado, não promove ninguém nem rebaixa", len(c.gaps("")) == 0 && c.standing(bia.ID).Admin == nil)
	c.rename("scg-1", "Chefia")

	out, err := c.members("scg-1")
	c.check("sair conta no freio", err == nil && out.Leaving == 1 && slices.Equal(c.gaps(""), []string{ana.ID}))
	c.must(s.SetGroupAdmin(ctx, ana.ID, "idp-s", false))
	c.check("rebaixada, e quem era à mão continua", c.account(ana.ID).Role == cp.RoleDev && c.account(ana.ID).AdminGroup == "" && c.account(eva.ID).Role == cp.RoleAdmin && len(c.gaps("")) == 0)

	_, err = c.members("scg-1", a)
	c.must(err)
	c.must(s.SetGroupAdmin(ctx, ana.ID, "idp-s", true))
	c.must(s.SetUserAccess(ctx, ana.ID, cp.RoleDev, false))
	c.must(s.SetUserAccess(ctx, ana.ID, cp.RoleAdmin, false))
	c.check("dado à mão, o papel já não é do grupo", c.account(ana.ID).AdminGroup == "")
	c.must(s.SetUserAccess(ctx, ana.ID, cp.RoleDev, false))
	c.must(s.SetGroupAdmin(ctx, ana.ID, "idp-s", true))
	c.enter("idp-chefe|1", cp.RoleDev)
	c.must(s.SetUserAccess(ctx, eva.ID, cp.RoleDev, false))
	_, err = c.members("scg-1")
	c.must(err)
	c.check("o último administrador que entra", errors.Is(s.SetGroupAdmin(ctx, ana.ID, "idp-s", false), cp.ErrLastAdmin) && c.account(ana.ID).Role == cp.RoleAdmin)
	c.must(s.SetUserAccess(ctx, eva.ID, cp.RoleAdmin, false))
	c.must(c.rules("", ""))
	again, err = s.UpsertUser(ctx, cp.User{Subject: ana.Subject, Email: ana.Email, Name: ana.Name, Role: cp.RoleDev})
	c.check("sem a opção, o token volta a mandar", err == nil && again.Role == cp.RoleDev && again.AdminGroup == "")

	// Com o SCIM desligado ou o endereço mudado, o grupo não responde, e o papel não fica preso.
	login := func(role cp.Role) cp.User {
		t.Helper()
		u, err := s.UpsertUser(ctx, cp.User{Subject: ana.Subject, Email: ana.Email, Name: ana.Name, Role: role})
		c.must(err)
		return u
	}
	scim := func(on bool) {
		t.Helper()
		d, err := s.Directory(ctx, "idp-s")
		c.must(err)
		d.Enabled = on
		c.must(s.PutDirectory(ctx, d))
	}
	providers, err := s.ListLoginProviders(ctx)
	c.must(err)
	provider := providers[slices.IndexFunc(providers, func(p cp.LoginProvider) bool { return p.ID == "idp-s" })]
	home := provider.IssuerURL
	move := func(issuer string) {
		t.Helper()
		provider.IssuerURL = issuer
		c.must(s.PutLoginProvider(ctx, provider))
	}
	for name, stop := range map[string][2]func(){
		"SCIM desligado":  {func() { scim(false) }, func() { scim(true) }},
		"endereço mudado": {func() { move("https://outro.example.com") }, func() { move(home) }},
	} {
		c.must(c.rules("scg-1", "Chefia"))
		_, err = c.members("scg-1", a)
		c.must(err)
		c.must(s.SetGroupAdmin(ctx, ana.ID, "idp-s", true))
		c.check(name+": antes, o token não o tira", login(cp.RoleDev).Role == cp.RoleAdmin)
		stop[0]()
		u := login("")
		c.check(name+": sem o token dizer, fica, e não é mais do provedor", u.Role == cp.RoleAdmin && !u.ExternalRole)
		u = login(cp.RoleAdmin)
		c.check(name+": o token que o dá passa a responder", u.Role == cp.RoleAdmin && u.ExternalRole && u.AdminGroup == "")
		u = login(cp.RoleDev)
		c.check(name+": o login o acerta", u.Role == cp.RoleDev && u.AdminGroup == "")
		stop[1]()
		c.must(s.SetGroupAdmin(ctx, ana.ID, "idp-s", true))
		stop[0]()
		c.check(name+": direto a desenvolvedora", login(cp.RoleDev).Role == cp.RoleDev)
		stop[1]()
		c.must(s.SetGroupAdmin(ctx, ana.ID, "idp-s", true))
		c.must(s.SetUserAccess(ctx, ana.ID, cp.RoleDev, false))
		c.check(name+": mudado à mão, não fica preso no papel novo", !c.account(ana.ID).ExternalRole)
	}
}

func testReceivedGroups(t *testing.T, s cp.Store) {
	c := newGroupScene(t, s, 0)
	_, a := c.person("ana")
	waiting := c.sent("caio", true).User.ID
	_, off := c.person("bia")
	_, err := c.turn(off, false, c.at)
	c.must(err)
	c.group("scg-1", "web", a, waiting, off, "grupo-de-outro", "z1", "z2", "z3", "z4")
	c.group("scg-2", "Dados")
	list, err := s.ReceivedGroups(ctx, "idp-s")
	if err != nil || len(list) != 2 || list[0].Name != "Dados" || list[0].Members != 0 || len(list[0].Pending) != 0 || list[0].Issues == nil {
		t.Fatalf("%+v %v", list, err)
	}
	g := list[1]
	c.check("contados", g.Members == 8 && maps.Equal(g.Pending, map[cp.MemberState]int{cp.MemberUnknown: 5, cp.MemberOff: 1, cp.MemberWaiting: 1}))
	c.check("só os primeiros", len(g.Issues) == cp.MaxMemberIssues && g.Issues[0] == cp.MemberIssue{State: cp.MemberUnknown, Name: "grupo-de-outro"})
	_, err = c.members("scg-1", a, waiting, off)
	c.must(err)
	list, _ = s.ReceivedGroups(ctx, "idp-s")
	c.check("com o nome de cada uma", slices.Equal(list[1].Issues, []cp.MemberIssue{{State: cp.MemberOff, Name: "bia@Example.com"}, {State: cp.MemberWaiting, Name: "caio@Example.com"}}))
}

func testReviewDirectory(t *testing.T, s cp.Store) {
	c := newSCIMScene(t, s, cp.NewDirectory(""))
	enter := func(subject, email string) cp.User {
		u, err := s.UpsertUser(ctx, cp.User{Subject: subject, Email: email, Name: subject})
		c.must(err)
		return u
	}
	bia := enter("idp-s|bia", "bia@example.com")
	twin := enter("idp-outro|b", "BIA@example.com")
	alike := enter("idp-s|outro-sub", "leo@example.com")
	enter("idp-outro|leo", "leo@example.com")
	c.sent("bia", true)
	c.sent("caio", true)
	c.sent("sumida", false)
	c.sent("leo", false)
	back := c.sent("volta", true).User.ID
	_, err := s.ChangeDirectoryUser(ctx, "idp-s", back, c.at, func(u *cp.DirectoryUser) error {
		u.Active, u.Restored, u.Profile.DisplayName = false, true, "Vera"
		return nil
	})
	c.must(err)
	v, err := s.ReviewDirectory(ctx, "idp-s", 9)
	c.check("as contas", err == nil && v.Total == 5 && v.Off == 2)
	c.check("cada situação", maps.Equal(v.Pending, map[cp.DirectoryProblem]int{cp.PersonWaiting: 1, cp.PersonLost: 2, cp.PersonRestored: 1, cp.PersonUnmanaged: 1}))
	c.check("em ordem, primeiro quem parece ter conta", slices.Equal(v.Attention, []cp.DirectoryAttention{
		{Problem: cp.PersonLost, Name: "leo@Example.com", Email: "leo@Example.com", UserID: alike.ID}, {Problem: cp.PersonLost, Name: "sumida@Example.com", Email: "sumida@Example.com"},
		{Problem: cp.PersonRestored, Name: "Vera", Email: "volta@Example.com"}, {Problem: cp.PersonUnmanaged, Name: "idp-s|outro-sub", Email: "leo@example.com", UserID: alike.ID},
		{Problem: cp.PersonWaiting, Name: "caio@Example.com", Email: "caio@Example.com"},
	}))
	v, _ = s.ReviewDirectory(ctx, "idp-s", 1)
	c.check("o limite não muda a conta", len(v.Attention) == 4 && v.Pending[cp.PersonLost] == 2)
	list, _, _ := s.FindDirectoryUsers(ctx, "idp-s", cp.DirectoryQuery{Field: cp.DirectoryByAccount, Value: bia.ID, Limit: 1})
	_, err = c.turn(list[0].ID, false, c.at)
	c.must(err)
	v, _ = s.ReviewDirectory(ctx, "idp-s", 9)
	c.check("a outra conta de quem foi desligada", slices.Contains(v.Attention, cp.DirectoryAttention{Problem: cp.PersonOtherAccount, Name: twin.Name, Email: twin.Email, UserID: twin.ID}))
	v, err = s.ReviewDirectory(ctx, cp.SSOProvider, 9)
	c.check("quem nunca ligou o SCIM", err == nil && v.Total == 0 && len(v.Attention) == 0)
}

// Um grupo muda enquanto alguém é posto e tirado do time, entra e muda de acesso: ninguém
// trava, e quem ficou de fora não fica com o time.
func testGroupsAtOnce(t *testing.T, s cp.Store) {
	c := newGroupScene(t, s, 0)
	var ids []string
	var accounts []cp.User
	for i := range 6 {
		u, id := c.person(fmt.Sprint("p", i))
		accounts, ids = append(accounts, u), append(ids, id)
	}
	c.group("scg-1", "Web", ids...)
	c.must(c.rules("scg-1", "Web", link("Web", "scg-1", "web", cp.TeamMember)))
	errs := make(chan error, 1000)
	fine := func(err error) {
		if err != nil && !errors.Is(err, cp.ErrNotFound) {
			errs <- err
		}
	}
	var wg sync.WaitGroup
	for i, u := range accounts {
		wg.Go(func() {
			for n := range 8 {
				_, err := c.ChangeDirectoryGroup(ctx, "idp-s", "scg-1", c.at, func(g *cp.DirectoryGroup) error {
					if n%2 == 0 {
						g.Members = slices.DeleteFunc(g.Members, func(id string) bool { return id == ids[i] })
					} else {
						g.Members = append(g.Members, ids[i])
					}
					return nil
				})
				fine(err)
				fine(s.PutGroupMember(ctx, "web", u.ID, "idp-s", cp.TeamMember))
				fine(s.SetGroupAdmin(ctx, u.ID, "idp-s", n%2 != 0))
				fine(s.RemoveGroupMember(ctx, "web", u.ID, "idp-s"))
			}
		})
		wg.Go(func() {
			for range 8 {
				_, err := s.MeetDirectory(ctx, "idp-s", u.ID, fmt.Sprint("p", i), c.at)
				fine(err)
				fine(s.PutGroupMember(ctx, "web", u.ID, "idp-s", cp.TeamMember))
			}
		})
	}
	wg.Go(func() {
		d, _ := s.Directory(ctx, "idp-s")
		for range 8 {
			fine(s.PutDirectory(ctx, d))
		}
	})
	wg.Wait()
	close(errs)
	for err := range errs {
		c.must(err)
	}
	_, err := c.members("scg-1")
	c.must(err)
	for _, u := range accounts {
		fine(s.RemoveGroupMember(ctx, "web", u.ID, "idp-s"))
		if _, in := c.in("web", u.ID); in {
			t.Error("ficou no time sem estar no grupo")
		}
	}
}
