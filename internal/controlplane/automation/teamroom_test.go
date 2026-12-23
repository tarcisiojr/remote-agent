package automation_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"remote-agents/internal/agenttoken"
	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/automation"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/storetest"
	"remote-agents/internal/controlplane/toolhook"
)

// spent responde que o time t1 gastou hours vCPU·h no mês.
type spent struct {
	cp.Store
	hours float64
	fail  bool

	mu      sync.Mutex
	reasons []string // de cada espera
	sums    int      // quantas vezes o gasto foi somado
}

func (s *spent) WaitTask(ctx context.Context, id string, w cp.Wait) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reasons = append(s.reasons, w.Reason)
	return s.Store.WaitTask(ctx, id, w)
}

func (s *spent) TeamsTime(context.Context, time.Time, time.Time) (map[string]cp.UsageTime, error) {
	s.mu.Lock()
	s.sums++
	s.mu.Unlock()
	if s.fail {
		return nil, storetest.ErrInjected
	}
	return map[string]cp.UsageTime{"t1": {Seconds: s.hours * 3600, CPUSeconds: s.hours * 3600}}, nil
}

// teamAuto tem um gatilho da Ana no time t1. A vCPU·h custa 1 BRL.
func teamAuto(t *testing.T) (cptest.AutoEnv, *spent, cp.Trigger) {
	t.Helper()
	a := cptest.SetupAuto(t, cptest.Accounts{Username: "ana"})
	db := &spent{Store: a.Store}
	a.Build(cp.Config{AgentKeys: agenttoken.Keys{Current: cptest.Key}, MaxPerUser: 9}, db, a.Prov, cptest.LiveAll{Store: a.Store}, nil)
	a.BuildAuto(db, cptest.Accounts{Username: "ana"})
	a.Svc.UseClock(func() time.Time { return time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC) })
	a.Team(t, "t1", map[*cp.User]cp.TeamRole{&a.Ana: cp.TeamMaintainer})
	if err := a.Store.SetUsagePrice(context.Background(), &cp.Price{Currency: "BRL", CPUHour: 1_000_000, TimeZone: "UTC"}); err != nil {
		t.Fatal(err)
	}
	tr, _ := cptest.NewTrigger(t, a)
	return a, db, inTeam(t, a, tr)
}

// inTeam põe o gatilho no time t1.
func inTeam(t *testing.T, a cptest.AutoEnv, tr cp.Trigger) cp.Trigger {
	t.Helper()
	tr.TeamID = "t1"
	if err := a.Store.DeleteTrigger(context.Background(), tr.ID); err != nil {
		t.Fatal(err)
	}
	if err := a.Store.CreateTrigger(context.Background(), tr); err != nil {
		t.Fatal(err)
	}
	return tr
}

func give(t *testing.T, a cptest.AutoEnv, b cp.TeamBudget) {
	t.Helper()
	b.TeamID = "t1"
	if err := storetest.GiveBudget(a.Store, b); err != nil {
		t.Fatal(err)
	}
}

var tenBlocking = cp.TeamBudget{Amount: 10_000_000, Block: true}

const noBudget = "esperando o orçamento do time: volta em 1º de janeiro, ou quando a administração aumentar"

func TestTarefaEsperaAVerbaDoTime(t *testing.T) {
	a, db, tr := teamAuto(t)
	give(t, a, tenBlocking)
	db.hours = 10
	task := start(t, a, tr, 7)
	if task.State != cp.TaskWaiting || task.Detail != noBudget || task.SandboxID != "" {
		t.Fatalf("%+v", task)
	}
	for range 3 {
		next(t, a)
	}
	if got := settled(t, a, tr, 7); got.State != cp.TaskWaiting {
		t.Fatalf("continua esperando: %+v", got)
	}
	// Um comentário só, sem valores nem o nome do time: a issue pode ser pública.
	if got := a.Commenter.Comments; len(got) != 1 || !strings.Contains(got[0], "está na fila") || strings.Contains(got[0], "t1") || strings.Contains(got[0], "orçamento") {
		t.Fatalf("na issue: %q", got)
	}
	// O que é pessoal da mesma pessoa não espera pelo time.
	mine, _ := cptest.NewTrigger(t, a)
	if got := start(t, a, mine, 8); got.State != cp.TaskRunning {
		t.Errorf("fora do time: %+v", got)
	}
	give(t, a, cp.TeamBudget{Amount: 11_000_000, Block: true})
	next(t, a)
	if got := settled(t, a, tr, 7); got.State != cp.TaskRunning || got.SandboxID == "" {
		t.Errorf("com mais verba, começa: %+v", got)
	}
}

func TestTimeCheioNaoSeguraATarefaDeOutro(t *testing.T) {
	a, _, tr := teamAuto(t)
	give(t, a, cp.TeamBudget{Running: 1})
	first := start(t, a, tr, 1)
	held := start(t, a, tr, 2)
	if held.State != cp.TaskWaiting || held.Detail != "esperando uma vaga no time: o limite dele é de 1 sandbox ligada ao mesmo tempo" {
		t.Fatalf("%+v", held)
	}
	mine, _ := cptest.NewTrigger(t, a)
	if err := a.Store.CreateTask(context.Background(), cp.Task{ID: "tsk-minha", TriggerID: mine.ID, OwnerID: a.Ana.ID, Project: "grupo/api", IssueIID: 3, Branch: "b", State: cp.TaskStarting}); err != nil {
		t.Fatal(err)
	}
	if err := a.Store.WaitTask(context.Background(), "tsk-minha", cp.Wait{Pending: "faça", Detail: "sem vaga"}); err != nil {
		t.Fatal(err)
	}
	next(t, a) // a do time vem antes na fila, mas não a segura
	if got := settled(t, a, mine, 3); got.State != cp.TaskRunning {
		t.Errorf("a pessoal começa: %+v", got)
	}
	if got := settled(t, a, tr, 2); got.State != cp.TaskWaiting {
		t.Errorf("a do time espera: %+v", got)
	}
	suspend(t, a, first.SandboxID)
	next(t, a)
	if got := settled(t, a, tr, 2); got.State != cp.TaskRunning {
		t.Errorf("com a vaga, começa: %+v", got)
	}
}

func TestMotivoDaEsperaMudaComOTime(t *testing.T) {
	a, db, tr := teamAuto(t)
	give(t, a, cp.TeamBudget{Running: 1})
	start(t, a, tr, 1)
	start(t, a, tr, 2)
	b := tenBlocking
	b.Running = 1
	give(t, a, b)
	db.hours = 10
	before := len(a.Commenter.Comments)
	for range 2 {
		next(t, a)
	}
	if got := settled(t, a, tr, 2); got.State != cp.TaskWaiting || got.Detail != noBudget {
		t.Fatalf("%+v", got)
	}
	if got := a.Commenter.Comments; len(got) != before+1 {
		t.Errorf("conta uma vez que virou espera por verba: %q", got)
	}
}

// Uma pessoa retoma sem verba; o comentário na issue, que retoma pela automação, espera.
func TestComentarioEsperaAVerbaEAPessoaRetoma(t *testing.T) {
	ctx := context.Background()
	a, db, tr := teamAuto(t)
	give(t, a, tenBlocking)
	task := start(t, a, tr, 7)
	suspend(t, a, task.SandboxID)
	db.hours = 10
	a.Sessions.InputErr = errors.New("sandbox não conectada")
	before := len(a.Commenter.Comments)
	if err := a.Auto.HandleNote(ctx, tr, automation.NoteInput{Project: "grupo/api", IssueIID: 7, Author: "ana", Body: "continue"}); err != nil {
		t.Fatal(err)
	}
	got := settled(t, a, tr, 7)
	if got.State != cp.TaskWaiting || got.Detail != noBudget || !strings.Contains(got.Pending, "continue") {
		t.Fatalf("%+v", got)
	}
	if got := a.Commenter.Comments[before:]; len(got) != 1 || !strings.Contains(got[0], "está na fila") {
		t.Errorf("a issue recebe um comentário só: %q", got)
	}
	if err := a.Auto.HandleNote(ctx, tr, automation.NoteInput{Project: "grupo/api", IssueIID: 7, Author: "ana", Body: "e mais isto"}); err != nil {
		t.Fatal(err)
	}
	got = settled(t, a, tr, 7)
	if c := a.Commenter.Comments[before:]; !strings.Contains(got.Pending, "e mais isto") || len(c) != 2 || !strings.Contains(c[1], "Recebido. A tarefa está na fila") {
		t.Errorf("o que chega na espera é guardado e respondido: %+v %q", got, c)
	}
	if _, err := a.Svc.Resume(ctx, a.Ana, task.SandboxID); err != nil {
		t.Fatalf("a pessoa retoma: %v", err)
	}
	cptest.WaitState(t, a.Env, task.SandboxID, cp.StateRunning)
	a.Sessions.InputErr = nil
	next(t, a)
	if got := settled(t, a, tr, 7); got.State != cp.TaskRunning || got.SandboxID != task.SandboxID {
		t.Errorf("ligada pela pessoa, a tarefa continua nela: %+v", got)
	}
}

func TestReservaRespeitaOTime(t *testing.T) {
	for name, c := range map[string]struct {
		budget cp.TeamBudget
		want   int
	}{
		"sem limite": {cp.TeamBudget{}, 2}, "a quota deixa uma vaga livre": {cp.TeamBudget{Running: 2}, 1}, "sem verba": {tenBlocking, 0},
	} {
		t.Run(name, func(t *testing.T) {
			a, db, tr := teamAuto(t)
			db.hours = 10
			give(t, a, c.budget)
			setWarm(t, a, tr.ID, 2)
			if err := a.Auto.KeepWarm(context.Background()); err != nil {
				t.Fatalf("a falta de lugar não é erro: %v", err)
			}
			if got := pooled(t, a, tr.ID); len(got) != c.want {
				t.Errorf("%d reservas, esperado %d", len(got), c.want)
			}
		})
	}
}

// Uma reserva cede o lugar quando as pessoas do time precisam dele.
func TestReservaCedeALugarNoTime(t *testing.T) {
	a, _, tr := teamAuto(t)
	give(t, a, cp.TeamBudget{Running: 2})
	setWarm(t, a, tr.ID, 1)
	keep := func() int {
		t.Helper()
		if err := a.Auto.KeepWarm(context.Background()); err != nil {
			t.Fatal(err)
		}
		return len(slices.DeleteFunc(pooled(t, a, tr.ID), func(sb cp.Sandbox) bool { return !sb.State.On() }))
	}
	if n := keep(); n != 1 {
		t.Fatalf("%d reservas", n)
	}
	for range 2 {
		sb, err := a.Svc.CreateSandbox(context.Background(), a.Ana, cp.CreateSandboxRequest{Blueprint: "linux-claude", TeamID: "t1"})
		if err != nil {
			t.Fatalf("a reserva não toma a vaga de ninguém: %v", err)
		}
		cptest.WaitState(t, a.Env, sb.ID, cp.StateRunning)
	}
	if n := keep(); n != 0 {
		t.Errorf("a reserva cede a vaga: %d", n)
	}
}

func TestAlertaEAgendamentoSemVerbaSaoPulados(t *testing.T) {
	ctx := context.Background()
	a, db, _ := teamAuto(t)
	tool, _ := newTool(t, a, "")
	tool = inTeam(t, a, tool)
	schedule := inTeam(t, a, cptest.NewSchedule(t, a))
	give(t, a, tenBlocking)
	db.hours = 10

	var reached *cp.TeamBudgetError
	if _, err := a.Auto.StartEventTask(ctx, tool, toolhook.Event{Key: "k1", Title: "CPU alta"}); !errors.As(err, &reached) {
		t.Errorf("alerta: %v", err)
	}
	if err := a.Auto.RunSchedule(ctx, a.Ana, schedule.ID); !errors.As(err, &reached) {
		t.Errorf("executar agora diz por quê: %v", err)
	}
	if err := a.Auto.RunDue(ctx, schedule.NextRunAt.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	got, err := a.Store.GetTrigger(ctx, schedule.ID)
	if err != nil || !strings.Contains(got.LastEvent, "não executou: o time t1 atingiu o orçamento de dezembro") {
		t.Errorf("o motivo fica no gatilho: %+v %v", got, err)
	}
	if sbs, _ := a.Store.ListSandboxes(ctx, cp.Everything); len(sbs) != 0 {
		t.Errorf("nada foi criado: %+v", sbs)
	}
	// Na sandbox que já está ligada, o agendamento roda.
	db.hours = 0
	if err := a.Auto.RunSchedule(ctx, a.Ana, schedule.ID); err != nil {
		t.Fatal(err)
	}
	a.Auto.Wait()
	a.Svc.Wait()
	db.hours = 10
	if err := a.Auto.RunSchedule(ctx, a.Ana, schedule.ID); errors.As(err, &reached) {
		t.Errorf("com a sandbox ligada, não liga nada novo: %v", err)
	}
	a.Auto.Wait()
	a.Svc.Wait()
}

func TestWebhookDeAlertaSemVerbaEhIgnorado(t *testing.T) {
	a, db, _ := teamAuto(t)
	tool, secret := newTool(t, a, "")
	tool = inTeam(t, a, tool)
	give(t, a, tenBlocking)
	db.hours = 10
	body := []byte(`{"status":"firing","groupKey":"g1","title":"CPU alta","alerts":[{"status":"firing"}]}`)
	out, err := a.Auto.ReceiveTool(context.Background(), tool.ID, body, secret, "")
	if err != nil || out.TaskID != "" || out.Result != "ignorado: o time atingiu o orçamento de dezembro" {
		t.Errorf("%+v %v", out, err)
	}
}

// blind dá uma volta na fila sem conseguir somar o gasto.
func blind(t *testing.T, a cptest.AutoEnv, db *spent) {
	t.Helper()
	db.fail = true
	if err := a.Auto.StartWaiting(context.Background()); !errors.Is(err, storetest.ErrInjected) {
		t.Errorf("a rotina diz que não conseguiu somar: %v", err)
	}
	a.Auto.Wait()
	a.Svc.Wait()
	db.fail = false
}

// Quem espera a verba não sai da fila só porque a soma falhou, e o aviso não se repete.
func TestSomaQueFalhaNaoRepeteOAviso(t *testing.T) {
	a, db, tr := teamAuto(t)
	told := &notices{}
	a.Svc.UseNotifier(told, "")
	give(t, a, tenBlocking)
	db.hours = 10
	start(t, a, tr, 7)
	for range 3 {
		blind(t, a, db)
		if got := settled(t, a, tr, 7); got.State != cp.TaskWaiting || got.Detail != noBudget {
			t.Fatalf("fica na fila: %+v", got)
		}
		next(t, a)
	}
	if c, n := a.Commenter.Comments, told.about("em espera"); len(c) != 1 || n != 1 {
		t.Errorf("um comentário e um aviso: %q e %d", c, n)
	}
}

// Com o time também cheio, a verba que vai e volta não conta tudo de novo.
func TestQuotaCheiaEVerbaAtingidaContamUmaVez(t *testing.T) {
	a, db, tr := teamAuto(t)
	give(t, a, cp.TeamBudget{Running: 1})
	start(t, a, tr, 1)
	start(t, a, tr, 2)
	b := tenBlocking
	b.Running = 1
	give(t, a, b)
	db.hours = 10
	before := len(a.Commenter.Comments)
	for range 3 {
		next(t, a)
		blind(t, a, db)
		db.hours = 0
		next(t, a) // a verba voltou, e falta a vaga
		db.hours = 10
	}
	if got := a.Commenter.Comments; len(got) != before+1 {
		t.Errorf("um só: %q", got[before:])
	}
	start(t, a, tr, 3)
	if got := db.reasons; !slices.Equal(got, []string{cp.ReasonTeamLimit, cp.ReasonTeamBudget}) {
		t.Errorf("o motivo de cada espera: %q", got)
	}
}

// Um motivo, ou um time, não cala o outro na fila do quadro.
func TestCadaMotivoDaFilaDoQuadroAvisa(t *testing.T) {
	ctx := context.Background()
	f := gitlabFlow(t)
	f.Team(t, "t1", map[*cp.User]cp.TeamRole{&f.Ana: cp.TeamMaintainer})
	inTeam(t, f.AutoEnv, f.trigger)
	f.save(automation.FlowRequest{BoardID: "1", Stages: allStages})
	told := &notices{}
	f.Svc.UseNotifier(told, "")
	oneRunning(t, f.AutoEnv)
	cptest.RunningSandbox(t, f.Env)
	f.drag(1, colQueue, "ana")
	next(t, f.AutoEnv)
	next(t, f.AutoEnv)
	if n := told.about("em espera"); n != 1 {
		t.Fatalf("o limite da pessoa, uma vez: %d", n)
	}
	l := f.Svc.DefaultLimits()
	if err := f.Store.SetLimits(ctx, &l); err != nil {
		t.Fatal(err)
	}
	sb, err := f.Svc.CreateSandbox(ctx, f.Ana, cp.CreateSandboxRequest{Blueprint: "linux-claude", TeamID: "t1"})
	if err != nil {
		t.Fatal(err)
	}
	cptest.WaitState(t, f.Env, sb.ID, cp.StateRunning)
	give(t, f.AutoEnv, cp.TeamBudget{Running: 1})
	next(t, f.AutoEnv)
	next(t, f.AutoEnv)
	if n := told.about("em espera"); n != 2 {
		t.Errorf("o do time também avisa, uma vez: %d", n)
	}
}
