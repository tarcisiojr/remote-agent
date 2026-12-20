package controlplane_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/provider"
)

func setupBases(t *testing.T) env {
	t.Helper()
	e := setup(t, nil, nil)
	e.prov.instant = true
	e.svc = cp.NewService(cp.Config{AgentKey: key, MaxPerUser: 20, LivePoll: time.Millisecond}, e.store, e.prov, liveAll{store: e.store}, nil, builtin, quietLog())
	return e
}

func bases(t *testing.T, e env) []cp.RepoBase {
	t.Helper()
	e.svc.Wait()
	all, err := e.store.ListRepoBases(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return all
}

func TestRepositorioConhecidoNaoEClonadoDeNovo(t *testing.T) {
	e := setupBases(t)
	ctx := context.Background()
	autoSandbox(t, e, e.ana, autoRepo)
	all := bases(t, e)
	if len(all) != 1 || all[0].Repo != cp.RepoKey(autoRepo) || all[0].OwnerID != e.ana.ID {
		t.Fatalf("a primeira sandbox deixa a base: %+v", all)
	}
	// A URL escrita de outro jeito é o mesmo repositório.
	autoSandbox(t, e, e.ana, strings.TrimSuffix(autoRepo, ".git"))
	if spec := e.prov.specs[1]; spec.TemplateVolume != all[0].Volume || spec.Env["AGENTD_REPO_BASE"] != "true" {
		t.Fatalf("a segunda parte dela: %+v", spec)
	}
	if n := len(bases(t, e)); n != 1 {
		t.Fatalf("uma base recente não é refeita: %d", n)
	}
	// Cada pessoa tem a própria, porque os acessos são dela.
	autoSandbox(t, e, e.bia, autoRepo)
	if spec := e.prov.specs[2]; spec.TemplateVolume != "" {
		t.Fatalf("a Bia não recebe a base da Ana: %+v", spec)
	}

	// Com a base perdida, a sandbox falha, e a próxima clona de novo.
	e.prov.fail["template"] = errors.New("volume sumiu")
	sb, _ := e.svc.CreateSandbox(ctx, e.ana, cp.CreateSandboxRequest{Blueprint: "linux-claude", RepoURL: autoRepo})
	waitState(t, e, sb.ID, cp.StateFailed)
	for _, b := range bases(t, e) {
		if b.OwnerID == e.ana.ID {
			t.Fatal("a base que falhou deveria sair")
		}
	}
}

func TestSemCopiaInstantaneaNaoGuardaBase(t *testing.T) {
	e := setupBases(t)
	e.prov.instant = false
	autoSandbox(t, e, e.ana, autoRepo)
	if len(bases(t, e)) != 0 {
		t.Fatal("a cópia gastaria o disco que se quer poupar")
	}
	e.prov.instant = true
	for _, err := range []error{provider.ErrCredentialsFound, errors.New("disco cheio")} {
		e.prov.fail["snapshot"] = err
		autoSandbox(t, e, e.ana, autoRepo)
		if len(bases(t, e)) != 0 {
			t.Fatalf("%v: nada a guardar", err)
		}
	}
}

func TestBasesAntigasSaem(t *testing.T) {
	e := setupBases(t)
	ctx := context.Background()
	now := time.Now()
	add := func(volume, repo string, created, used time.Duration) {
		b := cp.RepoBase{Volume: volume, OwnerID: e.ana.ID, Repo: repo, BlueprintID: "linux-claude", CreatedAt: now.Add(-created), UsedAt: now.Add(-used)}
		if err := e.store.SaveRepoBase(ctx, b); err != nil {
			t.Fatal(err)
		}
	}
	add("velha", "g/api", 100*time.Hour, time.Hour)
	add("atual", "g/api", 2*time.Hour, 0)
	add("trocada-agora", "g/web", 90*time.Hour, 0)
	add("nova", "g/web", time.Minute, 0)
	add("esquecida", "g/doc", 20*24*time.Hour, 15*24*time.Hour)
	if err := e.svc.PruneRepoBases(ctx); err != nil {
		t.Fatal(err)
	}
	left := []string{}
	for _, b := range bases(t, e) {
		left = append(left, b.Volume)
	}
	if got := strings.Join(left, " "); got != "nova atual trocada-agora" {
		t.Fatalf("ficaram: %s", got)
	}
}
