package controlplane_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/cptest"
)

// allowDocker muda a regra da organização.
func allowDocker(t *testing.T, e cptest.Env, on bool) {
	t.Helper()
	org, err := e.Store.Organization(context.Background())
	org.Policy.Sandbox.Docker = &on
	if err := errors.Join(err, e.Store.SetOrganization(context.Background(), org)); err != nil {
		t.Fatal(err)
	}
}

func TestDockerSoOndeARegraDeixa(t *testing.T) {
	ctx := context.Background()
	e := cptest.Setup(t, nil, nil)
	if err := e.Store.CreateBlueprint(ctx, cp.Blueprint{ID: "stack", Name: "Stack", SessionInit: "claude", Docker: true, Source: cp.BlueprintSnapshot}); err != nil {
		t.Fatal(err)
	}
	with, err := e.Svc.CreateSandbox(ctx, e.Ana, cp.CreateSandboxRequest{Blueprint: "stack"})
	if err != nil {
		t.Fatal(err)
	}
	e.Svc.Wait()
	plain := cptest.RunningSandbox(t, e)
	allowDocker(t, e, false)

	refused := func(what string, err error) {
		t.Helper()
		if !errors.Is(err, cp.ErrInvalidInput) || !strings.Contains(err.Error(), "a organização não deixa criar sandboxes com Docker") {
			t.Errorf("%s: %v", what, err)
		}
	}
	_, err = e.Svc.CreateSandbox(ctx, e.Ana, cp.CreateSandboxRequest{Blueprint: "stack"})
	refused("criar", err)
	_, err = e.Svc.MoveSandbox(ctx, e.Ana, plain.ID, "stack", false, nil)
	refused("trocar", err)

	// A que já existe continua com o Docker dela, também ao retomar.
	if _, err := e.Svc.Suspend(ctx, e.Ana, with.ID); err != nil {
		t.Fatal(err)
	}
	e.Svc.Wait()
	if _, err := e.Svc.Resume(ctx, e.Ana, with.ID); err != nil {
		t.Fatal(err)
	}
	e.Svc.Wait()
	if sb, err := e.Store.GetSandbox(ctx, with.ID); err != nil || sb.State != cp.StateRunning || !e.Prov.Size.Docker {
		t.Errorf("a que já existe: %+v %v", sb, err)
	}
	if err := e.Svc.Delete(ctx, e.Ana, plain.ID); err != nil {
		t.Fatal(err)
	}
	e.Svc.Wait()

	// A que falhou antes de existir é criada do zero: vale a regra de agora.
	allowDocker(t, e, true)
	e.Prov.Fail["create"] = errors.New("sem espaço")
	failed, err := e.Svc.CreateSandbox(ctx, e.Ana, cp.CreateSandboxRequest{Blueprint: "stack"})
	if err != nil {
		t.Fatal(err)
	}
	e.Svc.Wait()
	delete(e.Prov.Fail, "create")
	allowDocker(t, e, false)
	specs := len(e.Prov.Specs)
	if _, err := e.Svc.Resume(ctx, e.Ana, failed.ID); err != nil {
		t.Fatal(err)
	}
	e.Svc.Wait()
	if sb, _ := e.Store.GetSandbox(ctx, failed.ID); sb.State != cp.StateFailed || !strings.Contains(sb.LastError, "não deixa criar sandboxes com Docker") || len(e.Prov.Specs) != specs {
		t.Errorf("a que falhou: %+v", sb)
	}
}

func TestInstrucoesDoPreviewSoOndeEleAbre(t *testing.T) {
	s := cp.NewService(cp.Config{Preview: true}, nil, nil, nil, nil, nil, cptest.QuietLog())
	on, off := cp.EffectiveSandbox(cp.SandboxRules{}, nil), cp.EffectiveSandbox(cp.SandboxRules{Preview: new(false)}, nil)
	if text := s.AgentContext(cp.Blueprint{}, cp.Resources{}, on); !strings.Contains(text, "list_preview_urls") {
		t.Errorf("ligado: %s", text)
	}
	if text := s.AgentContext(cp.Blueprint{}, cp.Resources{}, off); strings.Contains(text, "list_preview_urls") {
		t.Errorf("desligado: %s", text)
	}
}
