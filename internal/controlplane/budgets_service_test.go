package controlplane_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"remote-agents/internal/agenttoken"
	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/storetest"
)

// spentStore responde o gasto que o teste escolhe: o mês de verdade depende do dia
// em que o teste roda.
type spentStore struct {
	*storetest.Faulty
	hours    map[string]float64 // vCPU·h por time
	from, to time.Time
	calls    int
	unknown  bool   // parte do tempo não tem os recursos registrados
	during   func() // o que acontece enquanto a soma é feita
}

func (s *spentStore) TeamsTime(ctx context.Context, from, to time.Time) (map[string]cp.UsageTime, error) {
	s.from, s.to = from, to
	s.calls++
	if _, err := s.Faulty.TeamsTime(ctx, from, to); err != nil {
		return nil, err
	}
	if s.during != nil {
		s.during()
	}
	out := map[string]cp.UsageTime{}
	for id, h := range s.hours {
		out[id] = cp.UsageTime{Seconds: h * 3600, CPUSeconds: h * 3600, Unknown: s.unknown}
	}
	return out, nil
}

type budgetEnv struct {
	cptest.Env
	db   *spentStore
	leo  cp.User
	chat *chat
}

const unit = 1_000_000

var brl = cp.Price{Currency: "BRL", CPUHour: unit, TimeZone: "America/Sao_Paulo"}

// setupBudgets tem o time t1, com Ana (membro) e Leo (maintainer), em dezembro. Uma
// vCPU·h custa 1 BRL.
func setupBudgets(t *testing.T) *budgetEnv {
	t.Helper()
	b := &budgetEnv{Env: cptest.Setup(t, nil, nil), chat: &chat{}}
	b.leo = b.Person(t, "Leo", cp.RoleDev)
	b.Team(t, "t1", map[*cp.User]cp.TeamRole{&b.Ana: cp.TeamMember, &b.leo: cp.TeamMaintainer})
	b.db = &spentStore{Faulty: storetest.NewFaulty(b.Store), hours: map[string]float64{}}
	b.Build(cp.Config{AgentKeys: agenttoken.Keys{Current: cptest.Key}}, b.db, b.Prov, nil, nil)
	b.Svc.UseClock(func() time.Time { return time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC) })
	b.Svc.UseNotifier(b.chat, "")
	return b
}

func (b *budgetEnv) must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func (b *budgetEnv) set(t *testing.T, amount int64) {
	t.Helper()
	b.must(t, b.Svc.SetPrice(context.Background(), b.Admin, brl, false))
	b.must(t, b.Svc.SetTeamBudget(context.Background(), b.Admin, "t1", amountOf(amount*unit)))
}

func amountOf(v int64) cp.TeamBudgetChange { return cp.TeamBudgetChange{Amount: &v} }

// round roda a conferência e devolve os avisos novos.
func (b *budgetEnv) round(t *testing.T) []string {
	t.Helper()
	before := len(b.chat.all())
	b.must(t, b.Svc.NotifyBudgets(context.Background()))
	b.Svc.Wait()
	return b.chat.all()[before:]
}

func (b *budgetEnv) audited(t *testing.T, action string) []string {
	t.Helper()
	page, err := b.Store.PageAudit(context.Background(), cp.PageQuery{Limit: 100})
	b.must(t, err)
	var out []string
	for _, e := range page {
		if e.Action == action {
			out = append(out, e.Actor+"|"+e.Target+"|"+e.Detail)
		}
	}
	slices.Reverse(out)
	return out
}

func TestAvisaUmaVezCadaNivelDoOrcamento(t *testing.T) {
	b := setupBudgets(t)
	m := &recorder{}
	b.Svc.UseMeter(m)
	if got := b.round(t); len(got) != 0 || b.db.calls != 0 {
		t.Fatalf("sem preço, nem soma: %v, %d somas", got, b.db.calls)
	}
	b.must(t, b.Svc.SetPrice(context.Background(), b.Admin, brl, false))
	if got := b.round(t); len(got) != 0 || b.db.calls != 0 {
		t.Fatalf("sem orçamento, nem soma: %v, %d somas", got, b.db.calls)
	}
	b.set(t, 1000)
	b.db.hours["t1"] = 799
	if got := b.round(t); len(got) != 0 {
		t.Fatalf("abaixo de 80%%: %v", got)
	}
	if from, to := b.db.from.UTC().Format(time.RFC3339), b.db.to.UTC().Format(time.RFC3339); from != "2026-12-01T03:00:00Z" || to != "2027-01-01T03:00:00Z" {
		t.Errorf("o mês é o do fuso do preço: %s a %s", from, to)
	}
	b.db.hours["t1"] = 805.5
	near := b.leo.ID + "|O time t1 usou 80% do orçamento de dezembro: 805,50 de 1.000 BRL. Nada foi interrompido. Veja em Configurações > Uso."
	if got := b.round(t); !slices.Equal(got, []string{near}) {
		t.Fatalf("perto: %q", got)
	}
	if got := b.round(t); len(got) != 0 {
		t.Fatalf("repetiu: %q", got)
	}
	b.db.hours["t1"] = 1004
	got := b.round(t)
	slices.Sort(got)
	want := []string{
		b.leo.ID + "|O time t1 atingiu o orçamento de dezembro: 1.004 de 1.000 BRL. Nada foi interrompido. Para mudar o valor, fale com a administração.",
		b.Admin.ID + "|O time t1 atingiu o orçamento de dezembro: 1.004 de 1.000 BRL. Nada foi interrompido. Você muda o valor em Configurações > Uso.",
	}
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("atingido:\n got %q\nwant %q", got, want)
	}
	if got := b.round(t); len(got) != 0 {
		t.Fatalf("repetiu: %q", got)
	}
	if got := b.audited(t, "budget.notice"); !slices.Equal(got, []string{"Plataforma|t1|mês=2026-12 nível=80%", "Plataforma|t1|mês=2026-12 nível=100%"}) {
		t.Errorf("auditoria: %q", got)
	}
	if n := len(slices.DeleteFunc(m.take(), func(c string) bool { return c != cp.DecisionBudgetNotice })); n != 2 {
		t.Errorf("%d decisões medidas", n)
	}
	// Um valor maior deixa o time abaixo dos níveis, e ele pode ser avisado de novo.
	b.set(t, 10_000)
	if got := b.round(t); len(got) != 0 {
		t.Fatalf("com folga: %q", got)
	}
	b.set(t, 1100)
	if got := b.round(t); len(got) != 1 || !strings.Contains(got[0], "usou 91% do orçamento de dezembro") {
		t.Fatalf("com o valor novo: %q", got)
	}
}

// Quem pula os 80% recebe só o de 100%, e o mês seguinte começa do zero.
func TestAvisoDoOrcamentoPulaNivelERecomecaNoMes(t *testing.T) {
	b := setupBudgets(t)
	b.set(t, 10)
	b.db.hours["t1"] = 50
	if got := b.round(t); len(got) != 2 || !strings.Contains(got[0], "atingiu") || !strings.Contains(got[1], "atingiu") {
		t.Fatalf("só o de 100%%: %q", got)
	}
	b.Svc.UseClock(func() time.Time { return time.Date(2027, 1, 5, 12, 0, 0, 0, time.UTC) })
	b.db.hours["t1"] = 9
	if got := b.round(t); len(got) != 1 || !strings.Contains(got[0], "orçamento de janeiro") {
		t.Fatalf("mês novo: %q", got)
	}
}

// O valor muda entre a soma e a marca: ninguém é avisado sobre o que já não vale.
func TestAvisoDoOrcamentoComValorMudadoNoMeio(t *testing.T) {
	b := setupBudgets(t)
	b.set(t, 10)
	b.db.hours["t1"] = 50
	b.db.during = func() {
		_ = storetest.GiveBudget(b.Store, cp.TeamBudget{TeamID: "t1", Amount: 1000 * unit})
	}
	if got := b.round(t); len(got) != 0 {
		t.Fatalf("avisou sobre o valor antigo: %q", got)
	}
}

// O time apagado entre a soma e o aviso não vira erro da rotina.
func TestAvisoDoOrcamentoDeTimeApagadoNoMeio(t *testing.T) {
	b := setupBudgets(t)
	b.set(t, 10)
	b.db.hours["t1"] = 50
	b.db.during = func() { _ = b.Store.DeleteTeam(context.Background(), "t1") }
	if got := b.round(t); len(got) != 0 {
		t.Fatalf("avisou de um time apagado: %q", got)
	}
}

// Um preço digitado errado avisa à toa, mas não cala o mês: com o certo, o time é
// avisado de novo.
func TestCorrigirOPrecoPermiteAvisarDeNovo(t *testing.T) {
	ctx := context.Background()
	b := setupBudgets(t)
	b.set(t, 1000)
	b.db.hours["t1"] = 100
	wrong, tokyo := brl, brl
	wrong.CPUHour *= 100
	tokyo.TimeZone = "Asia/Tokyo"
	b.must(t, b.Svc.SetPrice(ctx, b.Admin, wrong, false))
	if got := b.round(t); len(got) != 2 {
		t.Fatalf("com o errado: %q", got)
	}
	b.must(t, b.Svc.SetPrice(ctx, b.Admin, brl, false))
	if got := b.round(t); len(got) != 0 {
		t.Fatalf("com o certo, há folga: %q", got)
	}
	b.db.hours["t1"] = 850
	if got := b.round(t); len(got) != 1 || !strings.Contains(got[0], "usou 85%") {
		t.Fatalf("com o certo, perto: %q", got)
	}
	b.must(t, b.Svc.SetPrice(ctx, b.Admin, tokyo, false))
	if got := b.round(t); len(got) != 0 {
		t.Fatalf("só o fuso mudou: %q", got)
	}
	// O preço muda entre a soma e a marca: o que foi somado já não vale.
	b.db.hours["t1"] = 5000
	b.db.during = func() { _ = b.Store.SetUsagePrice(ctx, &brl) }
	if got := b.round(t); len(got) != 0 {
		t.Fatalf("avisou com o preço antigo: %q", got)
	}
	if got := b.round(t); len(got) != 2 {
		t.Fatalf("na rodada seguinte: %q", got)
	}
}

func TestAvisoDoOrcamentoComOBancoForaDoAr(t *testing.T) {
	b := setupBudgets(t)
	b.set(t, 10)
	b.db.hours["t1"] = 50
	for _, method := range []string{"UsagePrice", "TeamBudgets", "TeamsTime", "GetTeam", "ListUsers", "MarkBudget"} {
		b.db.Fail(method)
		if err := b.Svc.NotifyBudgets(context.Background()); !errors.Is(err, storetest.ErrInjected) {
			t.Errorf("%s: %v", method, err)
		}
	}
	b.db.Fail("")
	if got := b.round(t); len(got) != 2 {
		t.Errorf("a falha não gasta o aviso: %q", got)
	}
}

func TestRotinaDosOrcamentos(t *testing.T) {
	b := setupBudgets(t)
	m := &recorder{}
	b.Svc.UseMeter(m)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { b.Svc.WatchBudgets(ctx, time.Millisecond); close(done) }()
	rounds := 0
	for deadline := time.Now().Add(5 * time.Second); rounds < 2 && time.Now().Before(deadline); time.Sleep(time.Millisecond) {
		for _, c := range m.take() {
			if c == cp.RoutineBudgets {
				rounds++
			}
		}
	}
	cancel()
	<-done
	if rounds < 2 {
		t.Errorf("%d rodadas", rounds)
	}
}

// Com o orçamento estourado, criar e retomar funcionam como antes.
func TestOrcamentoEstouradoNaoImpedeNada(t *testing.T) {
	ctx := context.Background()
	b := setupBudgets(t)
	b.set(t, 1)
	b.db.hours["t1"] = 500
	b.round(t)
	sb, err := b.Svc.CreateSandbox(ctx, b.Ana, cp.CreateSandboxRequest{Blueprint: "linux-claude", TeamID: "t1"})
	b.must(t, err)
	cptest.WaitState(t, b.Env, sb.ID, cp.StateRunning)
	if _, err := b.Svc.Suspend(ctx, b.Ana, sb.ID); err != nil {
		t.Fatal(err)
	}
	cptest.WaitState(t, b.Env, sb.ID, cp.StateSuspended)
	if _, err := b.Svc.Resume(ctx, b.Ana, sb.ID); err != nil {
		t.Fatal(err)
	}
	cptest.WaitState(t, b.Env, sb.ID, cp.StateRunning)
}

func TestTrocarAMoedaPedeConfirmacao(t *testing.T) {
	ctx := context.Background()
	b := setupBudgets(t)
	b.set(t, 10)
	usd := brl
	usd.Currency = " USD "
	err := b.Svc.SetPrice(ctx, b.Admin, usd, false)
	change, ok := errors.AsType[*cp.CurrencyChangeError](err)
	if !ok || change.Teams != 1 || change.From != "BRL" || change.To != "USD" || !strings.Contains(err.Error(), "1 time tem orçamento em BRL") {
		t.Fatalf("sem confirmar: %v", err)
	}
	dearer := brl
	dearer.CPUHour *= 2
	b.must(t, b.Svc.SetPrice(ctx, b.Admin, dearer, false)) // a mesma moeda não pergunta
	b.must(t, b.Svc.SetPrice(ctx, b.Admin, usd, true))
	// Removido, o preço leva a moeda junto: voltar com qualquer uma também pergunta.
	b.must(t, b.Svc.DeletePrice(ctx, b.Admin))
	b.must(t, b.Svc.DeletePrice(ctx, b.Admin))
	if err := b.Svc.SetPrice(ctx, b.Admin, brl, false); err == nil || !strings.Contains(err.Error(), "os orçamentos guardados de 1 time passam a valer em BRL") {
		t.Errorf("com o orçamento guardado: %v", err)
	}
	if got, _ := b.Store.TeamBudgets(ctx); len(got) != 1 || got[0].Amount != 10*unit {
		t.Errorf("o orçamento fica: %+v", got)
	}
	want := []string{
		"Ops||de nenhum para 1 por vCPU·h e 0 por GB·h em BRL, fuso America/Sao_Paulo",
		"Ops||de 1 por vCPU·h e 0 por GB·h em BRL, fuso America/Sao_Paulo para 2 por vCPU·h e 0 por GB·h em BRL, fuso America/Sao_Paulo",
		"Ops||de 2 por vCPU·h e 0 por GB·h em BRL, fuso America/Sao_Paulo para 1 por vCPU·h e 0 por GB·h em USD, fuso America/Sao_Paulo",
		"Ops||de 1 por vCPU·h e 0 por GB·h em USD, fuso America/Sao_Paulo para nenhum",
	}
	if got := b.audited(t, "budget.price"); !slices.Equal(got, want) {
		t.Errorf("auditoria:\n%s", strings.Join(got, "\n"))
	}
	if (&cp.CurrencyChangeError{Teams: 3, From: "BRL", To: "USD"}).Error() != "3 times têm orçamento em BRL; os valores ficam iguais e passam a valer em USD; confirme a troca" {
		t.Error("texto com mais de um time")
	}
}

func TestOrcamentoDeUmTime(t *testing.T) {
	ctx := context.Background()
	b := setupBudgets(t)
	if err := b.Svc.SetTeamBudget(ctx, b.Admin, "t1", amountOf(unit)); !errors.Is(err, cp.ErrInvalidInput) || !strings.Contains(err.Error(), "preço") {
		t.Errorf("sem preço: %v", err)
	}
	b.set(t, 10)
	b.set(t, 10) // o mesmo valor não vai para a auditoria
	for _, amount := range []int64{0, -1, 1_000_000_000*unit + 1} {
		if err := b.Svc.SetTeamBudget(ctx, b.Admin, "t1", amountOf(amount)); !errors.Is(err, cp.ErrInvalidInput) {
			t.Errorf("%d: %v", amount, err)
		}
	}
	if err := b.Svc.SetTeamBudget(ctx, b.Admin, "t9", amountOf(unit)); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("time inexistente: %v", err)
	}
	b.db.hours["t1"] = 2.5
	got, err := b.Svc.TeamBudget(ctx, b.leo, "t1")
	if err != nil || got.Month != "2026-12" || got.Currency != "BRL" || got.TeamName != "t1" || *got.Amount != 10*unit || *got.Spent != 2.5*unit || got.UnknownResources {
		t.Errorf("o maintainer vê: %+v %v", got, err)
	}
	b.db.unknown = true
	if got, err := b.Svc.TeamBudget(ctx, b.leo, "t1"); err != nil || !got.UnknownResources {
		t.Errorf("o gasto está incompleto: %+v %v", got, err)
	}
	b.must(t, b.Svc.DeletePrice(ctx, b.Admin))
	if got, err := b.Svc.TeamBudget(ctx, b.leo, "t1"); err != nil || got.Spent != nil || got.UnknownResources || got.Currency != "" || *got.Amount != 10*unit {
		t.Errorf("sem preço, parado: %+v %v", got, err)
	}
	b.must(t, b.Svc.DeleteTeamBudget(ctx, b.Admin, "t1")) // dá para tirar mesmo sem preço
	if got := b.audited(t, "budget.team"); !slices.Equal(got, []string{"Ops|t1|t1: de nenhum para 10 BRL", "Ops|t1|t1: de 10 para nenhum"}) {
		t.Errorf("auditoria: %q", got)
	}
}

func TestOrcamentosComOBancoForaDoAr(t *testing.T) {
	ctx := context.Background()
	b := setupBudgets(t)
	b.set(t, 10)
	usd := brl
	usd.Currency = "USD"
	sb := cptest.RunningSandbox(t, b.Env)
	ops := map[string]func() error{
		"Budgets":          func() error { _, err := b.Svc.Budgets(ctx, b.Admin); return err },
		"TeamBudget":       func() error { _, err := b.Svc.TeamBudget(ctx, b.leo, "t1"); return err },
		"SetPrice":         func() error { return b.Svc.SetPrice(ctx, b.Admin, usd, false) },
		"DeletePrice":      func() error { return b.Svc.DeletePrice(ctx, b.Admin) },
		"SetTeamBudget":    func() error { return b.Svc.SetTeamBudget(ctx, b.Admin, "t1", amountOf(unit)) },
		"DeleteTeamBudget": func() error { return b.Svc.DeleteTeamBudget(ctx, b.Admin, "t1") },
		"SandboxCost":      func() error { _, err := b.Svc.SandboxCost(ctx, b.Ana, sb.ID); return err },
		"Usage":            func() error { _, err := b.Svc.Usage(ctx, b.Ana, cp.UsageRequest{}); return err },
	}
	for op, methods := range map[string][]string{
		"Budgets": {"UsagePrice", "TeamBudgets", "TeamsTime"}, "TeamBudget": {"UsagePrice"}, "SetPrice": {"UsagePrice", "TeamBudgets"},
		"DeletePrice": {"UsagePrice", "SetUsagePrice"}, "SetTeamBudget": {"UsagePrice", "SetTeamBudget"},
		"DeleteTeamBudget": {"SetTeamBudget"}, "SandboxCost": {"UsagePrice", "SandboxTime"}, "Usage": {"UsagePrice"},
	} {
		for _, method := range methods {
			b.db.Fail(method)
			if err := ops[op](); !errors.Is(err, storetest.ErrInjected) {
				t.Errorf("%s com %s falhando: %v", op, method, err)
			}
		}
	}
	b.db.Fail("SetUsagePrice")
	if err := b.Svc.SetPrice(ctx, b.Admin, brl, false); !errors.Is(err, storetest.ErrInjected) {
		t.Errorf("SetPrice: %v", err)
	}
}

func TestCustoDaSandboxEhSoDaDona(t *testing.T) {
	ctx := context.Background()
	b := setupBudgets(t)
	sb, err := b.Svc.CreateSandbox(ctx, b.Ana, cp.CreateSandboxRequest{Blueprint: "linux-claude", TeamID: "t1"})
	b.must(t, err)
	cptest.WaitState(t, b.Env, sb.ID, cp.StateRunning)
	b.must(t, b.Store.SetSandboxResources(ctx, sb.ID, 2, 1024))
	b.Store.ElapseUsage(3 * time.Hour)
	if got, err := b.Svc.SandboxCost(ctx, b.Ana, sb.ID); err != nil || got != (cp.SandboxCost{}) {
		t.Errorf("sem preço, vazio: %+v %v", got, err)
	}
	b.must(t, b.Svc.SetPrice(ctx, b.Admin, brl, false))
	got, err := b.Svc.SandboxCost(ctx, b.Ana, sb.ID)
	if err != nil || got.Currency != "BRL" || got.KeptDays != 0 || !near(float64(*got.Cost)/unit, 6) {
		t.Errorf("3 h de 2 vCPU: %+v %v", got, err)
	}
	for name, u := range map[string]cp.User{"maintainer": b.leo, "administração": b.Admin, "de fora": b.Bia} {
		if _, err := b.Svc.SandboxCost(ctx, u, sb.ID); !errors.Is(err, cp.ErrNotFound) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := b.Svc.SandboxCost(ctx, b.Ana, "sbx-nenhuma"); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("inexistente: %v", err)
	}
	b.Svc.UseClock(func() time.Time { return time.Now().AddDate(0, 0, 401) })
	if got, err := b.Svc.SandboxCost(ctx, b.Ana, sb.ID); err != nil || got.KeptDays != 400 {
		t.Errorf("mais antiga que o uso guardado: %+v %v", got, err)
	}
	// O texto segue o prazo que a organização definiu.
	for revision, days := range []int{0, 100} {
		b.must(t, b.Svc.SetRetention(ctx, b.Admin, cp.DataRetention{UsageDays: days, Revision: int64(revision)}, true))
		if got, err := b.Svc.SandboxCost(ctx, b.Ana, sb.ID); err != nil || got.KeptDays != days {
			t.Errorf("com %d dias: %+v %v", days, got, err)
		}
	}
	b.db.Fail("DataRetention")
	if _, err := b.Svc.SandboxCost(ctx, b.Ana, sb.ID); !errors.Is(err, storetest.ErrInjected) {
		t.Errorf("sem saber o prazo: %v", err)
	}
}

// Sem saber o que a sandbox reservou, o custo é zero e diz que falta.
func TestCustoDaSandboxSemOsRecursos(t *testing.T) {
	ctx := context.Background()
	b := setupBudgets(t)
	b.must(t, b.Svc.SetPrice(ctx, b.Admin, brl, false))
	b.must(t, b.Store.CreateSandbox(ctx, cp.Sandbox{ID: "sbx-1", OwnerID: b.Ana.ID, Blueprint: "linux", State: cp.StateRunning}, cp.Quota{}))
	b.Store.ElapseUsage(time.Hour)
	if got, err := b.Svc.SandboxCost(ctx, b.Ana, "sbx-1"); err != nil || *got.Cost != 0 || !got.UnknownResources {
		t.Errorf("sem os recursos: %+v %v", got, err)
	}
	b.must(t, b.Store.SetSandboxResources(ctx, "sbx-1", 2, 1024))
	if got, err := b.Svc.SandboxCost(ctx, b.Ana, "sbx-1"); err != nil || !near(float64(*got.Cost)/unit, 2) || got.UnknownResources {
		t.Errorf("completado: %+v %v", got, err)
	}
}

// O painel, com o mesmo mês, dá o mesmo custo que o orçamento.
func TestOCustoDoPainelBateComODoOrcamento(t *testing.T) {
	ctx := context.Background()
	e := cptest.Setup(t, nil, nil)
	e.Team(t, "t1", map[*cp.User]cp.TeamRole{&e.Ana: cp.TeamMember})
	price := cp.Price{Currency: "BRL", CPUHour: 1_234_567, GBHour: 7_654_321, TimeZone: "America/Sao_Paulo"}
	if err := e.Svc.SetPrice(ctx, e.Admin, price, false); err != nil {
		t.Fatal(err)
	}
	for i, team := range []string{"t1", "t1", ""} {
		id := string(rune('a' + i))
		if err := e.Store.CreateSandbox(ctx, cp.Sandbox{ID: id, OwnerID: e.Ana.ID, TeamID: team, Blueprint: "x", State: cp.StateRunning, CPUs: 1 + i, MemoryMB: 1500}, cp.Quota{}); err != nil {
			t.Fatal(err)
		}
		e.Store.ElapseUsage(37 * time.Minute)
	}
	e.Store.ElapseUsage(24 * time.Hour) // cruza a meia-noite, e no dia 1, o mês
	for _, id := range []string{"a", "b", "c"} {
		if err := e.Store.DeleteSandbox(ctx, id); err != nil {
			t.Fatal(err)
		}
	}
	budgets, err := e.Svc.Budgets(ctx, e.Admin)
	if err != nil {
		t.Fatal(err)
	}
	month := budgets.Teams[0].Month
	first, _ := time.Parse("2006-01", month)
	view, err := e.Svc.Usage(ctx, e.Admin, cp.UsageRequest{Scope: cp.UsageOrganization, From: month + "-01", To: first.AddDate(0, 1, -1).Format(time.DateOnly), TimeZone: price.TimeZone})
	if err != nil {
		t.Fatal(err)
	}
	var teams, days int64
	for _, row := range view.Teams {
		teams += *row.Cost
	}
	for _, d := range view.Days {
		days += *d.Cost
	}
	close := func(a, b int64) bool { return a-b <= 32 && b-a <= 32 } // milionésimos, do arredondamento de cada linha
	total := *view.Totals.Cost
	if view.Currency != "BRL" || !close(teams, total) || !close(days, total) {
		t.Errorf("total %d, times %d, dias %d", total, teams, days)
	}
	row := slices.IndexFunc(view.Teams, func(r cp.UsageTeamTotals) bool { return r.TeamID == "t1" })
	if spent := *budgets.Teams[0].Spent; row >= 0 && !close(spent, *view.Teams[row].Cost) || row < 0 && spent != 0 {
		t.Errorf("orçamento %d, painel %+v", spent, view.Teams)
	}
}

// O serviço recusa por conta própria, além da rota.
func TestQuemNaoAlcancaPrecoEOrcamento(t *testing.T) {
	ctx := context.Background()
	b := setupBudgets(t)
	b.set(t, 10)
	for name, op := range map[string]func() error{
		"ver todos":       func() error { _, err := b.Svc.Budgets(ctx, b.leo); return err },
		"mudar o preço":   func() error { return b.Svc.SetPrice(ctx, b.leo, brl, false) },
		"remover o preço": func() error { return b.Svc.DeletePrice(ctx, b.leo) },
	} {
		if err := op(); !errors.Is(err, cp.ErrForbidden) {
			t.Errorf("%s: %v", name, err)
		}
	}
	for name, op := range map[string]func() error{
		"membro vê o do time":     func() error { _, err := b.Svc.TeamBudget(ctx, b.Ana, "t1"); return err },
		"maintainer muda o seu":   func() error { return b.Svc.SetTeamBudget(ctx, b.leo, "t1", amountOf(unit)) },
		"maintainer remove o seu": func() error { return b.Svc.DeleteTeamBudget(ctx, b.leo, "t1") },
		"time que não existe":     func() error { _, err := b.Svc.TeamBudget(ctx, b.Admin, "t9"); return err },
	} {
		if err := op(); !errors.Is(err, cp.ErrNotFound) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
