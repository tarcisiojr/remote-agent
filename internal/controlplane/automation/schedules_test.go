package automation_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"remote-agents/internal/agenttoken"
	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/automation"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/storetest"
	"remote-agents/internal/protocol"
)

func lastEvent(t *testing.T, a cptest.AutoEnv, id string) string {
	t.Helper()
	tr, err := a.Store.GetTrigger(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return tr.LastEvent
}

func TestAgendamentoInvalido(t *testing.T) {
	ctx := context.Background()
	a := cptest.SetupAuto(t, cptest.Accounts{Username: "ana"})
	for name, change := range map[string]func(*automation.ScheduleRequest){
		"sem nome":            func(r *automation.ScheduleRequest) { r.Name = " " },
		"sem instruções":      func(r *automation.ScheduleRequest) { r.Instructions = "" },
		"instruções enormes":  func(r *automation.ScheduleRequest) { r.Instructions = strings.Repeat("x", 9000) },
		"permissão":           func(r *automation.ScheduleRequest) { r.PermissionMode = "x" },
		"repositório":         func(r *automation.ScheduleRequest) { r.RepoURL = "file:///etc" },
		"blueprint":           func(r *automation.ScheduleRequest) { r.Blueprint = "nenhum" },
		"a cada segundo":      func(r *automation.ScheduleRequest) { r.Cron = "@every 1s" },
		"fuso na expressão":   func(r *automation.ScheduleRequest) { r.Cron = "TZ=UTC 0 9 * *" },
		"expressão":           func(r *automation.ScheduleRequest) { r.Cron = "0 99 * * *" },
		"frequente demais":    func(r *automation.ScheduleRequest) { r.Cron = "*/5 * * * *" },
		"colada só de vez":    func(r *automation.ScheduleRequest) { r.Cron = "0,1 9 * * 1" },
		"nunca acontece":      func(r *automation.ScheduleRequest) { r.Cron = "0 0 30 2 *" },
		"fuso desconhecido":   func(r *automation.ScheduleRequest) { r.TimeZone = "Marte/Olimpo" },
		"fuso do servidor":    func(r *automation.ScheduleRequest) { r.TimeZone = "Local" },
		"fuso em outro lugar": func(r *automation.ScheduleRequest) { r.TimeZone = "../etc/passwd" },
	} {
		req := cptest.ScheduleRequest()
		change(&req)
		if _, err := a.Auto.CreateSchedule(ctx, a.Ana, req); err == nil {
			t.Errorf("%s: deveria recusar", name)
		}
	}
	for range 30 {
		cptest.NewSchedule(t, a)
	}
	if _, err := a.Auto.CreateSchedule(ctx, a.Ana, cptest.ScheduleRequest()); !errors.Is(err, cp.ErrConflict) {
		t.Fatalf("limite por pessoa: %v", err)
	}
}

func TestSoODonoMexeNoAgendamento(t *testing.T) {
	ctx := context.Background()
	a := cptest.SetupAuto(t, cptest.Accounts{Username: "ana"})
	s := cptest.NewSchedule(t, a)
	zone, _ := time.LoadLocation("America/Sao_Paulo")
	if next := s.NextRunAt.In(zone); next.Hour() != 9 || next.Minute() != 0 {
		t.Fatalf("09:00 no fuso escolhido: %s", next)
	}
	// Não se mistura com os gatilhos, nem o contrário.
	tr, _ := cptest.NewTrigger(t, a)
	if list, _ := a.Auto.ListTriggers(ctx, a.Ana); len(list) != 1 || list[0].ID != tr.ID {
		t.Fatalf("gatilhos: %+v", list)
	}
	if list, _ := a.Auto.ListSchedules(ctx, a.Ana); len(list) != 1 || list[0].ID != s.ID {
		t.Fatalf("agendadas: %+v", list)
	}
	if err := a.Auto.RunSchedule(ctx, a.Ana, tr.ID); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("gatilho não é agendamento: %v", err)
	}
	if _, err := a.Auto.UpdateSchedule(ctx, a.Bia, s.ID, cptest.ScheduleRequest()); err == nil {
		t.Fatal("outra pessoa não altera")
	}
	if err := a.Auto.RunSchedule(ctx, a.Bia, s.ID); err == nil {
		t.Fatal("outra pessoa não executa")
	}
	req := cptest.ScheduleRequest()
	req.Cron = "errada"
	if _, err := a.Auto.UpdateSchedule(ctx, a.Ana, s.ID, req); !errors.Is(err, cp.ErrInvalidInput) {
		t.Fatalf("expressão errada: %v", err)
	}
	req = cptest.ScheduleRequest()
	req.Name, req.Paused = "Outro nome", true
	if got, err := a.Auto.UpdateSchedule(ctx, a.Ana, s.ID, req); err != nil || got.Name != "Outro nome" || got.NextRunAt != nil {
		t.Fatalf("pausar: %+v %v", got, err)
	}
	if err := a.Auto.RunDue(ctx, time.Now().AddDate(1, 0, 0)); err != nil || len(a.Sessions.Created) != 0 {
		t.Fatalf("pausada não roda: %v %v", err, a.Sessions.Created)
	}
	if err := a.Auto.DeleteTrigger(ctx, a.Ana, s.ID); err != nil {
		t.Fatal(err)
	}
}

func TestExecucoesUsamAMesmaSandboxEConversa(t *testing.T) {
	ctx := context.Background()
	a := cptest.SetupAuto(t, cptest.Accounts{Username: "ana"})
	s := cptest.NewSchedule(t, a)
	if err := a.Auto.RunDue(ctx, time.Now()); err != nil || len(a.Sessions.Created) != 0 {
		t.Fatalf("ainda não venceu: %v", err)
	}
	// Ficou dias sem rodar: executa uma vez só.
	later := time.Now().AddDate(0, 0, 10)
	for range 2 {
		if err := a.Auto.RunDue(ctx, later); err != nil {
			t.Fatal(err)
		}
		a.Auto.Wait()
	}
	if len(a.Sessions.Created) != 1 || len(a.Sessions.Inputs) != 0 || !strings.Contains(a.Sessions.Created[0], "atualize as dependências") {
		t.Fatalf("%v %v", a.Sessions.Created, a.Sessions.Inputs)
	}
	if got, _ := a.Store.GetTrigger(ctx, s.ID); !got.NextRunAt.After(later) {
		t.Fatalf("próxima: %v", got.NextRunAt)
	}
	// A seguinte continua a mesma conversa, na mesma sandbox.
	if err := a.Auto.RunSchedule(ctx, a.Ana, s.ID); err != nil {
		t.Fatal(err)
	}
	a.Auto.Wait()
	sbs, _ := a.Store.ListSandboxes(ctx, cp.OwnedBy(a.Ana.ID))
	if len(a.Sessions.Created) != 1 || len(a.Sessions.Inputs) != 1 || len(sbs) != 1 {
		t.Fatalf("%v %v %d", a.Sessions.Created, a.Sessions.Inputs, len(sbs))
	}
	// Se a sandbox foi apagada, começa outra.
	if err := a.Svc.Delete(ctx, a.Ana, sbs[0].ID); err != nil {
		t.Fatal(err)
	}
	a.Svc.Wait()
	if err := a.Auto.RunSchedule(ctx, a.Ana, s.ID); err != nil {
		t.Fatal(err)
	}
	a.Auto.Wait()
	if len(a.Sessions.Created) != 2 || lastEvent(t, a, s.ID) != "execução iniciada" {
		t.Fatalf("%v %s", a.Sessions.Created, lastEvent(t, a, s.ID))
	}
}

type busyLive struct {
	cp.LiveSource
	store cp.Store
	last  time.Time
	err   error
}

func (b *busyLive) List(ctx context.Context) ([]cp.LiveSandbox, error) {
	list, _ := cptest.LiveAll{Store: b.store}.List(ctx)
	for i := range list {
		tasks, _ := b.store.ListTasks(ctx, "")
		for _, task := range tasks {
			list[i].Sessions = append(list[i].Sessions, protocol.SessionInfo{Name: task.Session, LastActivity: b.last})
		}
	}
	return list, b.err
}

func TestExecucaoEmAndamentoNaoEInterrompida(t *testing.T) {
	ctx := context.Background()
	a := cptest.SetupAuto(t, cptest.Accounts{Username: "ana"})
	live := &busyLive{store: a.Store, last: time.Now()}
	a.Build(cp.Config{AgentKeys: agenttoken.Keys{Current: cptest.Key}, MaxPerUser: 5}, a.Store, a.Prov, live, nil)
	a.BuildAuto(a.Store, cptest.Accounts{Username: "ana"})
	auto := a.Auto
	s := cptest.NewSchedule(t, a)
	run := func() error {
		err := auto.RunSchedule(ctx, a.Ana, s.ID)
		auto.Wait()
		return err
	}
	if err := run(); err != nil {
		t.Fatal(err)
	}
	if err := run(); !errors.Is(err, automation.ErrBusy) {
		t.Fatalf("o agente está trabalhando: %v", err)
	}
	if err := auto.RunDue(ctx, time.Now().AddDate(0, 0, 10)); err != nil || !strings.Contains(lastEvent(t, a, s.ID), "em andamento") {
		t.Fatalf("%v %s", err, lastEvent(t, a, s.ID))
	}
	live.last = time.Now().Add(-time.Hour)
	if err := run(); err != nil {
		t.Fatalf("parado há tempo: %v", err)
	}
	live.last, live.err = time.Now(), errors.New("relay fora do ar")
	if err := run(); err != nil {
		t.Fatalf("sem saber, executa: %v", err)
	}
	// Ainda abrindo a sandbox.
	tasks, _ := a.Store.ListTasks(ctx, a.Ana.ID)
	_ = a.Store.UpdateTask(ctx, tasks[0].ID, "", "", cp.TaskStarting, "")
	if err := run(); !errors.Is(err, automation.ErrBusy) {
		t.Fatalf("preparando: %v", err)
	}
}

func TestFalhasDoAgendamentoAparecem(t *testing.T) {
	ctx := context.Background()
	a := cptest.SetupAuto(t, cptest.Accounts{Username: "ana"})
	s := cptest.NewSchedule(t, a)
	a.Sessions.CreateErr = errors.New("sem espaço")
	if err := a.Auto.RunSchedule(ctx, a.Ana, s.ID); err != nil {
		t.Fatal(err)
	}
	a.Auto.Wait()
	if got := lastEvent(t, a, s.ID); !strings.Contains(got, "sem espaço") {
		t.Fatalf("a pessoa precisa ver o motivo: %s", got)
	}

	db := storetest.NewFaulty(a.Store)
	a.BuildAuto(db, cptest.Accounts{Username: "ana"})
	auto := a.Auto
	later := time.Now().AddDate(0, 0, 10)
	for method, call := range map[string]func() error{
		"ListTriggers":     func() error { _, err := auto.CreateSchedule(ctx, a.Ana, cptest.ScheduleRequest()); return err },
		"CreateTrigger":    func() error { _, err := auto.CreateSchedule(ctx, a.Ana, cptest.ScheduleRequest()); return err },
		"UpdateSchedule":   func() error { _, err := auto.UpdateSchedule(ctx, a.Ana, s.ID, cptest.ScheduleRequest()); return err },
		"DueSchedules":     func() error { return auto.RunDue(ctx, later) },
		"AdvanceSchedule":  func() error { return auto.RunDue(ctx, later) },
		"FindTaskByBranch": func() error { return auto.RunSchedule(ctx, a.Ana, s.ID) },
		"UpdateTask":       func() error { return auto.RunSchedule(ctx, a.Ana, s.ID) },
	} {
		db.Fail(method)
		if err := call(); err == nil {
			t.Errorf("%s: deveria falhar", method)
		}
	}
	db.Fail("CreateTask")
	if err := auto.RunSchedule(ctx, a.Ana, cptest.NewSchedule(t, a).ID); err == nil {
		t.Error("CreateTask: deveria falhar")
	}
}

func TestPromptDaExecucao(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	tr := cp.Trigger{Name: "Ronda", TimeZone: "America/Sao_Paulo", Instructions: "veja os logs"}
	got := automation.SchedulePrompt(tr, "agent/agenda-1", now)
	if !strings.Contains(got, "20/12/2026 09:00") || !strings.Contains(got, "veja os logs") || strings.Contains(got, "merge request") {
		t.Fatalf("sem repositório: %s", got)
	}
	tr.RepoURL = "https://gitlab.com/g/p"
	if got := automation.SchedulePrompt(tr, "agent/agenda-1", now); !strings.Contains(got, "agent/agenda-1-20261220-0900") {
		t.Fatalf("com repositório: %s", got)
	}
}
