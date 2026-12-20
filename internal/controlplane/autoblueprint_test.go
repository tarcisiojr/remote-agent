package controlplane_test

import (
	"context"
	"errors"
	"testing"

	cp "remote-agents/internal/controlplane"
)

const autoRepo = "https://gitlab.com/g/api.git"

// roomy é o ambiente de teste com espaço para várias sandboxes por pessoa.
func roomy(t *testing.T) env {
	t.Helper()
	e := setup(t, nil, nil)
	e.svc = cp.NewService(cp.Config{AgentKey: key, MaxPerUser: 20, SandboxImage: "img:dev"}, e.store, e.prov, nil, nil, builtin, quietLog())
	return e
}

func autoSandbox(t *testing.T, e env, user cp.User, repo string) cp.Sandbox {
	t.Helper()
	sb, err := e.svc.CreateSandbox(context.Background(), user, cp.CreateSandboxRequest{Blueprint: cp.AutoBlueprint, RepoURL: repo})
	if err != nil {
		t.Fatal(err)
	}
	return waitState(t, e, sb.ID, cp.StateRunning)
}

func TestAgenteCuidaDoBlueprintDoRepositorio(t *testing.T) {
	e := roomy(t)
	ctx := context.Background()
	first := autoSandbox(t, e, e.ana, autoRepo)
	if first.Blueprint != "linux-claude" {
		t.Fatalf("sem escolha, vale o padrão: %q", first.Blueprint)
	}
	bp, err := e.svc.AgentCreateBlueprint(ctx, first.ID, cp.SaveBlueprintRequest{Name: "API pronta"})
	if err != nil || !bp.Private || bp.Repo != cp.RepoKey(autoRepo) {
		t.Fatalf("criar: %+v %v", bp, err)
	}
	second := autoSandbox(t, e, e.ana, autoRepo)
	if second.Blueprint != bp.ID {
		t.Fatalf("a próxima deveria nascer pronta: %q", second.Blueprint)
	}
	if got := autoSandbox(t, e, e.ana, "https://gitlab.com/g/outro"); got.Blueprint != "linux-claude" {
		t.Fatalf("outro repositório: %q", got.Blueprint)
	}

	// Ninguém mais vê nem usa.
	if got := autoSandbox(t, e, e.bia, autoRepo); got.Blueprint != "linux-claude" {
		t.Fatalf("outra pessoa: %q", got.Blueprint)
	}
	list, _ := e.svc.UserBlueprints(ctx, e.bia)
	for _, b := range list {
		if b.ID == bp.ID {
			t.Fatal("Bia não deveria ver o blueprint da Ana")
		}
	}
	if _, err := e.svc.CreateSandbox(ctx, e.bia, cp.CreateSandboxRequest{Blueprint: bp.ID}); !errors.Is(err, cp.ErrInvalidInput) {
		t.Fatalf("usar o de outra pessoa: %v", err)
	}
	if _, err := e.svc.DuplicateBlueprint(ctx, e.bia, bp.ID); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("duplicar o de outra pessoa: %v", err)
	}
	// Duplicar e salvar à mão são escolhas da pessoa: valem para a equipe.
	if shared, err := e.svc.DuplicateBlueprint(ctx, e.ana, bp.ID); err != nil || shared.Private || shared.Repo != "" {
		t.Fatalf("compartilhar: %+v %v", shared, err)
	}
	if saved, err := e.svc.SaveBlueprint(ctx, e.ana, second.ID, cp.SaveBlueprintRequest{Name: "À mão"}); err != nil || saved.Private {
		t.Fatalf("salvar à mão: %+v %v", saved, err)
	}

	// O agente também pode escolher outro, menos o preparado para outro repositório.
	if _, err := e.svc.AgentUseBlueprint(ctx, second.ID, "linux-claude"); err != nil {
		t.Fatal(err)
	}
	if got, _ := e.store.RepoBlueprint(ctx, e.ana.ID, cp.RepoKey(autoRepo)); got != "linux-claude" {
		t.Fatalf("escolha: %q", got)
	}
	if _, err := e.svc.AgentUseBlueprint(ctx, second.ID, "nao-existe"); !errors.Is(err, cp.ErrInvalidInput) {
		t.Fatalf("inexistente: %v", err)
	}
}

func TestBlueprintsDoRepositorioNaoAcumulam(t *testing.T) {
	e := roomy(t)
	ctx := context.Background()
	semRepo := sandboxRodando(t, e)
	if _, err := e.svc.AgentCreateBlueprint(ctx, semRepo.ID, cp.SaveBlueprintRequest{Name: "x"}); !errors.Is(err, cp.ErrInvalidInput) {
		t.Fatalf("sem repositório: %v", err)
	}
	sb := autoSandbox(t, e, e.ana, autoRepo)
	outro := autoSandbox(t, e, e.ana, "https://gitlab.com/g/outro")
	var last cp.Blueprint
	for range 4 {
		var err error
		if last, err = e.svc.AgentCreateBlueprint(ctx, sb.ID, cp.SaveBlueprintRequest{Name: "API"}); err != nil {
			t.Fatal(err)
		}
	}
	saved, _ := e.store.ListBlueprints(ctx)
	if len(saved) != 2 {
		t.Fatalf("só o atual e o anterior ficam: %+v", saved)
	}
	if _, err := e.svc.AgentUseBlueprint(ctx, outro.ID, last.ID); !errors.Is(err, cp.ErrInvalidInput) {
		t.Fatalf("de outro repositório: %v", err)
	}

	// Todos em uso: recusa em vez de encher o disco.
	for range 2 {
		autoSandbox(t, e, e.ana, autoRepo)
		if _, err := e.svc.AgentCreateBlueprint(ctx, sb.ID, cp.SaveBlueprintRequest{Name: "API"}); err != nil {
			t.Fatal(err)
		}
	}
	_ = e.svc.Delete(ctx, e.ana, outro.ID)
	_ = e.svc.Delete(ctx, e.ana, semRepo.ID)
	e.svc.Wait()
	autoSandbox(t, e, e.ana, autoRepo)
	if _, err := e.svc.AgentCreateBlueprint(ctx, sb.ID, cp.SaveBlueprintRequest{Name: "API"}); !errors.Is(err, cp.ErrConflict) {
		t.Fatalf("limite: %v", err)
	}

	// Apagado pela pessoa, o automático volta ao padrão.
	_ = e.store.SetRepoBlueprint(ctx, e.ana.ID, cp.RepoKey(autoRepo), "snap-apagado")
	_ = e.svc.Delete(ctx, e.ana, sb.ID)
	e.svc.Wait()
	if got := autoSandbox(t, e, e.ana, autoRepo); got.Blueprint != "linux-claude" {
		t.Fatalf("apagado: %q", got.Blueprint)
	}
}

func TestTarefaUsaOPadraoSeOBlueprintDoAgenteNaoSobe(t *testing.T) {
	a := setupAuto(t, fakeAccounts{username: "ana"})
	ctx := context.Background()
	tr, _, err := a.auto.CreateTrigger(ctx, a.ana, cp.CreateTriggerRequest{RepoURL: autoRepo, Blueprint: cp.AutoBlueprint})
	if err != nil {
		t.Fatal(err)
	}
	sb := autoSandbox(t, a.env, a.ana, autoRepo)
	bp, err := a.svc.AgentCreateBlueprint(ctx, sb.ID, cp.SaveBlueprintRequest{Name: "Quebrado"})
	if err != nil {
		t.Fatal(err)
	}
	a.prov.fail["template"] = errors.New("volume corrompido")
	if _, err := a.auto.StartIssueTask(ctx, tr, cp.IssueInput{Project: "g/api", IID: 1, Author: "ana", Title: "x"}); err != nil {
		t.Fatal(err)
	}
	a.auto.Wait()
	task, err := a.store.FindTaskByIssue(ctx, tr.ID, 1)
	if err != nil || task.State != cp.TaskRunning {
		t.Fatalf("a tarefa deveria rodar no padrão: %+v %v", task, err)
	}
	if got, _ := a.store.GetSandbox(ctx, task.SandboxID); got.Blueprint != "linux-claude" {
		t.Fatalf("blueprint: %q", got.Blueprint)
	}
	if got, _ := a.store.RepoBlueprint(ctx, a.ana.ID, cp.RepoKey(autoRepo)); got != bp.ID {
		t.Fatalf("uma falha não apaga a escolha: %q", got)
	}
}
