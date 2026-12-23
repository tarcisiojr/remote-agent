package controlplane_test

import (
	"context"
	"errors"
	"testing"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/blueprints"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/protocol"
)

// Quem não abre o terminal vê que a sandbox existe, sem o conteúdo das sessões.
func TestSandboxDoTimeSemConteudoParaOsOutros(t *testing.T) {
	ctx := context.Background()
	live := cptest.Live{}
	e := cptest.Setup(t, &live, nil)
	gil := e.Person(t, "gil", cp.RoleDev)
	e.Team(t, "web", map[*cp.User]cp.TeamRole{&e.Ana: cp.TeamMember, &e.Bia: cp.TeamMember})
	sb, err := e.Svc.CreateSandbox(ctx, e.Ana, cp.CreateSandboxRequest{Blueprint: "linux-claude", TeamID: "web"})
	if err != nil || sb.TeamID != "web" {
		t.Fatalf("%+v %v", sb, err)
	}
	cptest.WaitState(t, e, sb.ID, cp.StateRunning)
	live.Connected = []cp.LiveSandbox{{ID: sb.ID, Ports: []int{3000}, Sessions: []protocol.SessionInfo{{
		Name: "s1", Title: "segredo", Preview: []string{"TOKEN=abc"}, Attached: 1, Alert: &protocol.SessionAlert{Kind: protocol.AlertQuestion, Text: "segredo"},
	}}}}

	mine, _ := e.Svc.View(ctx, e.Ana, sb.ID)
	if len(mine.Ports) != 1 || mine.Sessions[0].Title != "segredo" || len(mine.Can) != 15 {
		t.Errorf("a dona vê tudo: %+v", mine)
	}
	for name, user := range map[string]cp.User{"membro": e.Bia, "admin": e.Admin} {
		list, err := e.Svc.List(ctx, user)
		if err != nil || len(list) != 1 {
			t.Fatalf("%s: %+v %v", name, list, err)
		}
		v := list[0]
		s := v.Sessions[0]
		if s.Name != "s1" || s.Attached != 1 || s.Title != "" || len(s.Preview) != 0 || s.Alert != nil || len(v.Ports) != 0 {
			t.Errorf("%s viu conteúdo das sessões: %+v", name, v)
		}
	}
	if list, _ := e.Svc.List(ctx, gil); len(list) != 0 {
		t.Errorf("de fora: %+v", list)
	}
}

func TestPorSandboxNumTimeAlheio(t *testing.T) {
	ctx := context.Background()
	e := cptest.Setup(t, nil, nil)
	e.Team(t, "web", map[*cp.User]cp.TeamRole{&e.Ana: cp.TeamMember})
	var refused []string
	for _, team := range []string{"web", "nao-existe"} {
		_, err := e.Svc.CreateSandbox(ctx, e.Bia, cp.CreateSandboxRequest{Blueprint: "linux-claude", TeamID: team})
		if !errors.Is(err, cp.ErrInvalidInput) {
			t.Fatalf("%s: %v", team, err)
		}
		refused = append(refused, err.Error())
	}
	if refused[0] != refused[1] {
		t.Errorf("a recusa conta que o time existe: %v", refused)
	}
}

// Quem vira auditor para de operar agentes, mas ainda encerra o que deixou.
func TestAuditorNaoOpera(t *testing.T) {
	ctx := context.Background()
	e := cptest.Setup(t, nil, nil)
	sb := cptest.RunningSandbox(t, e)
	if err := e.Store.SetUserAccess(ctx, e.Ana.ID, cp.RoleAuditor, false); err != nil {
		t.Fatal(err)
	}
	e.Ana, _ = e.Store.GetUser(ctx, e.Ana.ID)
	if _, err := e.Svc.CreateSandbox(ctx, e.Ana, cp.CreateSandboxRequest{Blueprint: "linux-claude"}); !errors.Is(err, cp.ErrForbidden) {
		t.Errorf("criar: %v", err)
	}
	if _, err := e.Svc.Get(ctx, e.Ana, cp.OpenSandbox, sb.ID); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("abrir o terminal: %v", err)
	}
	if _, _, err := e.Svc.AgentSandbox(ctx, sb.ID); !errors.Is(err, cp.ErrForbidden) {
		t.Errorf("as ferramentas do agente dela: %v", err)
	}
	if err := e.Svc.Delete(ctx, e.Ana, sb.ID); err != nil {
		t.Errorf("apagar o que era dela: %v", err)
	}
}

// O cookie do preview traz só o id: papel e bloqueio valem os de agora.
func TestAcessoSoComOID(t *testing.T) {
	ctx := context.Background()
	e := cptest.Setup(t, nil, nil)
	sb := cptest.RunningSandbox(t, e)
	if _, err := e.Svc.GetAs(ctx, e.Ana.ID, cp.PreviewSandbox, sb.ID); err != nil {
		t.Errorf("dona: %v", err)
	}
	if err := e.Store.SetUserAccess(ctx, e.Ana.ID, cp.RoleDev, true); err != nil {
		t.Fatal(err)
	}
	for name, id := range map[string]string{"bloqueada": e.Ana.ID, "administrador": e.Admin.ID, "ninguém": "nao"} {
		if _, err := e.Svc.GetAs(ctx, id, cp.PreviewSandbox, sb.ID); !errors.Is(err, cp.ErrNotFound) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestBlueprintDoTime(t *testing.T) {
	ctx := context.Background()
	e := cptest.Setup(t, nil, nil)
	leo, gil := e.Person(t, "leo", cp.RoleDev), e.Person(t, "gil", cp.RoleDev)
	e.Team(t, "web", map[*cp.User]cp.TeamRole{&e.Ana: cp.TeamMember, &e.Bia: cp.TeamMember, &leo: cp.TeamMaintainer})
	sb := cptest.RunningSandbox(t, e)
	if _, err := e.Blueprints.Save(ctx, e.Ana, sb.ID, blueprints.SaveRequest{Name: "x", TeamID: "nao"}); !errors.Is(err, cp.ErrInvalidInput) {
		t.Errorf("time que não existe: %v", err)
	}
	bp, err := e.Blueprints.Save(ctx, e.Ana, sb.ID, blueprints.SaveRequest{Name: "Da web", TeamID: "web"})
	if err != nil || bp.TeamID != "web" || !bp.Private {
		t.Fatalf("%+v %v", bp, err)
	}
	if _, err := e.Blueprints.UserBlueprint(ctx, gil, bp.ID); !errors.Is(err, cp.ErrInvalidInput) {
		t.Errorf("de fora vê: %v", err)
	}
	if err := e.Blueprints.Delete(ctx, e.Bia, bp.ID); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("membro apaga: %v", err)
	}
	// A cópia de um membro não leva o workspace do time para fora dele.
	dup, err := e.Blueprints.Duplicate(ctx, e.Bia, bp.ID)
	if err != nil || dup.TeamID != "web" || !dup.Private || dup.CreatedBy != e.Bia.ID {
		t.Fatalf("duplicar: %+v %v", dup, err)
	}
	if _, err := e.Blueprints.UserBlueprint(ctx, gil, dup.ID); !errors.Is(err, cp.ErrInvalidInput) {
		t.Errorf("de fora vê a cópia: %v", err)
	}
	if err := e.Blueprints.Delete(ctx, leo, bp.ID); err != nil {
		t.Errorf("maintainer apaga: %v", err)
	}
}
