package blueprints_test

import (
	"context"
	"errors"
	"testing"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/blueprints"
	"remote-agents/internal/controlplane/cptest"
)

func TestSalvarSemOWorkspaceNaoPublicaUmVazio(t *testing.T) {
	ctx := context.Background()
	e := cptest.Setup(t, nil, nil)
	sb := cptest.RunningSandbox(t, e)
	if _, err := e.Svc.Suspend(ctx, e.Ana, sb.ID); err != nil {
		t.Fatal(err)
	}
	cptest.WaitState(t, e, sb.ID, cp.StateSuspended)
	e.Prov.Remove(cp.WorkspaceVolume(sb.ID))
	if _, err := e.Blueprints.Save(ctx, e.Ana, sb.ID, blueprints.SaveRequest{Name: "Vazio"}); !errors.Is(err, cp.ErrConflict) {
		t.Errorf("a pessoa precisa saber o motivo: %v", err)
	}
	if list, _ := e.Store.ListBlueprints(ctx); len(list) != 0 {
		t.Errorf("nada deveria ter sido salvo: %+v", list)
	}
}

func TestDuplicarSemOWorkspaceNaoPublicaUmVazio(t *testing.T) {
	ctx := context.Background()
	e := cptest.Setup(t, nil, nil)
	bp, err := e.Blueprints.Save(ctx, e.Ana, cptest.RunningSandbox(t, e).ID, blueprints.SaveRequest{Name: "API"})
	if err != nil {
		t.Fatal(err)
	}
	e.Prov.Remove(bp.TemplateVolume)
	if _, err := e.Blueprints.Duplicate(ctx, e.Ana, bp.ID); !errors.Is(err, cp.ErrConflict) {
		t.Errorf("a pessoa precisa saber o motivo: %v", err)
	}
	if list, _ := e.Store.ListBlueprints(ctx); len(list) != 1 {
		t.Errorf("a cópia não deveria ficar: %+v", list)
	}
}
