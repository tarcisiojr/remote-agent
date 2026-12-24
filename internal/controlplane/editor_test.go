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

// A rede da pessoa cai por um minuto, e a sandbox não é suspensa no meio do trabalho dela.
func TestEditorQueFechouRecomecaAConta(t *testing.T) {
	ctx := context.Background()
	live := &cptest.Live{}
	e := cptest.Setup(t, live, nil)
	c := &clock{at: time.Now()}
	e.Svc.UseClock(c.now)
	sb := cptest.RunningSandbox(t, e)
	editorRules(t, e, new(true), nil)
	setLimits(t, e, func(l *cp.Limits) { l.IdleSuspend = 3600 })
	c.add(3 * time.Hour)
	closed := c.now()
	live.Connected = []cp.LiveSandbox{{ID: sb.ID, EditorSeenAt: &closed}}
	c.add(time.Minute)
	if n, err := e.Svc.SuspendIdle(ctx); n != 0 || err != nil {
		t.Fatalf("fechou há um minuto: %d %v", n, err)
	}
	if v, err := e.Svc.View(ctx, e.Ana, sb.ID); err != nil || v.Lifecycle.SuspendAt == nil || !v.Lifecycle.SuspendAt.Equal(closed.Add(time.Hour)) {
		t.Errorf("a tela diz quando: %+v %v", v.Lifecycle, err)
	}
	c.add(time.Hour)
	future := c.now().Add(48 * time.Hour)
	live.Connected[0].EditorSeenAt = &future
	if v, _ := e.Svc.View(ctx, e.Ana, sb.ID); v.Lifecycle.SuspendAt == nil || !v.Lifecycle.SuspendAt.Equal(c.now().Add(time.Hour)) {
		t.Errorf("um relógio adiantado não a segura: %+v", v.Lifecycle)
	}
	live.Connected[0].EditorSeenAt = &closed
	if n, err := e.Svc.SuspendIdle(ctx); n != 1 || err != nil {
		t.Errorf("uma hora depois: %d %v", n, err)
	}
}

// Com a regra desligada, o Relay que reinicia não adia a suspensão de ninguém.
func TestSemARegraOEditorNaoAdiaASuspensao(t *testing.T) {
	live := &cptest.Live{}
	e := cptest.Setup(t, live, nil)
	c := &clock{at: time.Now()}
	e.Svc.UseClock(c.now)
	sb := cptest.RunningSandbox(t, e)
	setLimits(t, e, func(l *cp.Limits) { l.IdleSuspend = 3600 })
	c.add(3 * time.Hour)
	live.Connected = []cp.LiveSandbox{{ID: sb.ID, EditorSeenAt: new(c.now())}}
	if n, err := e.Svc.SuspendIdle(context.Background()); n != 1 || err != nil {
		t.Errorf("%d %v", n, err)
	}
}
