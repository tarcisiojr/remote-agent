package controlplane_test

import (
	"context"
	"errors"
	"testing"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/cptest"
)

// Com a regra ligada, o maintainer retoma, mas não põe de volta para rodar a
// conta de quem perdeu o acesso.
func TestRetomarSandboxDeQuemPerdeuOAcesso(t *testing.T) {
	ctx := context.Background()
	e := cptest.Setup(t, nil, nil)
	e.MaintainersEdit(t, true)
	e.Team(t, "web", map[*cp.User]cp.TeamRole{&e.Ana: cp.TeamMember, &e.Bia: cp.TeamMaintainer})
	sb, err := e.Svc.CreateSandbox(ctx, e.Ana, cp.CreateSandboxRequest{Blueprint: "linux-claude", TeamID: "web"})
	if err != nil {
		t.Fatal(err)
	}
	e.Svc.Wait()
	if _, err := e.Svc.Suspend(ctx, e.Bia, sb.ID); err != nil {
		t.Fatal(err)
	}
	e.Svc.Wait()
	if err := e.Store.SetUserAccess(ctx, e.Ana.ID, cp.RoleDev, true); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Svc.Resume(ctx, e.Bia, sb.ID); !errors.Is(err, cp.ErrForbidden) {
		t.Errorf("dona bloqueada: %v", err)
	}
	e.Ana, _ = e.Store.GetUser(ctx, e.Ana.ID)
	if _, err := e.Svc.CreateSandbox(ctx, e.Ana, cp.CreateSandboxRequest{Blueprint: "linux-claude"}); !errors.Is(err, cp.ErrForbidden) {
		t.Errorf("criar com a conta bloqueada: %v", err)
	}
	if err := e.Store.SetUserAccess(ctx, e.Ana.ID, cp.RoleDev, false); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Svc.Resume(ctx, e.Bia, sb.ID); err != nil {
		t.Errorf("com o acesso de volta: %v", err)
	}
	e.Svc.Wait()
}
