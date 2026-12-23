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
		{Group: "a", TeamID: "t1", Role: cp.TeamMember}, {Group: "a", TeamID: "t2", Role: cp.TeamMember}, {Group: "a", TeamID: "t3", Role: cp.TeamMember},
	}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Add(ctx, e.Admin, "t3", "ana@x.com", cp.TeamMember); err != nil {
		t.Fatal(err)
	}
	follow := func(want map[string]cp.TeamRole) error {
		ana, _ := e.Store.GetUser(ctx, e.Ana.ID)
		return s.FollowGroups(ctx, ana, cp.SSOProvider, want)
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
	if m, err := s.SetRole(ctx, e.Admin, "t2", e.Ana.ID, cp.TeamMaintainer); err != nil || m.FromGroup {
		t.Errorf("%+v %v", m, err)
	}
	sb := cp.Sandbox{ID: "sbx-t1", OwnerID: e.Ana.ID, TeamID: "t1", Blueprint: "linux-claude", State: cp.StateSuspended}
	if err := e.Store.CreateSandbox(ctx, sb, cp.Quota{}); err != nil {
		t.Fatal(err)
	}
	if err := follow(map[string]cp.TeamRole{"t1": cp.TeamMaintainer}); err != nil {
		t.Fatal(err)
	}
	if got := now(); got != "t1=maintainer t2=maintainer t3=member" || len(gone) != 0 {
		t.Fatalf("papel novo: %s, saiu de %v", got, gone)
	}

	db.Fail("RemoveMember")
	if err := follow(nil); !errors.Is(err, storetest.ErrInjected) {
		t.Errorf("sem banco, o login não pode seguir: %v", err)
	}
	db.Fail("PutGroupMember")
	if err := follow(map[string]cp.TeamRole{"t1": cp.TeamMember}); !errors.Is(err, storetest.ErrInjected) {
		t.Errorf("sem banco: %v", err)
	}
	db.Fail()
	gone, rechecked = nil, 0
	if err := follow(nil); err != nil {
		t.Fatal(err)
	}
	if got := now(); got != "t2=maintainer t3=member" || !slices.Equal(gone, []string{"t1 " + e.Ana.ID}) || rechecked != 1 {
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
