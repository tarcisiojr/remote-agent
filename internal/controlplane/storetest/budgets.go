package storetest

import (
	"errors"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
)

// RunBudgets é o contrato de cp.BudgetStore e do tempo que vira custo.
func RunBudgets(t *testing.T, newBench func(t *testing.T) UsageBench) {
	for name, test := range map[string]func(*usageTest){
		"preço":                      testPrice,
		"verba":                      testBudgets,
		"verba de um time apagado":   testBudgetOfDeletedTeam,
		"quota sem verba":            testQuotaWithoutAmount,
		"mudanças ao mesmo tempo":    testBudgetChanges,
		"quota do time":              testTeamQuota,
		"quota do time em disputa":   testTeamQuotaRace,
		"avisos do mês":              testBudgetMarks,
		"avisos ao mesmo tempo":      testBudgetMarkRace,
		"avisos e o preço":           testPriceResetsMarks,
		"aviso com o preço mudando":  testBudgetMarkPriceRace,
		"tempo dos times":            testTeamsTime,
		"tempo dos times no período": testTeamsTimeEdges,
		"tempo da sandbox":           testSandboxTime,
		"tempo sem os recursos":      testUnknownTime,
	} {
		t.Run(name, func(t *testing.T) {
			u := &usageTest{T: t, UsageBench: newBench(t)}
			u.ana, u.bia = u.person("Ana"), u.person("Bia")
			test(u)
		})
	}
}

func (u *usageTest) price(want *cp.Price) {
	u.Helper()
	got, err := u.UsagePrice(ctx)
	if err != nil || (got == nil) != (want == nil) || got != nil && *got != *want {
		u.Errorf("preço: %+v %v, esperado %+v", got, err, want)
	}
}

func testPrice(u *usageTest) {
	u.price(nil)
	first := cp.Price{Currency: "BRL", CPUHour: 250_000, GBHour: 1, TimeZone: "America/Sao_Paulo"}
	second := cp.Price{Currency: "créditos ü", CPUHour: 1_000_000_000_000_000, TimeZone: "UTC"}
	for _, p := range []cp.Price{first, second} {
		u.must(u.SetUsagePrice(ctx, &p))
		u.price(&p)
	}
	for range 2 {
		u.must(u.SetUsagePrice(ctx, nil))
		u.price(nil)
	}
}

// GiveBudget troca tudo o que o time tem.
func GiveBudget(s cp.Store, b cp.TeamBudget) error {
	_, _, err := s.SetTeamBudget(ctx, b.TeamID, cp.TeamBudgetChange{Amount: &b.Amount, Block: &b.Block, Running: &b.Running})
	return err
}

func (u *usageTest) give(b cp.TeamBudget) error { return GiveBudget(u.Store, b) }

func (u *usageTest) budgets(want ...cp.TeamBudget) {
	u.Helper()
	got, err := u.TeamBudgets(ctx)
	u.must(err)
	if len(got) != len(want) {
		u.Fatalf("orçamentos: %+v, esperado %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			u.Errorf("orçamentos: %+v, esperado %+v", got, want)
		}
	}
}

func testBudgets(u *usageTest) {
	u.team("t1")
	u.team("t2")
	u.budgets()
	u.must(u.give(cp.TeamBudget{TeamID: "t2", Amount: 7}))
	u.must(u.give(cp.TeamBudget{TeamID: "t1", Amount: 5}))
	u.must(u.give(cp.TeamBudget{TeamID: "t1", Amount: 6}))
	u.budgets(cp.TeamBudget{TeamID: "t1", Amount: 6}, cp.TeamBudget{TeamID: "t2", Amount: 7})
	if err := u.give(cp.TeamBudget{TeamID: "nenhum", Amount: 1}); !errors.Is(err, cp.ErrNotFound) {
		u.Errorf("time inexistente: %v", err)
	}
	for _, c := range []cp.TeamBudgetChange{{Running: new(3)}, {Block: new(true)}, {Amount: new(int64(9))}} { // só muda o que vem
		if _, _, err := u.SetTeamBudget(ctx, "t1", c); err != nil {
			u.Fatal(err)
		}
	}
	u.budgets(cp.TeamBudget{TeamID: "t1", Amount: 9, Block: true, Running: 3}, cp.TeamBudget{TeamID: "t2", Amount: 7})
	before, after, err := u.SetTeamBudget(ctx, "t1", cp.TeamBudgetChange{Running: new(0)})
	if err != nil || before != (cp.TeamBudget{TeamID: "t1", Amount: 9, Block: true, Running: 3}) || after != (cp.TeamBudget{TeamID: "t1", Amount: 9, Block: true}) {
		u.Errorf("antes e depois: %+v %+v %v", before, after, err)
	}
	if _, _, err := u.SetTeamBudget(ctx, "t1", cp.TeamBudgetChange{Amount: new(int64)}); !errors.Is(err, cp.ErrInvalidInput) {
		u.Errorf("impedir sem verba: %v", err)
	}
	for range 2 {
		u.must(u.give(cp.TeamBudget{TeamID: "t1"}))
		u.budgets(cp.TeamBudget{TeamID: "t2", Amount: 7})
	}
}

func testBudgetOfDeletedTeam(u *usageTest) {
	u.team("t1")
	u.must(u.give(cp.TeamBudget{TeamID: "t1", Amount: 5}))
	u.must(u.DeleteTeam(ctx, "t1"))
	u.budgets()
}

// Um time pode ter só a quota, só a verba ou as duas; sem nenhuma, a linha some.
func testQuotaWithoutAmount(u *usageTest) {
	u.team("t1")
	u.must(u.SetUsagePrice(ctx, &somePrice))
	for _, b := range []cp.TeamBudget{
		{TeamID: "t1", Running: 3}, {TeamID: "t1", Amount: 5, Block: true, Running: 3}, {TeamID: "t1", Amount: 5, Block: true}, {TeamID: "t1", Amount: 5, Running: 1},
	} {
		u.must(u.give(b))
		u.budgets(b)
	}
	marked, err := u.MarkBudget(ctx, cp.TeamBudget{TeamID: "t1", Amount: 5}, somePrice, november, 80)
	if err != nil || !marked {
		u.Fatalf("primeiro aviso: %v %v", marked, err)
	}
	u.must(u.give(cp.TeamBudget{TeamID: "t1", Amount: 5, Block: true, Running: 9}))
	on := cp.TeamBudget{TeamID: "t1", Amount: 5, Block: true}
	mark := func(what string, b cp.TeamBudget, level int, want bool) {
		u.Helper()
		if marked, err := u.MarkBudget(ctx, b, somePrice, november, level); err != nil || marked != want {
			u.Errorf("%s: %v %v", what, marked, err)
		}
	}
	mark("mudar só a quota ou o bloqueio não repete o aviso de perto", on, 80, false)
	mark("o aviso de antes da opção não vale", cp.TeamBudget{TeamID: "t1", Amount: 5}, 100, false)
	mark("a verba acabou", on, 100, true)
	u.must(u.give(cp.TeamBudget{TeamID: "t1", Amount: 5}))
	mark("deixar de impedir não avisa de novo", cp.TeamBudget{TeamID: "t1", Amount: 5}, 100, false)
	u.must(u.give(on))
	mark("passar a impedir com a verba já atingida avisa", on, 100, true)
	mark("uma vez", on, 100, false)
	u.must(u.give(cp.TeamBudget{TeamID: "t1"}))
	u.budgets()
}

func testTeamQuota(u *usageTest) {
	u.team("t1", u.ana, u.bia)
	u.team("t2", u.ana)
	create := func(id, owner, team, pool string, extra int) error {
		return u.CreateSandbox(ctx, cp.Sandbox{ID: id, OwnerID: owner, TeamID: team, Pool: pool, Blueprint: "linux", State: cp.StateRunning}, cp.Quota{Reserve: pool != "", Extra: extra})
	}
	full := func(what string, err error) {
		u.Helper()
		var limit *cp.TeamRunningLimitError
		if !errors.As(err, &limit) || limit.Limit != 2 || limit.TeamName != "t1" || !errors.Is(err, cp.ErrConflict) {
			u.Errorf("%s: %v", what, err)
		}
	}
	u.must(create("parada", u.ana, "t1", "", 0))
	u.off("parada")
	u.must(u.give(cp.TeamBudget{TeamID: "t1", Running: 2}))
	u.must(create("a", u.ana, "t1", "", 0))
	full("a reserva deixa uma vaga livre", create("r", u.bia, "t1", "trg", 0))
	u.must(u.give(cp.TeamBudget{TeamID: "t1", Running: 3}))
	u.must(create("r", u.bia, "t1", "trg", 0))
	u.must(u.give(cp.TeamBudget{TeamID: "t1", Running: 2}))
	u.must(create("b", u.bia, "t1", "", 0)) // a reserva não conta contra as pessoas
	full("criar", create("c", u.ana, "t1", "", 0))
	full("retomar", u.ResumeSandbox(ctx, "parada", cp.StateSuspended, 0))
	_, err := u.ClaimWarmSandbox(ctx, "trg", "linux", "", 0)
	full("pegar a reserva", err)
	u.must(create("d", u.ana, "t2", "", 0)) // o limite é de cada time
	u.must(create("e", u.ana, "", "", 0))   // e não vale para o que é pessoal
	u.must(create("troca", u.ana, "t1", "", 1))
	full("a troca cabe uma vez", create("troca-2", u.ana, "t1", "", 1))
	u.off("a")
	u.off("b")
	u.must(u.ResumeSandbox(ctx, "parada", cp.StateSuspended, 0))
	// Diminuir não desliga nada; tirar a quota libera.
	u.must(u.give(cp.TeamBudget{TeamID: "t1"}))
	if sb, err := u.ClaimWarmSandbox(ctx, "trg", "linux", "", 0); err != nil || sb.ID != "r" {
		u.Errorf("sem quota: %+v %v", sb, err)
	}
}

// testTeamQuotaRace pede muito mais do que cabe, ao mesmo tempo, por pessoas diferentes e
// por todos os caminhos que ligam, enquanto a quota é regravada. Ficam exatamente limit
// ligadas, e ninguém trava ninguém.
func testTeamQuotaRace(u *usageTest) {
	const limit, extra = 4, 20
	owners := []string{u.ana, u.bia, u.person("Caio"), u.person("Duda")}
	u.team("t1", owners...)
	sandbox := func(id string, i int, state cp.SandboxState, pool string) cp.Sandbox {
		return cp.Sandbox{ID: id + strconv.Itoa(i), OwnerID: owners[i%len(owners)], TeamID: "t1", Pool: pool, Blueprint: "linux", State: state}
	}
	const each = (limit + extra) / 3
	for i := range each {
		u.must(u.CreateSandbox(ctx, sandbox("suspensa", i, cp.StateSuspended, ""), cp.Quota{}))
		u.must(u.CreateSandbox(ctx, sandbox("reserva", i, cp.StateSuspended, "trg"+strconv.Itoa(i)), cp.Quota{}))
	}
	quota := cp.TeamBudget{TeamID: "t1", Running: limit}
	u.must(u.give(quota))
	var wg sync.WaitGroup
	for i := range each {
		for _, turnOn := range []func() error{
			func() error {
				return u.CreateSandbox(ctx, sandbox("nova", i, cp.StateProvisioning, ""), cp.Quota{Running: 50})
			},
			func() error { return u.ResumeSandbox(ctx, "suspensa"+strconv.Itoa(i), cp.StateSuspended, 50) },
			func() error {
				sb, err := u.ClaimWarmSandbox(ctx, "trg"+strconv.Itoa(i), "linux", "", 50)
				if err != nil {
					return err
				}
				return u.ResumeSandbox(ctx, sb.ID, cp.StateSuspended, 50)
			},
		} {
			wg.Go(func() {
				var full *cp.TeamRunningLimitError
				if err := turnOn(); err != nil && !errors.As(err, &full) {
					u.Errorf("só a quota recusa: %v", err)
				}
			})
		}
		wg.Go(func() {
			if err := u.give(quota); err != nil {
				u.Errorf("regravar a quota: %v", err)
			}
		})
	}
	wg.Wait()
	list, err := u.ListSandboxes(ctx, cp.Reach{TeamIDs: []string{"t1"}})
	u.must(err)
	on := 0
	for _, sb := range list {
		if sb.State.On() {
			on++
		}
	}
	if on != limit {
		u.Errorf("ligadas no time: %d, esperado %d", on, limit)
	}
}

// testBudgetChanges muda a verba, o bloqueio e a quota ao mesmo tempo, por pessoas
// diferentes, num time que ainda não tem nada: nenhuma mudança se perde.
func testBudgetChanges(u *usageTest) {
	for i := range 20 {
		id := "t" + strconv.Itoa(i)
		u.team(id)
		var wg sync.WaitGroup
		for _, c := range []cp.TeamBudgetChange{{Amount: new(int64(5))}, {Running: new(3)}} {
			wg.Go(func() {
				if _, _, err := u.SetTeamBudget(ctx, id, c); err != nil {
					u.Error(err)
				}
			})
		}
		wg.Wait()
		all, err := u.TeamBudgets(ctx)
		u.must(err)
		if !slices.Contains(all, cp.TeamBudget{TeamID: id, Amount: 5, Running: 3}) {
			u.Fatalf("uma mudança se perdeu: %+v", all)
		}
	}
}

var somePrice = cp.Price{Currency: "BRL", CPUHour: 1, TimeZone: "UTC"}

var (
	november = time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	december = time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
)

func testBudgetMarks(u *usageTest) {
	u.team("t1")
	u.must(u.SetUsagePrice(ctx, &somePrice))
	b := cp.TeamBudget{TeamID: "t1", Amount: 5}
	mark := func(what string, b cp.TeamBudget, month time.Time, level int, want bool) {
		u.Helper()
		got, err := u.MarkBudget(ctx, b, somePrice, month, level)
		if err != nil || got != want {
			u.Errorf("%s: %v %v, esperado %v", what, got, err, want)
		}
	}
	mark("sem orçamento", b, november, 80, false)
	u.must(u.give(b))
	mark("o primeiro", b, november, 80, true)
	mark("o mesmo", b, november, 80, false)
	mark("valor que já mudou", cp.TeamBudget{TeamID: "t1", Amount: 4}, november, 100, false)
	mark("o seguinte", b, november, 100, true)
	mark("um menor", b, november, 80, false)
	mark("outro mês", b, december, 80, true)
	mark("o mês que voltou", b, november, 100, false)
	u.must(u.give(b))
	mark("gravar o mesmo valor não avisa de novo", b, december, 80, false)
	b.Amount = 9
	u.must(u.give(b))
	mark("com outro valor, avisa", b, december, 80, true)
}

// Mudar o que o uso custa deixa avisar de novo, em todos os times. O mesmo preço, ou
// só outro fuso, não.
func testPriceResetsMarks(u *usageTest) {
	budgets := []cp.TeamBudget{{TeamID: "t1", Amount: 5}, {TeamID: "t2", Amount: 7}}
	mark := func(what string, p cp.Price, want bool) {
		u.Helper()
		for _, b := range budgets {
			if got, err := u.MarkBudget(ctx, b, p, december, 100); err != nil || got != want {
				u.Errorf("%s, %s: %v %v, esperado %v", what, b.TeamID, got, err, want)
			}
		}
	}
	for _, b := range budgets {
		u.team(b.TeamID)
		u.must(u.give(b))
	}
	p := somePrice
	mark("sem preço", p, false)
	u.must(u.SetUsagePrice(ctx, &p))
	mark("com preço", p, true)
	u.must(u.SetUsagePrice(ctx, &p))
	mark("o mesmo preço", p, false)
	p.TimeZone = "Asia/Tokyo"
	u.must(u.SetUsagePrice(ctx, &p))
	mark("só o fuso", p, false)
	for what, change := range map[string]func(){
		"vCPU·h": func() { p.CPUHour++ }, "GB·h": func() { p.GBHour++ }, "moeda": func() { p.Currency += "$" },
	} {
		old := p
		change()
		u.must(u.SetUsagePrice(ctx, &p))
		mark(what+", com a soma do preço antigo", old, false)
		mark(what, p, true)
	}
	u.must(u.SetUsagePrice(ctx, nil))
	mark("removido", p, false)
	u.must(u.SetUsagePrice(ctx, &p))
	mark("reposto", p, true)
}

// O preço é corrigido enquanto uma rodada marca com o errado: o aviso com o certo
// ainda sai, em qualquer ordem.
func testBudgetMarkPriceRace(u *usageTest) {
	u.team("t1")
	b := cp.TeamBudget{TeamID: "t1", Amount: 5}
	u.must(u.give(b))
	wrong, right := somePrice, somePrice
	wrong.CPUHour *= 100
	for range 20 {
		u.must(u.SetUsagePrice(ctx, &wrong))
		var wg sync.WaitGroup
		wg.Go(func() {
			if _, err := u.MarkBudget(ctx, b, wrong, december, 100); err != nil {
				u.Error(err)
			}
		})
		wg.Go(func() {
			if err := u.SetUsagePrice(ctx, &right); err != nil {
				u.Error(err)
			}
		})
		wg.Wait()
		if ok, err := u.MarkBudget(ctx, b, right, december, 100); err != nil || !ok {
			u.Fatalf("a marca do preço errado ficou: %v %v", ok, err)
		}
	}
}

// Dois control planes na mesma rodada: um só avisa.
func testBudgetMarkRace(u *usageTest) {
	u.team("t1")
	b := cp.TeamBudget{TeamID: "t1", Amount: 5}
	u.must(u.SetUsagePrice(ctx, &somePrice))
	u.must(u.give(b))
	var won atomic.Int32
	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() {
			if ok, err := u.MarkBudget(ctx, b, somePrice, december, 80); err != nil {
				u.Error(err)
			} else if ok {
				won.Add(1)
			}
		})
	}
	wg.Wait()
	if won.Load() != 1 {
		u.Errorf("%d avisariam", won.Load())
	}
}

// A soma de cada time é a que Usage dá.
func testTeamsTime(u *usageTest) {
	u.team("t1", u.ana, u.bia)
	u.trigger("trg-1", u.ana, "t1")
	u.on(cp.Sandbox{ID: "sbx-1", OwnerID: u.ana, TeamID: "t1"})
	u.on(cp.Sandbox{ID: "sbx-2", OwnerID: u.bia, TeamID: "t1"})
	u.on(cp.Sandbox{ID: "sbx-r", OwnerID: u.ana, TeamID: "t1", Pool: "trg-1"}) // a reserva também conta
	u.on(cp.Sandbox{ID: "sbx-p", OwnerID: u.ana})
	u.wait(2 * time.Hour)
	u.off("sbx-2")
	u.wait(time.Hour)
	u.off("sbx-1")
	u.off("sbx-r")
	u.off("sbx-p")
	from, to := time.Now().Add(-24*time.Hour), time.Now().Add(time.Hour)
	got, err := u.TeamsTime(ctx, from, to)
	u.must(err)
	r := u.read(cp.UsageQuery{Edges: []time.Time{from, to}})
	if len(got) != 2 {
		u.Errorf("times: %+v", got)
	}
	u.hours("time", got["t1"], 8, 16, 32)
	u.hours("pessoal", got[""], 3, 6, 12)
	for _, id := range []string{"t1", ""} {
		if d := got[id].CPUSeconds - sum(r.Teams[id]).CPUSeconds; d > 0.01 || d < -0.01 {
			u.Errorf("%q: %+v, e Usage diz %+v", id, got[id], sum(r.Teams[id]))
		}
	}
}

// Só conta o que está dentro do período, também do trecho aberto.
func testTeamsTimeEdges(u *usageTest) {
	u.team("t1", u.ana)
	u.on(cp.Sandbox{ID: "sbx-1", OwnerID: u.ana, TeamID: "t1"})
	u.wait(10 * time.Hour)
	now := time.Now()
	for name, tt := range map[string]struct {
		from, to time.Time
		want     float64
	}{
		"inteiro":   {now.Add(-20 * time.Hour), now.Add(20 * time.Hour), 10},
		"começo":    {now.Add(-20 * time.Hour), now.Add(-7 * time.Hour), 3},
		"meio":      {now.Add(-8 * time.Hour), now.Add(-6 * time.Hour), 2},
		"até agora": {now.Add(-4 * time.Hour), now.Add(20 * time.Hour), 4},
		"antes":     {now.Add(-20 * time.Hour), now.Add(-15 * time.Hour), 0},
		"depois":    {now.Add(time.Hour), now.Add(2 * time.Hour), 0},
	} {
		got, err := u.TeamsTime(ctx, tt.from, tt.to)
		u.must(err)
		u.hours(name, got["t1"], tt.want, 2*tt.want, 4*tt.want)
	}
}

// Em qualquer time, e sem o tempo em que ela esteve suspensa.
func testSandboxTime(u *usageTest) {
	u.team("t1", u.ana)
	u.on(cp.Sandbox{ID: "sbx-1", OwnerID: u.ana, TeamID: "t1"})
	u.on(cp.Sandbox{ID: "sbx-2", OwnerID: u.ana})
	u.wait(time.Hour)
	u.must(u.RemoveMember(ctx, "t1", u.ana))
	u.wait(time.Hour)
	u.off("sbx-1")
	u.wait(time.Hour)
	u.must(u.ResumeSandbox(ctx, "sbx-1", cp.StateSuspended, 0))
	u.move("sbx-1", cp.StateResuming, cp.StateRunning)
	u.wait(time.Hour)
	got, err := u.SandboxTime(ctx, "sbx-1")
	u.must(err)
	u.hours("ligada por 3 h", got, 3, 6, 12)
	got, err = u.SandboxTime(ctx, "sbx-nenhuma")
	u.must(err)
	u.hours("sem uso", got, 0, 0, 0)
}

// Tempo sem os recursos registrados é dito, só a quem ele pertence e só no período.
func testUnknownTime(u *usageTest) {
	u.team("t1", u.ana)
	u.must(u.CreateSandbox(ctx, cp.Sandbox{ID: "sbx-1", OwnerID: u.ana, TeamID: "t1", Blueprint: "linux", State: cp.StateRunning}, cp.Quota{}))
	u.on(cp.Sandbox{ID: "sbx-2", OwnerID: u.ana})
	u.wait(time.Hour)
	check := func(what string, from time.Time, want bool) {
		u.Helper()
		teams, err := u.TeamsTime(ctx, from, from.Add(48*time.Hour))
		u.must(err)
		if teams["t1"].Unknown != want || teams[""].Unknown {
			u.Errorf("%s: %+v", what, teams)
		}
	}
	sandbox := func(id string, want bool) {
		u.Helper()
		if got, err := u.SandboxTime(ctx, id); err != nil || got.Unknown != want {
			u.Errorf("%s: %+v %v, esperado %v", id, got, err, want)
		}
	}
	yesterday := time.Now().Add(-24 * time.Hour)
	check("sem os recursos", yesterday, true)
	check("fora do período", yesterday.Add(-72*time.Hour), false)
	sandbox("sbx-1", true)
	sandbox("sbx-2", false)
	sandbox("sbx-nenhuma", false)
	u.must(u.SetSandboxResources(ctx, "sbx-1", 2, 4096))
	check("completado", yesterday, false)
	sandbox("sbx-1", false)
}
