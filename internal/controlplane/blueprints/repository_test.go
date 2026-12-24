package blueprints_test

import (
	"context"
	"errors"
	"testing"

	"remote-agents/internal/agenttoken"
	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/blueprints"
	"remote-agents/internal/controlplane/cptest"
)

const autoRepo = "https://gitlab.com/g/api.git"

// roomy é o ambiente de teste com espaço para várias sandboxes por pessoa.
func roomy(t *testing.T) cptest.Env {
	t.Helper()
	e := cptest.Setup(t, nil, nil)
	e.Build(cp.Config{AgentKeys: agenttoken.Keys{Current: cptest.Key}, MaxPerUser: 20, SandboxImage: "img:dev"}, e.Store, e.Prov, nil, nil)
	return e
}

func TestAgenteCuidaDoBlueprintDoRepositorio(t *testing.T) {
	e := roomy(t)
	ctx := context.Background()
	first := cptest.RunningSandboxOn(t, e, e.Ana, autoRepo)
	if first.Blueprint != "linux-claude" {
		t.Fatalf("sem escolha, vale o padrão: %q", first.Blueprint)
	}
	bp, err := e.Blueprints.AgentCreate(ctx, first.ID, blueprints.SaveRequest{Name: "API pronta"})
	if err != nil || !bp.Private || bp.Repo != cp.RepoKey(autoRepo) {
		t.Fatalf("criar: %+v %v", bp, err)
	}
	second := cptest.RunningSandboxOn(t, e, e.Ana, autoRepo)
	if second.Blueprint != bp.ID {
		t.Fatalf("a próxima deveria nascer pronta: %q", second.Blueprint)
	}
	if got := cptest.RunningSandboxOn(t, e, e.Ana, "https://gitlab.com/g/outro"); got.Blueprint != "linux-claude" {
		t.Fatalf("outro repositório: %q", got.Blueprint)
	}

	// Ninguém mais vê nem usa.
	if got := cptest.RunningSandboxOn(t, e, e.Bia, autoRepo); got.Blueprint != "linux-claude" {
		t.Fatalf("outra pessoa: %q", got.Blueprint)
	}
	list, _ := e.Blueprints.ForUser(ctx, e.Bia)
	for _, b := range list {
		if b.ID == bp.ID {
			t.Fatal("Bia não deveria ver o blueprint da Ana")
		}
	}
	if _, err := e.Svc.CreateSandbox(ctx, e.Bia, cp.CreateSandboxRequest{Blueprint: bp.ID}); !errors.Is(err, cp.ErrInvalidInput) {
		t.Fatalf("usar o de outra pessoa: %v", err)
	}
	if _, err := e.Blueprints.Duplicate(ctx, e.Bia, bp.ID); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("duplicar o de outra pessoa: %v", err)
	}
	// Duplicar e salvar à mão são escolhas da pessoa: valem para a equipe.
	if shared, err := e.Blueprints.Duplicate(ctx, e.Ana, bp.ID); err != nil || shared.Private || shared.Repo != "" {
		t.Fatalf("compartilhar: %+v %v", shared, err)
	}
	if saved, err := e.Blueprints.Save(ctx, e.Ana, second.ID, blueprints.SaveRequest{Name: "À mão"}); err != nil || saved.Private {
		t.Fatalf("salvar à mão: %+v %v", saved, err)
	}

	// O agente também pode escolher outro, menos o preparado para outro repositório.
	if _, err := e.Blueprints.AgentUse(ctx, second.ID, "linux-claude"); err != nil {
		t.Fatal(err)
	}
	if got, _ := e.Store.RepoBlueprint(ctx, e.Ana.ID, cp.RepoKey(autoRepo)); got != "linux-claude" {
		t.Fatalf("escolha: %q", got)
	}
	if _, err := e.Blueprints.AgentUse(ctx, second.ID, "nao-existe"); !errors.Is(err, cp.ErrInvalidInput) {
		t.Fatalf("inexistente: %v", err)
	}
}

func TestBlueprintsDoRepositorioNaoAcumulam(t *testing.T) {
	e := roomy(t)
	ctx := context.Background()
	semRepo := cptest.RunningSandbox(t, e)
	if _, err := e.Blueprints.AgentCreate(ctx, semRepo.ID, blueprints.SaveRequest{Name: "x"}); !errors.Is(err, cp.ErrInvalidInput) {
		t.Fatalf("sem repositório: %v", err)
	}
	sb := cptest.RunningSandboxOn(t, e, e.Ana, autoRepo)
	outro := cptest.RunningSandboxOn(t, e, e.Ana, "https://gitlab.com/g/outro")
	var last cp.Blueprint
	for range 4 {
		var err error
		if last, err = e.Blueprints.AgentCreate(ctx, sb.ID, blueprints.SaveRequest{Name: "API"}); err != nil {
			t.Fatal(err)
		}
	}
	saved, _ := e.Store.ListBlueprints(ctx)
	if len(saved) != 2 {
		t.Fatalf("só o atual e o anterior ficam: %+v", saved)
	}
	if _, err := e.Blueprints.AgentUse(ctx, outro.ID, last.ID); !errors.Is(err, cp.ErrInvalidInput) {
		t.Fatalf("de outro repositório: %v", err)
	}

	// Todos em uso: recusa em vez de encher o disco.
	for range 2 {
		cptest.RunningSandboxOn(t, e, e.Ana, autoRepo)
		if _, err := e.Blueprints.AgentCreate(ctx, sb.ID, blueprints.SaveRequest{Name: "API"}); err != nil {
			t.Fatal(err)
		}
	}
	_ = e.Svc.Delete(ctx, e.Ana, outro.ID)
	_ = e.Svc.Delete(ctx, e.Ana, semRepo.ID)
	e.Svc.Wait()
	cptest.RunningSandboxOn(t, e, e.Ana, autoRepo)
	if _, err := e.Blueprints.AgentCreate(ctx, sb.ID, blueprints.SaveRequest{Name: "API"}); !errors.Is(err, cp.ErrConflict) {
		t.Fatalf("limite: %v", err)
	}

	// Apagado pela pessoa, o automático volta ao padrão.
	_ = e.Store.SetRepoBlueprint(ctx, e.Ana.ID, cp.RepoKey(autoRepo), "snap-apagado")
	_ = e.Svc.Delete(ctx, e.Ana, sb.ID)
	e.Svc.Wait()
	if got := cptest.RunningSandboxOn(t, e, e.Ana, autoRepo); got.Blueprint != "linux-claude" {
		t.Fatalf("apagado: %q", got.Blueprint)
	}
}

// Duplicar leva para a equipe o workspace que era só da pessoa: com o
// repositório retirado depois da cópia, é recusado antes de copiar.
func TestDuplicarPassaPelaLista(t *testing.T) {
	e := roomy(t)
	ctx := context.Background()
	e.Team(t, "web", map[*cp.User]cp.TeamRole{&e.Ana: cp.TeamMaintainer})
	personal, err := e.Blueprints.AgentCreate(ctx, cptest.RunningSandboxOn(t, e, e.Ana, autoRepo).ID, blueprints.SaveRequest{Name: "API pronta"})
	if err != nil {
		t.Fatal(err)
	}
	ofTeam := personal
	ofTeam.ID, ofTeam.OriginTeam = "bp-do-time", "web"
	if err := e.Store.CreateBlueprint(ctx, ofTeam); err != nil {
		t.Fatal(err)
	}
	check := func(when string, id string, refused bool) {
		t.Helper()
		before, _ := e.Store.ListBlueprints(ctx)
		_, err := e.Blueprints.Duplicate(ctx, e.Ana, id)
		after, _ := e.Store.ListBlueprints(ctx)
		if cp.RepoDenied(err) != refused || !refused && err != nil || refused && len(after) != len(before) {
			t.Errorf("%s: %v (%d blueprints, eram %d)", when, err, len(after), len(before))
		}
	}
	if err := cptest.SetTeamRepos(ctx, e.Store, "web", cp.RepoRule{}); err != nil {
		t.Fatal(err)
	}
	check("o time de destino recusa", ofTeam.ID, true)
	check("fora do time", personal.ID, false)
	if err := cptest.SetOrganizationRepos(ctx, e.Store, cp.RepoRule{}); err != nil {
		t.Fatal(err)
	}
	check("a organização recusa", personal.ID, true)
	check("o que não veio de um repositório", "linux-claude", false)
}

// O blueprint do repositório chegaria às sandboxes das outras partes.
func TestUmaParteNaoMudaOBlueprint(t *testing.T) {
	e := roomy(t)
	ctx := context.Background()
	for _, key := range []string{"p1", cp.JoinKey} {
		sb := cp.Sandbox{ID: "sbx-" + key, OwnerID: e.Ana.ID, Blueprint: "linux-claude", RepoURL: autoRepo, State: cp.StateRunning, OriginTask: "spl-a1-" + key + "-1"}
		if err := e.Store.CreateSandbox(ctx, sb, cp.Quota{}); err != nil {
			t.Fatal(err)
		}
		if _, err := e.Blueprints.AgentCreate(ctx, sb.ID, blueprints.SaveRequest{Name: "API"}); !errors.Is(err, cp.ErrConflict) {
			t.Errorf("%s criou: %v", key, err)
		}
	}
}
