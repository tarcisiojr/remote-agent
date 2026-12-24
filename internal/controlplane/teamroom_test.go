package controlplane_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"remote-agents/internal/agenttoken"
	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/storetest"
)

// blocking tem o time t1 com uma verba de 10 BRL que impede, e o gasto em hours.
func blocking(t *testing.T, hours float64) *budgetEnv {
	t.Helper()
	b := setupBudgets(t)
	b.set(t, 10)
	b.must(t, b.Svc.SetTeamBudget(context.Background(), b.Admin, "t1", cp.TeamBudgetChange{Block: new(true)}))
	b.db.hours["t1"] = hours
	return b
}

func (b *budgetEnv) create(user cp.User, team string) (cp.Sandbox, error) {
	return b.Svc.CreateSandbox(context.Background(), user, cp.CreateSandboxRequest{Blueprint: "linux-claude", TeamID: team})
}

func (b *budgetEnv) running(t *testing.T, user cp.User, team string) cp.Sandbox {
	t.Helper()
	sb, err := b.create(user, team)
	b.must(t, err)
	return cptest.WaitState(t, b.Env, sb.ID, cp.StateRunning)
}

func (b *budgetEnv) quota(t *testing.T, n int) {
	t.Helper()
	b.must(t, b.Svc.SetTeamBudget(context.Background(), b.Admin, "t1", cp.TeamBudgetChange{Running: &n}))
}

func TestVerbaAtingidaImpedeSoOQueENovo(t *testing.T) {
	ctx := context.Background()
	b := blocking(t, 9.99)
	kept := b.running(t, b.Ana, "t1")
	other := b.running(t, b.Ana, "t1")
	_, err := b.Svc.Suspend(ctx, b.Ana, other.ID)
	b.must(t, err)
	cptest.WaitState(t, b.Env, other.ID, cp.StateSuspended)

	b.db.hours["t1"] = 10
	_, err = b.create(b.Ana, "t1")
	var reached *cp.TeamBudgetError
	if !errors.As(err, &reached) || !errors.Is(err, cp.ErrConflict) || err.Error() != "o time t1 atingiu o orçamento de dezembro; volta em 1º de janeiro, ou quando a administração aumentar o valor" {
		t.Fatalf("criar: %v", err)
	}
	if err := b.Svc.Room(ctx, b.Ana.ID, "t1", false); !errors.As(err, &reached) {
		t.Errorf("Room diz o mesmo: %v", err)
	}
	cptest.WaitState(t, b.Env, kept.ID, cp.StateRunning) // o que está ligado continua
	_, err = b.Svc.Resume(ctx, b.Ana, other.ID)          // quem ficou preso salva o trabalho
	b.must(t, err)
	cptest.WaitState(t, b.Env, other.ID, cp.StateRunning)
	b.running(t, b.Ana, "") // o pessoal não entra em orçamento

	view, err := b.Svc.ViewPolicy(ctx, b.Ana, "t1")
	if err != nil || view.Budget == nil || *view.Budget != (cp.BudgetBlock{Month: "2026-12", ReturnsOn: "2027-01-01"}) {
		t.Errorf("o membro sabe antes de criar: %+v %v", view.Budget, err)
	}
	if view, err := b.Svc.ViewPolicy(ctx, b.Ana, ""); err != nil || view.Budget != nil {
		t.Errorf("sem time: %+v %v", view.Budget, err)
	}

	// Aumentar a verba, deixar de impedir ou tirar o preço libera na hora.
	for what, release := range map[string]func(*budgetEnv) error{
		"mais verba": func(b *budgetEnv) error { return b.Svc.SetTeamBudget(ctx, b.Admin, "t1", amountOf(11*unit)) },
		"não impede": func(b *budgetEnv) error {
			return b.Svc.SetTeamBudget(ctx, b.Admin, "t1", cp.TeamBudgetChange{Block: new(false)})
		},
		"sem verba": func(b *budgetEnv) error { return b.Svc.DeleteTeamBudget(ctx, b.Admin, "t1") },
		"sem preço": func(b *budgetEnv) error { return b.Svc.DeletePrice(ctx, b.Admin) },
	} {
		b := blocking(t, 10)
		if _, err := b.create(b.Ana, "t1"); !errors.As(err, &reached) {
			t.Fatalf("%s, antes: %v", what, err)
		}
		b.must(t, release(b))
		b.running(t, b.Ana, "t1")
	}
}

// Sem conseguir somar o gasto, a plataforma deixa criar: o orçamento não pode parar o
// time por uma falha dela.
func TestVerbaComASomaFalhandoDeixaCriar(t *testing.T) {
	b := blocking(t, 10)
	b.db.Fail("TeamsTime")
	if err := b.Svc.CheckTeamBudget(context.Background(), "t1"); err != nil {
		t.Errorf("%v", err)
	}
}

func TestVerbaQueSoAvisaNaoImpede(t *testing.T) {
	b := setupBudgets(t)
	b.set(t, 10)
	b.db.hours["t1"] = 50
	b.running(t, b.Ana, "t1")
	if got := b.round(t); len(got) != 2 || !strings.Contains(got[0], "Nada foi interrompido.") {
		t.Errorf("%q", got)
	}
}

func TestAvisoDaVerbaQueImpedeDizOQueAcontece(t *testing.T) {
	b := blocking(t, 10)
	got := b.round(t)
	if len(got) != 2 || !strings.Contains(got[0], "O que está ligado continua") || !strings.Contains(got[0], "novas sandboxes esperam até 1º de janeiro") {
		t.Errorf("%q", got)
	}
}

func TestQuotaDoTime(t *testing.T) {
	ctx := context.Background()
	b := setupBudgets(t)
	b.quota(t, 1) // sem preço nem verba
	first := b.running(t, b.leo, "t1")
	_, err := b.create(b.Ana, "t1")
	var full *cp.TeamRunningLimitError
	if !errors.As(err, &full) || !errors.Is(err, cp.ErrConflict) || full.Limit != 1 || full.TeamName != "t1" || len(full.Sandboxes) != 0 {
		t.Fatalf("a recusa não mostra sandbox que a pessoa não pode suspender: %+v %v", full, err)
	}
	if _, err := b.create(b.leo, "t1"); !errors.As(err, &full) || len(full.Sandboxes) != 1 || full.Sandboxes[0].ID != first.ID {
		t.Fatalf("a dona vê a sua: %+v %v", full, err)
	}
	if err := b.Svc.Room(ctx, b.Ana.ID, "t1", false); !errors.As(err, &full) {
		t.Errorf("Room: %v", err)
	}
	b.running(t, b.Ana, "") // fora do time não conta
	got, err := b.Svc.TeamBudget(ctx, b.leo, "t1")
	if err != nil || got.Running != 1 || got.On != 1 || got.Amount != nil || got.Block {
		t.Errorf("a tela: %+v %v", got, err)
	}
	_, err = b.Svc.Suspend(ctx, b.leo, first.ID)
	b.must(t, err)
	b.running(t, b.Ana, "t1")
	cptest.WaitState(t, b.Env, first.ID, cp.StateSuspended)
	if _, err := b.Svc.Resume(ctx, b.leo, first.ID); !errors.As(err, &full) {
		t.Errorf("retomar também conta: %v", err)
	}
	b.quota(t, 0)
	if _, err := b.Svc.Resume(ctx, b.leo, first.ID); err != nil {
		t.Errorf("sem quota: %v", err)
	}
	if got := b.audited(t, "budget.team"); !slices.Equal(got, []string{"Ops|t1|t1: de nenhum para nenhum, até 1 sandbox ligada", "Ops|t1|t1: de nenhum, até 1 sandbox ligada para nenhum"}) {
		t.Errorf("auditoria: %q", got)
	}
}

func TestMudancaDaVerbaEDaQuota(t *testing.T) {
	ctx := context.Background()
	b := setupBudgets(t)
	bad := func(what string, c cp.TeamBudgetChange) {
		t.Helper()
		if err := b.Svc.SetTeamBudget(ctx, b.Admin, "t1", c); !errors.Is(err, cp.ErrInvalidInput) {
			t.Errorf("%s: %v", what, err)
		}
	}
	bad("impedir sem verba", cp.TeamBudgetChange{Block: new(true)})
	bad("quota negativa", cp.TeamBudgetChange{Running: new(-1)})
	bad("quota enorme", cp.TeamBudgetChange{Running: new(10_001)})
	b.set(t, 10)
	b.must(t, b.Svc.SetTeamBudget(ctx, b.Admin, "t1", cp.TeamBudgetChange{Block: new(true), Running: new(5)}))
	b.must(t, b.Svc.SetTeamBudget(ctx, b.Admin, "t1", amountOf(20*unit)))
	got, err := b.Store.TeamBudgets(ctx)
	if err != nil || !slices.Equal(got, []cp.TeamBudget{{TeamID: "t1", Amount: 20 * unit, Block: true, Running: 5}}) {
		t.Errorf("o que não veio fica como está: %+v %v", got, err)
	}
	b.must(t, b.Svc.DeleteTeamBudget(ctx, b.Admin, "t1"))
	if got, _ := b.Store.TeamBudgets(ctx); !slices.Equal(got, []cp.TeamBudget{{TeamID: "t1", Running: 5}}) {
		t.Errorf("a quota fica sem a verba: %+v", got)
	}
	usd := brl
	usd.Currency = "USD"
	b.must(t, b.Svc.SetPrice(ctx, b.Admin, usd, false)) // só a quota não prende a moeda
	if got := b.round(t); len(got) != 0 {
		t.Errorf("quota sem verba não avisa: %q", got)
	}
	want := []string{
		"Ops|t1|t1: de nenhum para 10 BRL", "Ops|t1|t1: de 10 BRL para 10 BRL, impedindo novas, até 5 sandboxes ligadas",
		"Ops|t1|t1: de 10 BRL, impedindo novas, até 5 sandboxes ligadas para 20 BRL, impedindo novas, até 5 sandboxes ligadas",
		"Ops|t1|t1: de 20 BRL, impedindo novas, até 5 sandboxes ligadas para nenhum, até 5 sandboxes ligadas",
	}
	if got := b.audited(t, "budget.team"); !slices.Equal(got, want) {
		t.Errorf("auditoria:\n%s", strings.Join(got, "\n"))
	}
}

func TestSoAAdministracaoMudaAQuota(t *testing.T) {
	ctx := context.Background()
	b := setupBudgets(t)
	for _, u := range []cp.User{b.leo, b.Ana} {
		if err := b.Svc.SetTeamBudget(ctx, u, "t1", cp.TeamBudgetChange{Running: new(3)}); !errors.Is(err, cp.ErrForbidden) && !errors.Is(err, cp.ErrNotFound) {
			t.Errorf("%s: %v", u.Name, err)
		}
	}
}

func TestRoomComOBancoForaDoAr(t *testing.T) {
	b := setupBudgets(t)
	b.quota(t, 3)
	for _, method := range []string{"TeamBudgets", "ListSandboxes"} {
		b.db.Fail(method)
		if err := b.Svc.Room(context.Background(), b.Ana.ID, "t1", false); !errors.Is(err, storetest.ErrInjected) || cp.NoRoom(err) {
			t.Errorf("%s: %v", method, err)
		}
	}
}

// Trocar de sandbox é continuar o mesmo trabalho: a verba não impede, e a vaga da
// anterior serve à nova.
func TestTrocarDeSandboxComOTimeNoLimite(t *testing.T) {
	b := blocking(t, 0)
	withBigger(t, b.Env)
	b.quota(t, 1)
	old := b.running(t, b.Ana, "t1")
	b.db.hours["t1"] = 10
	moved, err := b.Svc.MoveSandbox(context.Background(), b.Ana, old.ID, "maior", true, nil)
	b.must(t, err)
	if got := cptest.WaitState(t, b.Env, moved.ID, cp.StateRunning); got.TeamID != "t1" {
		t.Errorf("%+v", got)
	}
}

func TestSandboxDeTesteRespeitaOTime(t *testing.T) {
	b := blocking(t, 10)
	trial := func() error {
		bp := cptest.Builtin[0]
		bp.TeamID = "t1"
		_, err := b.Svc.StartTrial(context.Background(), cp.Trial{RunID: "run-1", User: b.Ana, Blueprint: bp})
		return err
	}
	var reached *cp.TeamBudgetError
	if err := trial(); !errors.As(err, &reached) || !cp.NoRoom(err) {
		t.Errorf("sem verba: %v", err)
	}
	b.db.hours["t1"] = 0
	b.quota(t, 1)
	var full *cp.TeamRunningLimitError
	if err := trial(); !errors.As(err, &full) || !cp.NoRoom(err) {
		t.Errorf("a de teste só usa a vaga que sobra: %v", err)
	}
	b.quota(t, 2)
	b.must(t, trial())
}

func TestAvisoDaTrocaPresaDizDeQuemEhOLimite(t *testing.T) {
	b := setupBudgets(t)
	old := cp.Sandbox{ID: "sbx-1", OwnerID: b.Ana.ID, Title: "Login"}
	b.Svc.NotifyMoveStuck(context.Background(), old, &cp.TeamRunningLimitError{TeamName: "t1", Limit: 2})
	b.Svc.NotifyMoveStuck(context.Background(), old, &cp.RunningLimitError{Limit: 3})
	b.Svc.Wait()
	text := strings.Join(b.chat.all(), "|")
	for _, want := range []string{"o time está no limite de sandboxes ligadas. Espere uma vaga e retome esta", "você já tem 3 sandboxes ligadas, que é o limite. Suspenda uma e retome esta"} {
		if !strings.Contains(text, want) {
			t.Errorf("falta %q em %q", want, text)
		}
	}
}

// Uma falha na soma deixa criar, mas quem já esperava a verba só anda sabendo que há.
func TestRoomSabendoDaVerba(t *testing.T) {
	b := blocking(t, 10)
	b.db.Fail("TeamsTime")
	if err := b.Svc.Room(context.Background(), b.Ana.ID, "t1", false); err != nil {
		t.Errorf("sem saber, passa: %v", err)
	}
	if err := b.Svc.Room(context.Background(), b.Ana.ID, "t1", true); !errors.Is(err, storetest.ErrInjected) || cp.NoRoom(err) {
		t.Errorf("quem espera a verba não passa: %v", err)
	}
}

// Quem administra ou mantém o time vê de quem é cada uma, e as próprias antes.
func TestRecusaDoTimeDizDeQuemEhCadaUma(t *testing.T) {
	b := setupBudgets(t)
	hers := b.running(t, b.Ana, "t1")
	his := b.running(t, b.leo, "t1")
	b.quota(t, 2)
	_, err := b.create(b.leo, "t1")
	var full *cp.TeamRunningLimitError
	if !errors.As(err, &full) || !slices.Equal(full.Sandboxes, []cp.OnSandbox{{ID: his.ID, Title: his.Title}, {ID: hers.ID, Title: hers.Title, OwnerName: "Ana"}}) {
		t.Errorf("%+v %v", full, err)
	}
}

func TestAvisoDePertoDizQueVaiImpedir(t *testing.T) {
	b := blocking(t, 8)
	if got := b.round(t); len(got) != 1 || !strings.Contains(got[0], "Nada foi interrompido. Em 100%, novas sandboxes esperam até 1º de janeiro.") {
		t.Errorf("%q", got)
	}
	b = setupBudgets(t)
	b.set(t, 10)
	b.db.hours["t1"] = 8
	if got := b.round(t); len(got) != 1 || strings.Contains(got[0], "esperam") {
		t.Errorf("sem impedir: %q", got)
	}
}

func TestPassarAImpedirComAVerbaAtingidaAvisaUmaVez(t *testing.T) {
	b := setupBudgets(t)
	b.set(t, 10)
	b.db.hours["t1"] = 12
	if got := b.round(t); len(got) != 2 || strings.Contains(got[0], "esperam") {
		t.Fatalf("só avisa: %q", got)
	}
	b.must(t, b.Svc.SetTeamBudget(context.Background(), b.Admin, "t1", cp.TeamBudgetChange{Block: new(true)}))
	if got := b.round(t); len(got) != 2 || !strings.Contains(got[0], "novas sandboxes esperam até 1º de janeiro") {
		t.Errorf("agora impede: %q", got)
	}
	if got := b.round(t); len(got) != 0 {
		t.Errorf("uma vez só: %q", got)
	}
}

func TestQuantasLigadas(t *testing.T) {
	for n, want := range map[int]string{1: "1 sandbox ligada", 2: "2 sandboxes ligadas"} {
		if got := cp.OnCount(n); got != want {
			t.Errorf("%q", got)
		}
	}
}

// claimed recusa a primeira cessão, como se uma tarefa tivesse acabado de pegá-la.
type claimed struct {
	cp.Store
	refused bool
}

func (c *claimed) YieldReserve(ctx context.Context, id, pool string, from, to cp.SandboxState) error {
	if !c.refused {
		c.refused = true
		return cp.ErrConflict
	}
	return c.Store.YieldReserve(ctx, id, pool, from, to)
}

func TestReservaPegaNoMeioNaoSeguraAProxima(t *testing.T) {
	ctx := context.Background()
	b := setupBudgets(t)
	b.Build(cp.Config{AgentKeys: agenttoken.Keys{Current: cptest.Key}}, &claimed{Store: b.Store}, b.Prov, nil, nil)
	for _, id := range []string{"a", "b"} {
		b.must(t, b.Store.CreateSandbox(ctx, cp.Sandbox{ID: "sbx-" + id, OwnerID: b.Ana.ID, TeamID: "t1", Pool: "test:" + id, Blueprint: "linux-claude", State: cp.StateRunning}, cp.Quota{}))
	}
	b.must(t, storetest.GiveBudget(b.Store, cp.TeamBudget{TeamID: "t1", Running: 1}))
	b.must(t, b.Svc.YieldTeamReserves(ctx, "t1"))
	b.Svc.Wait()
	left, err := b.Store.ListSandboxes(ctx, cp.Everything)
	if err != nil || len(left) != 1 {
		t.Errorf("a segunda cede na mesma rodada: %+v %v", left, err)
	}
}
