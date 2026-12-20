package controlplane_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/provider"
)

func sandboxRodando(t *testing.T, e env) cp.Sandbox {
	t.Helper()
	sb, err := e.svc.CreateSandbox(context.Background(), e.ana, cp.CreateSandboxRequest{Blueprint: "linux-claude"})
	if err != nil {
		t.Fatal(err)
	}
	return waitState(t, e, sb.ID, cp.StateRunning)
}

func TestSalvarEUsarBlueprint(t *testing.T) {
	e := setup(t, nil, nil)
	ctx := context.Background()
	sb := sandboxRodando(t, e)

	bp, err := e.svc.SaveBlueprint(ctx, e.ana, sb.ID, cp.SaveBlueprintRequest{Name: " API pronta ", Description: "com deps"})
	if err != nil {
		t.Fatal(err)
	}
	if bp.Name != "API pronta" || bp.Source != cp.BlueprintSnapshot || bp.SessionInit != "claude" || bp.Image != "img:dev" || bp.CreatedAt.IsZero() {
		t.Fatalf("blueprint: %+v", bp)
	}
	if want := "snapshot ra-ws-" + sb.ID + " " + cp.TemplateVolume(bp.ID); !strings.Contains(strings.Join(e.prov.calls, "|"), want) {
		t.Fatalf("faltou %q em %v", want, e.prov.calls)
	}

	// O blueprint salvo vale para todos: Bia cria uma sandbox a partir dele.
	dela, err := e.svc.CreateSandbox(ctx, e.bia, cp.CreateSandboxRequest{Blueprint: bp.ID})
	if err != nil {
		t.Fatal(err)
	}
	waitState(t, e, dela.ID, cp.StateRunning)
	if got := e.prov.specs[len(e.prov.specs)-1].TemplateVolume; got != bp.TemplateVolume {
		t.Fatalf("template = %q", got)
	}

	if err := e.svc.DeleteBlueprint(ctx, e.bia, bp.ID); !errors.Is(err, cp.ErrForbidden) {
		t.Fatalf("Bia não criou o blueprint: %v", err)
	}
	if err := e.svc.DeleteBlueprint(ctx, e.ana, bp.ID); !errors.Is(err, cp.ErrConflict) {
		t.Fatalf("em uso por uma sandbox: %v", err)
	}
	if err := e.svc.Delete(ctx, e.bia, dela.ID); err != nil {
		t.Fatal(err)
	}
	e.svc.Wait()

	_ = e.store.CreateTrigger(ctx, cp.Trigger{ID: "trg-1", OwnerID: e.ana.ID, Blueprint: bp.ID})
	if err := e.svc.DeleteBlueprint(ctx, e.admin, bp.ID); !errors.Is(err, cp.ErrConflict) {
		t.Fatalf("em uso por um gatilho: %v", err)
	}
	_ = e.store.DeleteTrigger(ctx, "trg-1")
	e.prov.fail["delvol"] = errors.New("ocupado") // só avisa: o registro já saiu
	if err := e.svc.DeleteBlueprint(ctx, e.admin, bp.ID); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{bp.ID, "linux-claude"} {
		if err := e.svc.DeleteBlueprint(ctx, e.admin, id); !errors.Is(err, cp.ErrNotFound) {
			t.Fatalf("%s: só blueprints salvos existentes podem ser apagados: %v", id, err)
		}
	}
}

func TestSalvarBlueprintRecusado(t *testing.T) {
	e := setup(t, nil, nil)
	ctx := context.Background()
	sb := sandboxRodando(t, e)
	ok := cp.SaveBlueprintRequest{Name: "x"}

	for _, req := range []cp.SaveBlueprintRequest{{}, {Name: strings.Repeat("é", 61)}, {Name: "x", Description: strings.Repeat("d", 301)}} {
		if _, err := e.svc.SaveBlueprint(ctx, e.ana, sb.ID, req); !errors.Is(err, cp.ErrInvalidInput) {
			t.Errorf("entrada inválida aceita: %v", err)
		}
	}
	if _, err := e.svc.SaveBlueprint(ctx, e.bia, sb.ID, ok); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("sandbox de outra pessoa: %v", err)
	}
	e.prov.fail["snapshot"] = provider.ErrCredentialsFound
	if _, err := e.svc.SaveBlueprint(ctx, e.ana, sb.ID, ok); !errors.Is(err, cp.ErrInvalidInput) || !strings.Contains(err.Error(), "credenciais") {
		t.Fatalf("workspace com credenciais: %v", err)
	}
	e.prov.fail["snapshot"] = errors.New("disco cheio")
	if _, err := e.svc.SaveBlueprint(ctx, e.ana, sb.ID, ok); err == nil || !strings.Contains(err.Error(), "disco cheio") {
		t.Fatalf("falha da cópia: %v", err)
	}
	if err := e.store.UpdateSandbox(ctx, sb.ID, cp.StateRunning, cp.StateFailed, "", "x"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.SaveBlueprint(ctx, e.ana, sb.ID, ok); !errors.Is(err, cp.ErrConflict) {
		t.Fatalf("sandbox que falhou: %v", err)
	}
	if list, _ := e.store.ListBlueprints(ctx); len(list) != 0 {
		t.Fatalf("nada deveria ter sido salvo: %+v", list)
	}
}
