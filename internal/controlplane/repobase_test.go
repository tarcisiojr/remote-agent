package controlplane_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/provider"
)

const autoRepo = "https://gitlab.com/g/api.git"

func setupBases(t *testing.T) cptest.Env {
	t.Helper()
	e := cptest.Setup(t, nil, nil)
	e.Prov.Instant = true
	e.Build(cp.Config{AgentKey: cptest.Key, MaxPerUser: 20, LivePoll: time.Millisecond}, e.Store, e.Prov, cptest.LiveAll{Store: e.Store}, nil)
	return e
}

func bases(t *testing.T, e cptest.Env) []cp.RepoBase {
	t.Helper()
	e.Svc.Wait()
	all, err := e.Store.ListRepoBases(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return all
}

func TestRepositorioConhecidoNaoEClonadoDeNovo(t *testing.T) {
	e := setupBases(t)
	ctx := context.Background()
	cptest.RunningSandboxOn(t, e, e.Ana, autoRepo)
	all := bases(t, e)
	if len(all) != 1 || all[0].Repo != cp.RepoKey(autoRepo) || all[0].OwnerID != e.Ana.ID {
		t.Fatalf("a primeira sandbox deixa a base: %+v", all)
	}
	// A URL escrita de outro jeito é o mesmo repositório.
	cptest.RunningSandboxOn(t, e, e.Ana, strings.TrimSuffix(autoRepo, ".git"))
	if spec := e.Prov.Specs[1]; spec.TemplateVolume != all[0].Volume || spec.Env["AGENTD_REPO_BASE"] != "true" {
		t.Fatalf("a segunda parte dela: %+v", spec)
	}
	if n := len(bases(t, e)); n != 1 {
		t.Fatalf("uma base recente não é refeita: %d", n)
	}
	// Cada pessoa tem a própria, porque os acessos são dela.
	cptest.RunningSandboxOn(t, e, e.Bia, autoRepo)
	if spec := e.Prov.Specs[2]; spec.TemplateVolume != "" {
		t.Fatalf("a Bia não recebe a base da Ana: %+v", spec)
	}

	// Com a base perdida, a sandbox falha, e a próxima clona de novo.
	e.Prov.Fail["template"] = errors.New("volume sumiu")
	sb, _ := e.Svc.CreateSandbox(ctx, e.Ana, cp.CreateSandboxRequest{Blueprint: "linux-claude", RepoURL: autoRepo})
	cptest.WaitState(t, e, sb.ID, cp.StateFailed)
	for _, b := range bases(t, e) {
		if b.OwnerID == e.Ana.ID {
			t.Fatal("a base que falhou deveria sair")
		}
	}
}

func TestSemCopiaInstantaneaNaoGuardaBase(t *testing.T) {
	e := setupBases(t)
	e.Prov.Instant = false
	cptest.RunningSandboxOn(t, e, e.Ana, autoRepo)
	if len(bases(t, e)) != 0 {
		t.Fatal("a cópia gastaria o disco que se quer poupar")
	}
	e.Prov.Instant = true
	for _, err := range []error{provider.ErrCredentialsFound, errors.New("disco cheio")} {
		e.Prov.Fail["snapshot"] = err
		cptest.RunningSandboxOn(t, e, e.Ana, autoRepo)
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
		b := cp.RepoBase{Volume: volume, OwnerID: e.Ana.ID, Repo: repo, BlueprintID: "linux-claude", CreatedAt: now.Add(-created), UsedAt: now.Add(-used)}
		if err := e.Store.SaveRepoBase(ctx, b); err != nil {
			t.Fatal(err)
		}
	}
	add("velha", "g/api", 100*time.Hour, time.Hour)
	add("atual", "g/api", 2*time.Hour, 0)
	add("trocada-agora", "g/web", 90*time.Hour, 0)
	add("nova", "g/web", time.Minute, 0)
	add("esquecida", "g/doc", 20*24*time.Hour, 15*24*time.Hour)
	if err := e.Svc.PruneRepoBases(ctx); err != nil {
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
