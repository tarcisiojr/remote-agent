package memory_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/memory"
)

func TestNotasDoTime(t *testing.T) {
	ctx := context.Background()
	e := cptest.Setup(t, nil, nil)
	e.MaintainersEdit(t, true)
	leo, gil := e.Person(t, "leo", cp.RoleDev), e.Person(t, "gil", cp.RoleDev)
	e.Team(t, "web", map[*cp.User]cp.TeamRole{&e.Ana: cp.TeamMember, &e.Bia: cp.TeamMember, &leo: cp.TeamMaintainer})
	e.Team(t, "dados", map[*cp.User]cp.TeamRole{&e.Bia: cp.TeamMember})

	save := func(user cp.User, team, title string) cp.Memory {
		t.Helper()
		m, err := e.Memories.Save(ctx, user, memory.SaveRequest{TeamID: team, Title: title, Summary: "s", Content: "c"})
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	ofTeam := save(e.Ana, "web", "Do time")
	save(e.Ana, "", "Só da Ana")
	save(e.Bia, "", "Só da Bia")
	save(e.Bia, "dados", "De outro time")
	if _, err := e.Memories.Save(ctx, gil, memory.SaveRequest{TeamID: "web", Title: "x", Summary: "s", Content: "c"}); !errors.Is(err, cp.ErrInvalidInput) {
		t.Errorf("nota num time alheio: %v", err)
	}

	edit := memory.SaveRequest{ID: ofTeam.ID, Title: "Do time", Summary: "s", Content: "melhor"}
	for name, user := range map[string]cp.User{"membro": e.Bia, "de fora": gil} {
		if _, err := e.Memories.Save(ctx, user, edit); !errors.Is(err, cp.ErrNotFound) {
			t.Errorf("%s editando: %v", name, err)
		}
		if err := e.Memories.Delete(ctx, user, ofTeam.ID); !errors.Is(err, cp.ErrNotFound) {
			t.Errorf("%s apagando: %v", name, err)
		}
	}
	if m, err := e.Memories.Save(ctx, leo, edit); err != nil || m.OwnerID != e.Ana.ID || m.TeamID != "web" || m.Content != "melhor" {
		t.Errorf("maintainer editando: %+v %v", m, err)
	}

	// O agente lê as notas do dono e as do time da sandbox, e nunca as do time grava.
	if err := e.Memories.SetEnabled(ctx, e.Bia, true); err != nil {
		t.Fatal(err)
	}
	for team, want := range map[string][]string{"web": {"Do time", "Só da Bia"}, "": {"Só da Bia"}} {
		sb, err := e.Svc.CreateSandbox(ctx, e.Bia, cp.CreateSandboxRequest{Blueprint: "linux-claude", TeamID: team})
		if err != nil {
			t.Fatal(err)
		}
		cptest.WaitState(t, e, sb.ID, cp.StateRunning)
		view, err := e.Memories.ForAgent(ctx, sb.ID)
		if err != nil || len(view.Notes) != len(want) {
			t.Fatalf("sandbox do time %q: %+v %v", team, view.Notes, err)
		}
		for _, title := range want {
			if notes, _ := view.Find(title); len(notes) != 1 {
				t.Errorf("sandbox do time %q sem a nota %q", team, title)
			}
		}
		if _, err := e.Memories.AgentSave(ctx, sb.ID, true, edit); err == nil {
			t.Errorf("agente alterou a nota do time")
		}
		m, err := e.Memories.AgentSave(ctx, sb.ID, true, note("Aprendido "+team))
		if err != nil || m.TeamID != "" || m.OwnerID != e.Bia.ID {
			t.Errorf("nota do agente é pessoal: %+v %v", m, err)
		}
		if err := e.Memories.Delete(ctx, e.Bia, m.ID); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.Memories.Delete(ctx, leo, ofTeam.ID); err != nil {
		t.Errorf("maintainer apagando: %v", err)
	}
}

// O limite é das notas de cada pessoa: as dos colegas de time não contam.
func TestLimiteDeNotasPorPessoa(t *testing.T) {
	ctx := context.Background()
	e := cptest.Setup(t, nil, nil)
	e.Team(t, "web", map[*cp.User]cp.TeamRole{&e.Ana: cp.TeamMember, &e.Bia: cp.TeamMember})
	for i := range 200 {
		m := cp.Memory{ID: fmt.Sprint("mem-", i), OwnerID: e.Ana.ID, TeamID: "web", Title: fmt.Sprint(i), Summary: "s", Content: "c"}
		if err := e.Store.CreateMemory(ctx, m); err != nil {
			t.Fatal(err)
		}
	}
	req := memory.SaveRequest{TeamID: "web", Title: "mais uma", Summary: "s", Content: "c"}
	if _, err := e.Memories.Save(ctx, e.Ana, req); !errors.Is(err, cp.ErrInvalidInput) {
		t.Errorf("passou do limite: %v", err)
	}
	if _, err := e.Memories.Save(ctx, e.Bia, req); err != nil {
		t.Errorf("a colega, que vê todas: %v", err)
	}
}
