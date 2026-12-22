package automation_test

import (
	"context"
	"errors"
	"testing"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/automation"
	"remote-agents/internal/controlplane/cptest"
)

func TestGatilhoDoTime(t *testing.T) {
	ctx := context.Background()
	a := cptest.SetupAuto(t, cptest.Accounts{Username: "ana"})
	a.MaintainersEdit(t, true)
	leo, gil := a.Person(t, "leo", cp.RoleDev), a.Person(t, "gil", cp.RoleDev)
	a.Team(t, "web", map[*cp.User]cp.TeamRole{&a.Ana: cp.TeamMember, &a.Bia: cp.TeamMember, &leo: cp.TeamMaintainer})
	req := automation.CreateTriggerRequest{RepoURL: "https://gitlab.com/grupo/api.git", Blueprint: "linux-claude", TeamID: "web"}
	if _, _, err := a.Auto.CreateTrigger(ctx, gil, req); !errors.Is(err, cp.ErrInvalidInput) {
		t.Errorf("num time alheio: %v", err)
	}
	tr, _, err := a.Auto.CreateTrigger(ctx, a.Ana, req)
	if err != nil || tr.TeamID != "web" {
		t.Fatalf("%+v %v", tr, err)
	}
	for name, c := range map[string]struct {
		user cp.User
		want int
	}{"membro": {a.Bia, 1}, "de fora": {gil, 0}} {
		if list, err := a.Auto.ListTriggers(ctx, c.user); err != nil || len(list) != c.want {
			t.Errorf("%s: %+v %v", name, list, err)
		}
	}

	text, users, warm := "faça assim", []string{"leo"}, 1
	if _, err := a.Auto.UpdateTrigger(ctx, a.Bia, tr.ID, automation.TriggerPatch{Instructions: &text}); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("membro altera: %v", err)
	}
	if got, err := a.Auto.UpdateTrigger(ctx, leo, tr.ID, automation.TriggerPatch{Instructions: &text, Warm: &warm}); err != nil || got.Instructions != text {
		t.Errorf("maintainer altera: %+v %v", got, err)
	}
	// Emprestar a conta da dona é só com ela, mesmo junto de uma mudança permitida.
	if _, err := a.Auto.UpdateTrigger(ctx, leo, tr.ID, automation.TriggerPatch{Instructions: &text, AllowedUsers: &users}); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("maintainer libera a conta da dona: %v", err)
	}
	if _, _, err := a.Auto.WebhookSecret(ctx, leo, tr.ID); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("maintainer lê o segredo: %v", err)
	}

	// As sandboxes do gatilho, inclusive as reservas, são do time dele.
	if err := a.Auto.KeepWarm(ctx); err != nil {
		t.Fatal(err)
	}
	a.Svc.Wait()
	sandboxes, _ := a.Store.ListSandboxes(ctx, cp.Everything)
	if len(sandboxes) != 1 || sandboxes[0].TeamID != "web" || sandboxes[0].OwnerID != a.Ana.ID {
		t.Fatalf("reserva: %+v", sandboxes)
	}
	// Fora do time, a reserva dele não serve mais.
	if err := a.Store.DeleteTeam(ctx, "web"); err != nil {
		t.Fatal(err)
	}
	if tr, _ = a.Store.GetTrigger(ctx, tr.ID); tr.TeamID != "" {
		t.Errorf("sem o time, o gatilho é pessoal: %+v", tr)
	}
	if err := a.Auto.DeleteTrigger(ctx, leo, tr.ID); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("maintainer de um time que acabou: %v", err)
	}
}

func TestAgendamentoDoTime(t *testing.T) {
	ctx := context.Background()
	a := cptest.SetupAuto(t, cptest.Accounts{Username: "ana"})
	a.MaintainersEdit(t, true)
	leo := a.Person(t, "leo", cp.RoleDev)
	a.Team(t, "web", map[*cp.User]cp.TeamRole{&a.Ana: cp.TeamMember, &a.Bia: cp.TeamMember, &leo: cp.TeamMaintainer})
	a.Team(t, "dados", map[*cp.User]cp.TeamRole{&a.Ana: cp.TeamMember, &leo: cp.TeamMaintainer})
	req := cptest.ScheduleRequest()
	req.TeamID = "nao"
	if _, err := a.Auto.CreateSchedule(ctx, a.Ana, req); !errors.Is(err, cp.ErrInvalidInput) {
		t.Errorf("time que não existe: %v", err)
	}
	req.TeamID = "web"
	s, err := a.Auto.CreateSchedule(ctx, a.Ana, req)
	if err != nil || s.TeamID != "web" {
		t.Fatalf("%+v %v", s, err)
	}
	if list, _ := a.Auto.ListSchedules(ctx, a.Bia); len(list) != 1 {
		t.Errorf("membro vê: %+v", list)
	}
	if err := a.Auto.RunSchedule(ctx, a.Bia, s.ID); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("membro executa: %v", err)
	}
	req.Name = "Outro nome"
	if got, err := a.Auto.UpdateSchedule(ctx, leo, s.ID, req); err != nil || got.Name != "Outro nome" || got.OwnerID != a.Ana.ID {
		t.Errorf("maintainer altera: %+v %v", got, err)
	}
	req.TeamID = "dados"
	if _, err := a.Auto.UpdateSchedule(ctx, leo, s.ID, req); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("maintainer troca o time: %v", err)
	}
	if got, err := a.Auto.UpdateSchedule(ctx, a.Ana, s.ID, req); err != nil || got.TeamID != "dados" {
		t.Errorf("a dona troca o time: %+v %v", got, err)
	}
	req.TeamID = "alheio"
	if _, err := a.Auto.UpdateSchedule(ctx, a.Ana, s.ID, req); !errors.Is(err, cp.ErrInvalidInput) {
		t.Errorf("a dona põe num time de que não é: %v", err)
	}
	if err := a.Auto.RunSchedule(ctx, leo, s.ID); err != nil {
		t.Errorf("maintainer executa: %v", err)
	}
	a.Auto.Wait()
	a.Svc.Wait()
	if sandboxes, _ := a.Store.ListSandboxes(ctx, cp.OwnedBy(a.Ana.ID)); len(sandboxes) != 1 || sandboxes[0].TeamID != "dados" {
		t.Errorf("a sandbox é da dona e do time: %+v", sandboxes)
	}
}
