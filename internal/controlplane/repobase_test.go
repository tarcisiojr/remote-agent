package controlplane_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"remote-agents/internal/agenttoken"
	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/provider"
	"remote-agents/internal/controlplane/storetest"
)

const autoRepo = "https://gitlab.com/g/api.git"

func setupBases(t *testing.T) cptest.Env {
	t.Helper()
	e := cptest.Setup(t, nil, nil)
	e.Prov.Instant = true
	e.Build(cp.Config{AgentKeys: agenttoken.Keys{Current: cptest.Key}, MaxPerUser: 20, LivePoll: time.Millisecond}, e.Store, e.Prov, cptest.LiveAll{Store: e.Store}, nil)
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

// retiring retira o repositório assim que a sandbox fica pronta, antes de a
// cópia dele ser guardada.
type retiring struct{ cp.Store }

func (r retiring) UpdateSandbox(ctx context.Context, id string, from, to cp.SandboxState, ref, msg string) error {
	if to == cp.StateRunning {
		if err := cptest.SetOrganizationRepos(ctx, r, cp.RepoRule{}); err != nil {
			return err
		}
	}
	return r.Store.UpdateSandbox(ctx, id, from, to, ref, msg)
}

func TestRepositorioRetiradoNaoDeixaBase(t *testing.T) {
	e := setupBases(t)
	e.Build(cp.Config{AgentKeys: agenttoken.Keys{Current: cptest.Key}, MaxPerUser: 20, LivePoll: time.Millisecond}, retiring{e.Store}, e.Prov, cptest.LiveAll{Store: e.Store}, nil)
	cptest.RunningSandboxOn(t, e, e.Ana, autoRepo)
	if all := bases(t, e); len(all) != 0 {
		t.Errorf("a cópia não deveria ser guardada: %+v", all)
	}
}

// A cópia do repositório retirado sai na limpeza seguinte, sem esperar os dias
// sem uso; a que uma sandbox pode estar copiando fica até a outra.
func TestLimpezaApagaABaseDoRepositorioRetirado(t *testing.T) {
	e := setupBases(t)
	ctx, now := context.Background(), time.Now()
	for volume, b := range map[string]cp.RepoBase{
		"retirada": {Repo: "gitlab.com/acme/api", UsedAt: now.Add(-2 * time.Hour)},
		"em-uso":   {Repo: "gitlab.com/acme/web", UsedAt: now},
		"liberada": {Repo: "gitlab.com/outro/x", UsedAt: now.Add(-2 * time.Hour)},
	} {
		b.Volume, b.OwnerID, b.BlueprintID, b.CreatedAt = volume, e.Ana.ID, "linux-claude", now
		if err := e.Store.SaveRepoBase(ctx, b); err != nil {
			t.Fatal(err)
		}
	}
	rule := cp.RepoRule{Only: []string{"gitlab.com/outro"}}
	if err := errors.Join(cptest.SetOrganizationRepos(ctx, e.Store, rule), e.Svc.PruneRepoBases(ctx)); err != nil {
		t.Fatal(err)
	}
	left := map[string]bool{}
	for _, b := range bases(t, e) {
		left[b.Volume] = true
	}
	if len(left) != 2 || !left["em-uso"] || !left["liberada"] {
		t.Errorf("ficaram: %v", left)
	}
}

// Só a recusa apaga: com o banco fora, ninguém sabe se o repositório saiu.
func TestFalhaAoConferirNaoApagaABase(t *testing.T) {
	e := setupBases(t)
	ctx, now := context.Background(), time.Now()
	db := storetest.NewFaulty(e.Store)
	e.Build(cp.Config{AgentKeys: agenttoken.Keys{Current: cptest.Key}, MaxPerUser: 20, LivePoll: time.Millisecond}, db, e.Prov, cptest.LiveAll{Store: e.Store}, nil)
	b := cp.RepoBase{Volume: "guardada", OwnerID: e.Ana.ID, Repo: "gitlab.com/acme/api", BlueprintID: "linux-claude", CreatedAt: now, UsedAt: now.Add(-2 * time.Hour)}
	if err := errors.Join(e.Store.SaveRepoBase(ctx, b), cptest.SetOrganizationRepos(ctx, e.Store, cp.RepoRule{})); err != nil {
		t.Fatal(err)
	}
	db.Fail("OrganizationRepos")
	if err := e.Svc.PruneRepoBases(ctx); err != nil || len(bases(t, e)) != 1 {
		t.Fatalf("a cópia deveria ficar: %+v %v", bases(t, e), err)
	}
	db.Fail()
	if err := e.Svc.PruneRepoBases(ctx); err != nil || len(bases(t, e)) != 0 {
		t.Fatalf("com a recusa conhecida, sai: %+v %v", bases(t, e), err)
	}
}

// A base que sumiu por fora não vira um workspace vazio: a criação falha, a base
// é esquecida, e a tentativa seguinte clona.
func TestBaseQueSumiuNaoEntregaUmVazio(t *testing.T) {
	ctx := context.Background()
	e := setupBases(t)
	cptest.RunningSandboxOn(t, e, e.Ana, autoRepo)
	e.Svc.Wait()
	all := bases(t, e)
	if len(all) != 1 {
		t.Fatalf("bases: %+v", all)
	}
	e.Prov.Remove(all[0].Volume)
	sb, err := e.Svc.CreateSandbox(ctx, e.Ana, cp.CreateSandboxRequest{Blueprint: cp.AutoBlueprint, RepoURL: autoRepo})
	if err != nil {
		t.Fatal(err)
	}
	cptest.WaitState(t, e, sb.ID, cp.StateFailed)
	e.Svc.Wait()
	if left := bases(t, e); len(left) != 0 {
		t.Fatalf("a base deveria ser esquecida: %+v", left)
	}
	if _, err := e.Svc.Resume(ctx, e.Ana, sb.ID); err != nil {
		t.Fatal(err)
	}
	cptest.WaitState(t, e, sb.ID, cp.StateRunning)
}

// A base guarda o clone inteiro, com os commits dos branches das outras partes: uma parte não
// a recebe nem a deixa.
func TestUmaParteNaoUsaABase(t *testing.T) {
	e := setupBases(t)
	ctx := context.Background()
	birth := func(task string) {
		t.Helper()
		if err := e.Store.CreateTeam(ctx, cp.Team{ID: task, Name: task}); err != nil { // só um nome livre
			t.Fatal(err)
		}
		sp := cp.Split{ID: "spl-" + task, OwnerID: e.Ana.ID, State: cp.SplitRunning, SplitData: cp.SplitData{Title: task, RepoURL: autoRepo, Parts: []cp.SplitPart{{Key: "p1", State: cp.PartWaiting, Attempt: 1}}}}
		version, err := e.Store.PutSplit(ctx, sp)
		if err != nil {
			t.Fatal(err)
		}
		sp.Version = version
		if _, err = e.Svc.CreateSandbox(ctx, e.Ana, cp.CreateSandboxRequest{Blueprint: "linux-claude", RepoURL: autoRepo, Part: &cp.PartBirth{Task: "spl-" + task + "-p1-1", Place: func(string) cp.Split { return sp }}}); err != nil {
			t.Fatal(err)
		}
		e.Svc.Wait()
	}
	birth("a1")
	if all := bases(t, e); len(all) != 0 {
		t.Fatalf("a parte deixou a base: %+v", all)
	}
	cptest.RunningSandboxOn(t, e, e.Ana, autoRepo)
	if all := bases(t, e); len(all) != 1 {
		t.Fatalf("a de uma pessoa deixa: %+v", all)
	}
	birth("b2")
	if spec := e.Prov.Specs[len(e.Prov.Specs)-1]; spec.TemplateVolume != "" {
		t.Errorf("a parte nasceu da base: %q", spec.TemplateVolume)
	}
	if spec := func() string {
		cptest.RunningSandboxOn(t, e, e.Ana, autoRepo)
		return e.Prov.Specs[len(e.Prov.Specs)-1].TemplateVolume
	}(); spec == "" {
		t.Error("a de uma pessoa nasce da base")
	}
}
