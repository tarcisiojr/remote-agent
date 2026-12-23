package blueprints_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/blueprints"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/provider"
)

func TestSalvarEUsarBlueprint(t *testing.T) {
	e := cptest.Setup(t, nil, nil)
	ctx := context.Background()
	sb := cptest.RunningSandbox(t, e)

	bp, err := e.Blueprints.Save(ctx, e.Ana, sb.ID, blueprints.SaveRequest{Name: " API pronta ", Description: "com deps"})
	if err != nil {
		t.Fatal(err)
	}
	if bp.Name != "API pronta" || bp.Source != cp.BlueprintSnapshot || bp.SessionInit != "claude" || bp.Image != "" || bp.CreatedAt.IsZero() {
		t.Fatalf("blueprint: %+v", bp)
	}
	if want := "snapshot ra-ws-" + sb.ID + " " + blueprints.TemplateVolume(bp.ID); !strings.Contains(strings.Join(e.Prov.Calls, "|"), want) {
		t.Fatalf("faltou %q em %v", want, e.Prov.Calls)
	}

	// O blueprint salvo vale para todos: Bia cria uma sandbox a partir dele.
	dela, err := e.Svc.CreateSandbox(ctx, e.Bia, cp.CreateSandboxRequest{Blueprint: bp.ID})
	if err != nil {
		t.Fatal(err)
	}
	cptest.WaitState(t, e, dela.ID, cp.StateRunning)
	if got := e.Prov.Specs[len(e.Prov.Specs)-1].TemplateVolume; got != bp.TemplateVolume {
		t.Fatalf("template = %q", got)
	}

	if err := e.Blueprints.Delete(ctx, e.Bia, bp.ID); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("Bia não criou o blueprint: %v", err)
	}
	if err := e.Blueprints.Delete(ctx, e.Ana, bp.ID); !errors.Is(err, cp.ErrConflict) {
		t.Fatalf("em uso por uma sandbox: %v", err)
	}
	if err := e.Svc.Delete(ctx, e.Bia, dela.ID); err != nil {
		t.Fatal(err)
	}
	e.Svc.Wait()

	_ = e.Store.CreateTrigger(ctx, cp.Trigger{ID: "trg-1", OwnerID: e.Ana.ID, Blueprint: bp.ID})
	if err := e.Blueprints.Delete(ctx, e.Admin, bp.ID); !errors.Is(err, cp.ErrConflict) {
		t.Fatalf("em uso por um gatilho: %v", err)
	}
	_ = e.Store.DeleteTrigger(ctx, "trg-1")
	e.Prov.Fail["delvol"] = errors.New("ocupado") // só avisa: o registro já saiu
	if err := e.Blueprints.Delete(ctx, e.Admin, bp.ID); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{bp.ID, "linux-claude"} {
		if err := e.Blueprints.Delete(ctx, e.Admin, id); !errors.Is(err, cp.ErrNotFound) {
			t.Fatalf("%s: só blueprints salvos existentes podem ser apagados: %v", id, err)
		}
	}
}

func TestSalvarBlueprintRecusado(t *testing.T) {
	e := cptest.Setup(t, nil, nil)
	ctx := context.Background()
	sb := cptest.RunningSandbox(t, e)
	ok := blueprints.SaveRequest{Name: "x"}

	for _, req := range []blueprints.SaveRequest{{}, {Name: strings.Repeat("é", 61)}, {Name: "x", Description: strings.Repeat("d", 301)}} {
		if _, err := e.Blueprints.Save(ctx, e.Ana, sb.ID, req); !errors.Is(err, cp.ErrInvalidInput) {
			t.Errorf("entrada inválida aceita: %v", err)
		}
	}
	if _, err := e.Blueprints.Save(ctx, e.Bia, sb.ID, ok); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("sandbox de outra pessoa: %v", err)
	}
	e.Prov.Fail["snapshot"] = provider.ErrCredentialsFound
	if _, err := e.Blueprints.Save(ctx, e.Ana, sb.ID, ok); !errors.Is(err, cp.ErrInvalidInput) || !strings.Contains(err.Error(), "credenciais") {
		t.Fatalf("workspace com credenciais: %v", err)
	}
	e.Prov.Fail["snapshot"] = provider.ErrNoSpace
	if _, err := e.Blueprints.Save(ctx, e.Ana, sb.ID, ok); !errors.Is(err, cp.ErrConflict) || !strings.Contains(err.Error(), "não há espaço em disco") {
		t.Fatalf("sem espaço: %v", err)
	}
	e.Prov.Fail["snapshot"] = errors.New("disco cheio")
	if _, err := e.Blueprints.Save(ctx, e.Ana, sb.ID, ok); err == nil || !strings.Contains(err.Error(), "disco cheio") {
		t.Fatalf("falha da cópia: %v", err)
	}
	if err := e.Store.UpdateSandbox(ctx, sb.ID, cp.StateRunning, cp.StateFailed, "", "x"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Blueprints.Save(ctx, e.Ana, sb.ID, ok); !errors.Is(err, cp.ErrConflict) {
		t.Fatalf("sandbox que falhou: %v", err)
	}
	if list, _ := e.Store.ListBlueprints(ctx); len(list) != 0 {
		t.Fatalf("nada deveria ter sido salvo: %+v", list)
	}
}
