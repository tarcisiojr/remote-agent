package automation_test

import (
	"context"
	"testing"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/cptest"
)

// refreshed anota as sandboxes avisadas de que as variáveis mudaram.
type refreshed struct {
	cp.EnvCommands
	got []string
}

func (r *refreshed) RefreshEnv(_ context.Context, sandboxID string) error {
	r.got = append(r.got, sandboxID)
	return nil
}

// A sandbox que muda de time com o agendamento troca as variáveis de um pelas do outro.
func TestSandboxQueMudaDeTimeTrocaAsVariaveis(t *testing.T) {
	ctx := context.Background()
	a, _ := cptest.SetupFaulty(t, cptest.Secrets{Scoped: map[string]string{"var-web": "do-web", "var-api": "do-api"}})
	for _, team := range []string{"web", "api"} {
		a.Team(t, team, map[*cp.User]cp.TeamRole{&a.Ana: cp.TeamMember})
		if _, _, err := a.Store.PutVariable(ctx, cp.Variable{ID: "var-" + team, TeamID: team, Name: "TOKEN"}, 1); err != nil {
			t.Fatal(err)
		}
		if _, err := a.Store.ConfirmVariable(ctx, "var-"+team, a.Admin.ID); err != nil {
			t.Fatal(err)
		}
	}
	req := cptest.ScheduleRequest()
	req.TeamID = "web"
	s, err := a.Auto.CreateSchedule(ctx, a.Ana, req)
	if err == nil {
		err = a.Auto.RunSchedule(ctx, a.Ana, s.ID)
	}
	if err != nil {
		t.Fatal(err)
	}
	a.Auto.Wait()
	a.Svc.Wait()
	mine, _ := a.Store.ListSandboxes(ctx, cp.OwnedBy(a.Ana.ID))
	if len(mine) != 1 {
		t.Fatalf("uma sandbox: %+v", mine)
	}
	relay := &refreshed{}
	a.Svc.UseEnv(relay)
	for _, c := range []struct{ team, want string }{{"web", "do-web"}, {"api", "do-api"}, {"", ""}} {
		relay.got, req.TeamID = nil, c.team
		if _, err := a.Auto.UpdateSchedule(ctx, a.Ana, s.ID, req); err != nil {
			t.Fatal(err)
		}
		a.Svc.Wait()
		got, err := a.Svc.StartingVariables(ctx, mine[0].ID)
		if err != nil || got.Values["TOKEN"] != c.want {
			t.Errorf("no time %q: %q %v", c.team, got.Values["TOKEN"], err)
		}
		if moved := c.team != "web"; moved != (len(relay.got) == 1) {
			t.Errorf("no time %q, a sandbox avisada: %v", c.team, relay.got)
		}
	}
}
