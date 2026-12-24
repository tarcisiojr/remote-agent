package teams_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/storetest"
	"remote-agents/internal/controlplane/teams"
)

func TestGruposDaoETiramTimes(t *testing.T) {
	e, db := cptest.SetupFaulty(t, nil)
	s := teams.New(db, e.Svc, cptest.NoAccounts{})
	var gone []string
	s.Leaving = func(_ context.Context, teamID, userID string) func(context.Context) {
		return func(context.Context) { gone = append(gone, teamID+" "+userID) }
	}
	rechecked := 0
	s.AccessChanged = func(context.Context) { rechecked++ }
	for _, id := range []string{"t1", "t2", "t3"} {
		if err := e.Store.CreateTeam(ctx, cp.Team{ID: id, Name: id, Policy: cp.Unrestricted}); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.Store.PutLoginGroups(ctx, cp.LoginGroups{Provider: cp.SSOProvider, Claim: "groups", Links: []cp.GroupLink{
		{Group: "a", TeamID: "t1", Role: cp.TeamMember}, {Group: "b", TeamID: "t1", Role: cp.TeamMaintainer}, {Group: "a", TeamID: "t2", Role: cp.TeamMember}, {Group: "a", TeamID: "t3", Role: cp.TeamMember},
	}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Add(ctx, e.Admin, "t3", "ana@x.com", cp.TeamMember); err != nil {
		t.Fatal(err)
	}
	follow := func(want map[string]cp.TeamRole) error {
		ana, _ := e.Store.GetUser(ctx, e.Ana.ID)
		return s.FollowGroups(ctx, ana, cp.SSOProvider, want, []string{"fica"})
	}
	now := func() string {
		ana, _ := e.Store.GetUser(ctx, e.Ana.ID)
		var out []string
		for _, m := range ana.Teams {
			out = append(out, m.TeamID+"="+string(m.Role))
		}
		return strings.Join(out, " ")
	}
	// t3 foi à mão: o grupo não muda o papel dela lá. Um time apagado no meio não atrapalha.
	if err := follow(map[string]cp.TeamRole{"t1": cp.TeamMember, "t2": cp.TeamMember, "t3": cp.TeamMaintainer, "apagado": cp.TeamMember}); err != nil {
		t.Fatal(err)
	}
	if got := now(); got != "t1=member t2=member t3=member" {
		t.Fatalf("entrou em %s", got)
	}
	if err := s.Remove(ctx, e.Admin, "t1", e.Ana.ID); !errors.Is(err, cp.ErrConflict) {
		t.Errorf("tirar à mão quem veio do grupo: %v", err)
	}
	if _, err := s.SetRole(ctx, e.Admin, "t1", e.Ana.ID, cp.TeamMaintainer); !errors.Is(err, cp.ErrConflict) {
		t.Errorf("mudar à mão quem veio do grupo: %v", err)
	}

	// Na dúvida, ninguém sai sozinho, mas quem administra pode tirar.
	if err := e.Store.UnsureGroups(ctx, e.Ana.ID, cp.SSOProvider); err != nil {
		t.Fatal(err)
	}
	if m, err := s.SetRole(ctx, e.Admin, "t2", e.Ana.ID, cp.TeamMaintainer); err != nil || !m.FromGroup {
		t.Errorf("%+v %v", m, err)
	}
	sb := cp.Sandbox{ID: "sbx-t1", OwnerID: e.Ana.ID, TeamID: "t1", Blueprint: "linux-claude", State: cp.StateSuspended}
	if err := e.Store.CreateSandbox(ctx, sb, cp.Quota{}); err != nil {
		t.Fatal(err)
	}
	if err := follow(map[string]cp.TeamRole{"t1": cp.TeamMaintainer, "t2": cp.TeamMember}); err != nil {
		t.Fatal(err)
	}
	if got := now(); got != "t1=maintainer t2=member t3=member" || len(gone) != 0 {
		t.Fatalf("papel novo: %s, saiu de %v", got, gone)
	}

	db.Fail("RemoveGroupMember")
	if err := follow(nil); !errors.Is(err, storetest.ErrInjected) {
		t.Errorf("sem banco, o login não pode seguir: %v", err)
	}
	db.Fail("PutGroupMember")
	if err := follow(map[string]cp.TeamRole{"t1": cp.TeamMember}); !errors.Is(err, storetest.ErrInjected) {
		t.Errorf("sem banco: %v", err)
	}
	db.Fail()
	gone, rechecked = nil, 0
	if err := follow(map[string]cp.TeamRole{"t2": cp.TeamMember}); err != nil {
		t.Fatal(err)
	}
	if got := now(); got != "t2=member t3=member" || !slices.Equal(gone, []string{"t1 " + e.Ana.ID}) || rechecked != 1 {
		t.Fatalf("ficou em %s, saiu de %v, conferiu %d vezes", got, gone, rechecked)
	}
	if sb, _ := e.Store.GetSandbox(ctx, "sbx-t1"); sb.TeamID != "" || sb.OwnerID != e.Ana.ID {
		t.Errorf("a sandbox volta a ser só dela: %+v", sb)
	}
	log := audited(t, e.Env)
	for _, want := range []string{
		"Plataforma team.member_add (ana@x.com, member, pelo grupo do provedor de login)",
		"Plataforma team.member_role (ana@x.com, maintainer, pelo grupo do provedor de login)",
		"Plataforma team.member_remove (ana@x.com, pelo grupo do provedor de login)",
	} {
		if !strings.Contains(log, want) {
			t.Errorf("falta %q em\n%s", want, log)
		}
	}
}

// gone é o banco de quem derruba a conexão assim que sai do time: dali em diante, nada
// que dependa dela grava.
type gone struct {
	*storetest.Faulty
	cancel context.CancelFunc
}

func (g gone) RemoveGroupMember(ctx context.Context, teamID, userID, provider string) error {
	defer g.cancel()
	return g.Faulty.RemoveGroupMember(ctx, teamID, userID, provider)
}

func (g gone) RemoveMember(ctx context.Context, teamID, userID string) error {
	defer g.cancel()
	return g.Faulty.RemoveMember(ctx, teamID, userID)
}

func (g gone) PutGroupMember(ctx context.Context, teamID, userID, provider string, role cp.TeamRole) error {
	defer g.cancel()
	return g.Faulty.PutGroupMember(ctx, teamID, userID, provider, role)
}

// auditor não grava para quem já desistiu, como o banco de verdade.
type auditor struct {
	teams.Sandboxes
	seen []string
}

func (a *auditor) Audit(ctx context.Context, _ cp.User, action, _, _ string) {
	if ctx.Err() == nil {
		a.seen = append(a.seen, action)
	}
}

func TestASaidaTerminaSemQuemPediu(t *testing.T) {
	e, db := cptest.SetupFaulty(t, nil)
	link := cp.GroupLink{Group: "a", TeamID: "t1", Role: cp.TeamMember}
	for name, leave := range map[string]func(*teams.Service, context.Context, cp.User) error{
		"pelo grupo": func(s *teams.Service, ctx context.Context, ana cp.User) error {
			return s.FollowGroups(ctx, ana, cp.SSOProvider, nil, nil)
		},
		"à mão": func(s *teams.Service, ctx context.Context, ana cp.User) error {
			return s.Remove(ctx, e.Admin, "t1", ana.ID)
		},
	} {
		if err := errors.Join(e.Store.CreateTeam(ctx, cp.Team{ID: "t1", Name: "t1", Policy: cp.Unrestricted}),
			e.Store.PutLoginGroups(ctx, cp.LoginGroups{Provider: cp.SSOProvider, Claim: "groups", Links: []cp.GroupLink{link}}),
			e.Store.PutGroupMember(ctx, "t1", e.Ana.ID, cp.SSOProvider, cp.TeamMember), e.Store.UnsureGroups(ctx, e.Ana.ID, cp.SSOProvider)); err != nil {
			t.Fatal(err)
		}
		ana, _ := e.Store.GetUser(ctx, e.Ana.ID)
		request, cancel := context.WithCancel(ctx)
		log := &auditor{Sandboxes: e.Svc}
		if err := leave(teams.New(gone{db, cancel}, log, cptest.NoAccounts{}), request, ana); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(log.seen, []string{"team.member_remove"}) {
			t.Errorf("%s: a auditoria se perdeu: %v", name, log.seen)
		}
		if err := e.Store.DeleteTeam(ctx, "t1"); err != nil {
			t.Fatal(err)
		}
	}
}

func TestAEntradaVaiParaAAuditoriaSemQuemPediu(t *testing.T) {
	e, db := cptest.SetupFaulty(t, nil)
	link := cp.GroupLink{Group: "a", TeamID: "t1", Role: cp.TeamMember}
	if err := errors.Join(e.Store.CreateTeam(ctx, cp.Team{ID: "t1", Name: "t1", Policy: cp.Unrestricted}),
		e.Store.PutLoginGroups(ctx, cp.LoginGroups{Provider: cp.SSOProvider, Claim: "groups", Links: []cp.GroupLink{link}})); err != nil {
		t.Fatal(err)
	}
	request, cancel := context.WithCancel(ctx)
	log := &auditor{Sandboxes: e.Svc}
	err := teams.New(gone{db, cancel}, log, cptest.NoAccounts{}).FollowGroups(request, e.Ana, cp.SSOProvider, map[string]cp.TeamRole{"t1": cp.TeamMember}, nil)
	if err != nil || !slices.Equal(log.seen, []string{"team.member_add"}) {
		t.Errorf("a auditoria se perdeu: %v, %v", log.seen, err)
	}
}
