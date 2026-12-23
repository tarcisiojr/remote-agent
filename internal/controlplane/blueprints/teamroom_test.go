package blueprints_test

import (
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/blueprints"
	"remote-agents/internal/controlplane/storetest"
	"remote-agents/internal/protocol"
)

// teamRefresh é refreshSetup com o blueprint no time t1, que tem uma sandbox ligada e já
// passa de qualquer verba.
func teamRefresh(t *testing.T) *upkeepEnv {
	t.Helper()
	e := upkeepSetup(t, nil)
	e.Team(t, "t1", map[*cp.User]cp.TeamRole{&e.Ana: cp.TeamMaintainer, &e.Bia: cp.TeamMember})
	list, err := e.Store.ListBlueprints(t.Context())
	if err != nil || len(list) != 1 {
		t.Fatalf("%+v %v", list, err)
	}
	b := list[0]
	b.TeamID = "t1"
	price := cp.Price{Currency: "BRL", CPUHour: 1_000_000_000, TimeZone: "UTC"}
	for _, err := range []error{
		e.Store.DeleteBlueprint(t.Context(), b.ID), e.Store.CreateBlueprint(t.Context(), b), e.Store.SetUsagePrice(t.Context(), &price),
		e.Store.CreateSandbox(t.Context(), cp.Sandbox{ID: "sbx-t1", OwnerID: e.Bia.ID, TeamID: "t1", Blueprint: "linux-claude", State: cp.StateRunning, CPUs: 2, MemoryMB: 1024}, cp.Quota{}),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	e.answer(protocol.Trial{Passed: true})
	e.set(t, e.Ana, blueprints.UpkeepRequest{Test: true, RepoURL: upkeepRepo, Branch: "dev"})
	e.save(t, e.Ana, 0, withDockerfile, "FROM img:dev")
	e.pass(t, 4)
	e.set(t, e.Ana, weekly)
	return e
}

func (e *upkeepEnv) give(t *testing.T, b cp.TeamBudget) {
	t.Helper()
	b.TeamID = "t1"
	if err := storetest.GiveBudget(e.Store, b); err != nil {
		t.Fatal(err)
	}
}

// Sem verba, a atualização nem constrói, e semanas assim não param a manutenção.
func TestAtualizacaoSemVerbaEhPulada(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := teamRefresh(t)
		e.give(t, cp.TeamBudget{Amount: 1, Block: true})
		for range 4 {
			time.Sleep(7 * 24 * time.Hour)
			e.pass(t, 3)
		}
		run, d := e.last(t), e.detail(t)
		if run.State != cp.RunSkipped || !strings.HasPrefix(run.Error, "o time atingiu o orçamento de ") || d.LatestVersion != 1 || len(e.told) != 0 {
			t.Fatalf("%+v versão %d %q", run, d.LatestVersion, e.told)
		}
		if u := e.stored(t); u.PausedReason != "" {
			t.Fatalf("a manutenção não para: %q", u.PausedReason)
		}
		e.give(t, cp.TeamBudget{})
		time.Sleep(7 * 24 * time.Hour)
		if e.pass(t, 5); e.detail(t).Version != 2 {
			t.Errorf("com verba, volta sozinha: %+v", e.last(t))
		}
	})
}

// A verba que acaba com a imagem já construída não reprova a versão.
func TestTesteEsperaAVerbaDoTime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := teamRefresh(t)
		time.Sleep(time.Hour) // o gasto do mês
		e.give(t, cp.TeamBudget{Amount: 1, Block: true})
		e.save(t, e.Ana, 1, withDockerfile, "FROM img:dev\nRUN true")
		e.pass(t, 4)
		time.Sleep(26 * time.Hour)
		e.pass(t, 2)
		if run := e.last(t); run.State != cp.RunWaiting || !strings.HasPrefix(run.Error, "o orçamento do time, que volta em 1º de ") || len(e.told) != 1 {
			t.Fatalf("%+v %q", run, e.told)
		}
		e.give(t, cp.TeamBudget{})
		if e.pass(t, 4); e.detail(t).Version != 2 {
			t.Errorf("com verba, o teste roda: %+v", e.last(t))
		}
	})
}

// A correção pulada por falta de verba é contada uma vez e tentada assim que ela volta.
func TestCorrecaoSemVerbaEsperaPorEla(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := teamRefresh(t)
		req := weekly
		req.OnFix, req.Cron = true, "0 3 28 * *"
		e.set(t, e.Ana, req)
		found, scan := scanned(t, e, cp.SeverityNever)
		scan()
		e.give(t, cp.TeamBudget{Amount: 1, Block: true})
		found(1, flaw("CVE-1", "CRITICAL", "2"))
		time.Sleep(26 * time.Hour)
		scan()
		e.pass(t, 6)
		runs, err := e.Blueprints.Runs(t.Context(), e.Ana, e.id)
		if err != nil {
			t.Fatal(err)
		}
		skipped := slices.DeleteFunc(runs, func(r cp.BlueprintRun) bool { return r.State != cp.RunSkipped })
		if len(skipped) != 1 || skipped[0].Reason != cp.RunByFix || e.detail(t).LatestVersion != 1 {
			t.Fatalf("pulada uma vez: %+v", skipped)
		}
		e.give(t, cp.TeamBudget{})
		if e.pass(t, 5); e.detail(t).Version != 2 || e.last(t).Reason != cp.RunByFix {
			t.Errorf("com verba, é a hora dela: %+v", e.last(t))
		}
	})
}

func TestAtualizacaoCujoTesteNuncaCabeEhPulada(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := teamRefresh(t)
		e.give(t, cp.TeamBudget{Running: 1})
		time.Sleep(7 * 24 * time.Hour)
		e.pass(t, 4)
		if run := e.last(t); run.State != cp.RunSkipped || !strings.Contains(run.Error, "o time só pode ter uma sandbox ligada") || e.detail(t).LatestVersion != 1 {
			t.Errorf("%+v", run)
		}
	})
}

func TestManutencaoDizQueOTesteNuncaCabe(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := teamRefresh(t)
		noRoom := func(user cp.User) string {
			t.Helper()
			u, err := e.Blueprints.Upkeep(t.Context(), user, e.id)
			if err != nil {
				t.Fatal(err)
			}
			return u.NoRoom
		}
		if got := noRoom(e.Ana); got != "" {
			t.Errorf("sem limite de uma: %q", got)
		}
		e.give(t, cp.TeamBudget{Running: 1})
		if got := noRoom(e.Ana); got != cp.TrialNoRoomTeam {
			t.Errorf("no time: %q", got)
		}
		l := e.Svc.DefaultLimits()
		l.RunningPerUser = 1
		if err := e.Store.SetLimits(t.Context(), &l); err != nil {
			t.Fatal(err)
		}
		if got := noRoom(e.Ana); got != cp.TrialNoRoomPerson {
			t.Errorf("da pessoa: %q", got)
		}
	})
}
