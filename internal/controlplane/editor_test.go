package controlplane_test

import (
	"context"
	"errors"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/storetest"
)

// editorRules muda as regras do editor na organização.
func editorRules(t *testing.T, e cptest.Env, on *bool, seconds *int64) {
	t.Helper()
	org, err := e.Store.Organization(context.Background())
	org.Policy.Sandbox.Editor, org.Policy.Sandbox.EditorSeconds = on, seconds
	if err := errors.Join(err, e.Store.SetOrganization(context.Background(), org)); err != nil {
		t.Fatal(err)
	}
}

func TestEditorSoComARegraLigada(t *testing.T) {
	ctx := context.Background()
	e := cptest.Setup(t, nil, nil)
	sb := cptest.RunningSandbox(t, e)
	var off *cp.EditorOffError
	if _, err := e.Svc.CheckEditor(ctx, e.Ana.ID, sb.ID); !errors.As(err, &off) || off.Error() != "a plataforma não deixa abrir as sandboxes no editor" {
		t.Fatalf("vem desligado: %v", err)
	}
	editorRules(t, e, new(true), nil)
	if lasts, err := e.Svc.CheckEditor(ctx, e.Ana.ID, sb.ID); err != nil || lasts.Lasts != 8*time.Hour {
		t.Fatalf("%v %v", lasts, err)
	}
	for name, id := range map[string]string{"outra pessoa": e.Bia.ID, "quem administra": e.Admin.ID, "ninguém": "nao"} {
		if _, err := e.Svc.CheckEditor(ctx, id, sb.ID); !errors.Is(err, cp.ErrNotFound) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := e.Svc.Suspend(ctx, e.Ana, sb.ID); err != nil {
		t.Fatal(err)
	}
	e.Svc.Wait()
	if _, err := e.Svc.CheckEditor(ctx, e.Ana.ID, sb.ID); !errors.Is(err, cp.ErrConflict) {
		t.Errorf("suspensa: %v", err)
	}
	if err := e.Store.SetUserAccess(ctx, e.Ana.ID, cp.RoleDev, true); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Svc.CheckEditor(ctx, e.Ana.ID, sb.ID); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("bloqueada: %v", err)
	}
}

func TestEditorNaSandboxDeUmTime(t *testing.T) {
	ctx := context.Background()
	e := cptest.Setup(t, nil, nil)
	editorRules(t, e, new(true), new(int64(3600)))
	e.Team(t, "web", map[*cp.User]cp.TeamRole{&e.Ana: cp.TeamMember})
	sb := cp.Sandbox{ID: "sbx-do-time", OwnerID: e.Ana.ID, TeamID: "web", Blueprint: "linux-claude", State: cp.StateRunning}
	if err := e.Store.CreateSandbox(ctx, sb, cp.Quota{}); err != nil {
		t.Fatal(err)
	}
	if lasts, err := e.Svc.CheckEditor(ctx, e.Ana.ID, sb.ID); err != nil || lasts != (cp.EditorTerms{TeamID: "web", Lasts: time.Hour}) {
		t.Fatalf("%v %v", lasts, err)
	}
	rules := cp.Unrestricted
	rules.Sandbox.EditorSeconds = new(int64(900))
	if err := e.Store.UpdateTeam(ctx, cp.Team{ID: "web", Name: "web", Policy: rules}); err != nil {
		t.Fatal(err)
	}
	if lasts, err := e.Svc.CheckEditor(ctx, e.Ana.ID, sb.ID); err != nil || lasts.Lasts != 15*time.Minute {
		t.Errorf("o time encurta: %v %v", lasts, err)
	}
	rules.Sandbox.Editor = new(false)
	if err := e.Store.UpdateTeam(ctx, cp.Team{ID: "web", Name: "web", Policy: rules}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Svc.CheckEditor(ctx, e.Ana.ID, sb.ID); !errors.As(err, new(*cp.EditorOffError)) {
		t.Errorf("o time desliga: %v", err)
	}
}

func TestEditorSemOBanco(t *testing.T) {
	a, db := cptest.SetupFaulty(t, nil)
	sb := cptest.RunningSandbox(t, a.Env)
	for _, op := range []string{"GetUser", "GetSandbox", "Organization"} {
		db.Fail(op)
		if _, err := a.Svc.CheckEditor(context.Background(), a.Ana.ID, sb.ID); !errors.Is(err, storetest.ErrInjected) {
			t.Errorf("%s: %v", op, err)
		}
	}
}

func TestPrazoDoEditorTemLimites(t *testing.T) {
	for _, seconds := range []int64{cp.MinEditorSeconds - 1, cp.MaxEditorSeconds + 1} {
		if err := (cp.SandboxRules{EditorSeconds: &seconds}).Check(); !errors.Is(err, cp.ErrInvalidInput) {
			t.Errorf("%d: %v", seconds, err)
		}
	}
	if err := (cp.SandboxRules{EditorSeconds: new(int64(cp.MaxEditorSeconds))}).Check(); err != nil {
		t.Error(err)
	}
	long, short := int64(cp.MaxEditorSeconds), int64(cp.MinEditorSeconds)
	p := cp.EffectiveSandbox(cp.SandboxRules{EditorSeconds: &short}, &cp.SandboxRules{Editor: new(true), EditorSeconds: &long})
	if p.Editor.Value || p.EditorSeconds.Value != short {
		t.Errorf("o time só restringe: %+v", p)
	}
}
