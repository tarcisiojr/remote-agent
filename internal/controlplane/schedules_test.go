package controlplane_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/storetest"
	"remote-agents/internal/protocol"
)

func scheduleReq() cp.ScheduleRequest {
	return cp.ScheduleRequest{
		Name: "Dependências", RepoURL: "https://gitlab.com/grupo/api.git", Blueprint: "linux-claude",
		Instructions: "atualize as dependências", Cron: "0 9 * * 1-5", TimeZone: "America/Sao_Paulo",
	}
}

func newSchedule(t *testing.T, a autoEnv) cp.Trigger {
	t.Helper()
	s, err := a.auto.CreateSchedule(context.Background(), a.ana, scheduleReq())
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func lastEvent(t *testing.T, a autoEnv, id string) string {
	t.Helper()
	tr, err := a.store.GetTrigger(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return tr.LastEvent
}

func TestAgendamentoInvalido(t *testing.T) {
	ctx := context.Background()
	a := setupAuto(t, fakeAccounts{username: "ana"})
	for name, change := range map[string]func(*cp.ScheduleRequest){
		"sem nome":            func(r *cp.ScheduleRequest) { r.Name = " " },
		"sem instruções":      func(r *cp.ScheduleRequest) { r.Instructions = "" },
		"instruções enormes":  func(r *cp.ScheduleRequest) { r.Instructions = strings.Repeat("x", 9000) },
		"permissão":           func(r *cp.ScheduleRequest) { r.PermissionMode = "x" },
		"repositório":         func(r *cp.ScheduleRequest) { r.RepoURL = "file:///etc" },
		"blueprint":           func(r *cp.ScheduleRequest) { r.Blueprint = "nenhum" },
		"a cada segundo":      func(r *cp.ScheduleRequest) { r.Cron = "@every 1s" },
		"fuso na expressão":   func(r *cp.ScheduleRequest) { r.Cron = "TZ=UTC 0 9 * *" },
		"expressão":           func(r *cp.ScheduleRequest) { r.Cron = "0 99 * * *" },
		"frequente demais":    func(r *cp.ScheduleRequest) { r.Cron = "*/5 * * * *" },
		"colada só de vez":    func(r *cp.ScheduleRequest) { r.Cron = "0,1 9 * * 1" },
		"nunca acontece":      func(r *cp.ScheduleRequest) { r.Cron = "0 0 30 2 *" },
		"fuso desconhecido":   func(r *cp.ScheduleRequest) { r.TimeZone = "Marte/Olimpo" },
		"fuso do servidor":    func(r *cp.ScheduleRequest) { r.TimeZone = "Local" },
		"fuso em outro lugar": func(r *cp.ScheduleRequest) { r.TimeZone = "../etc/passwd" },
	} {
		req := scheduleReq()
		change(&req)
		if _, err := a.auto.CreateSchedule(ctx, a.ana, req); err == nil {
			t.Errorf("%s: deveria recusar", name)
		}
	}
	for range 30 {
		newSchedule(t, a)
	}
	if _, err := a.auto.CreateSchedule(ctx, a.ana, scheduleReq()); !errors.Is(err, cp.ErrConflict) {
		t.Fatalf("limite por pessoa: %v", err)
	}
}

func TestSoODonoMexeNoAgendamento(t *testing.T) {
	ctx := context.Background()
	a := setupAuto(t, fakeAccounts{username: "ana"})
	s := newSchedule(t, a)
	zone, _ := time.LoadLocation("America/Sao_Paulo")
	if next := s.NextRunAt.In(zone); next.Hour() != 9 || next.Minute() != 0 {
		t.Fatalf("09:00 no fuso escolhido: %s", next)
	}
	// Não se mistura com os gatilhos, nem o contrário.
	tr, _ := newTrigger(t, a)
	if list, _ := a.auto.ListTriggers(ctx, a.ana); len(list) != 1 || list[0].ID != tr.ID {
		t.Fatalf("gatilhos: %+v", list)
	}
	if list, _ := a.auto.ListSchedules(ctx, a.ana); len(list) != 1 || list[0].ID != s.ID {
		t.Fatalf("agendadas: %+v", list)
	}
	if err := a.auto.RunSchedule(ctx, a.ana, tr.ID); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("gatilho não é agendamento: %v", err)
	}
	if _, err := a.auto.UpdateSchedule(ctx, a.bia, s.ID, scheduleReq()); err == nil {
		t.Fatal("outra pessoa não altera")
	}
	if err := a.auto.RunSchedule(ctx, a.bia, s.ID); err == nil {
		t.Fatal("outra pessoa não executa")
	}
	req := scheduleReq()
	req.Cron = "errada"
	if _, err := a.auto.UpdateSchedule(ctx, a.ana, s.ID, req); !errors.Is(err, cp.ErrInvalidInput) {
		t.Fatalf("expressão errada: %v", err)
	}
	req = scheduleReq()
	req.Name, req.Paused = "Outro nome", true
	if got, err := a.auto.UpdateSchedule(ctx, a.ana, s.ID, req); err != nil || got.Name != "Outro nome" || got.NextRunAt != nil {
		t.Fatalf("pausar: %+v %v", got, err)
	}
	if err := a.auto.RunDue(ctx, time.Now().AddDate(1, 0, 0)); err != nil || len(a.sessions.created) != 0 {
		t.Fatalf("pausada não roda: %v %v", err, a.sessions.created)
	}
	if err := a.auto.DeleteTrigger(ctx, a.ana, s.ID); err != nil {
		t.Fatal(err)
	}
}

func TestExecucoesUsamAMesmaSandboxEConversa(t *testing.T) {
	ctx := context.Background()
	a := setupAuto(t, fakeAccounts{username: "ana"})
	s := newSchedule(t, a)
	if err := a.auto.RunDue(ctx, time.Now()); err != nil || len(a.sessions.created) != 0 {
		t.Fatalf("ainda não venceu: %v", err)
	}
	// Ficou dias sem rodar: executa uma vez só.
	later := time.Now().AddDate(0, 0, 10)
	for range 2 {
		if err := a.auto.RunDue(ctx, later); err != nil {
			t.Fatal(err)
		}
		a.auto.Wait()
	}
	if len(a.sessions.created) != 1 || len(a.sessions.inputs) != 0 || !strings.Contains(a.sessions.created[0], "atualize as dependências") {
		t.Fatalf("%v %v", a.sessions.created, a.sessions.inputs)
	}
	if got, _ := a.store.GetTrigger(ctx, s.ID); !got.NextRunAt.After(later) {
		t.Fatalf("próxima: %v", got.NextRunAt)
	}
	// A seguinte continua a mesma conversa, na mesma sandbox.
	if err := a.auto.RunSchedule(ctx, a.ana, s.ID); err != nil {
		t.Fatal(err)
	}
	a.auto.Wait()
	sbs, _ := a.store.ListSandboxes(ctx, a.ana.ID)
	if len(a.sessions.created) != 1 || len(a.sessions.inputs) != 1 || len(sbs) != 1 {
		t.Fatalf("%v %v %d", a.sessions.created, a.sessions.inputs, len(sbs))
	}
	// Se a sandbox foi apagada, começa outra.
	if err := a.svc.Delete(ctx, a.ana, sbs[0].ID); err != nil {
		t.Fatal(err)
	}
	a.svc.Wait()
	if err := a.auto.RunSchedule(ctx, a.ana, s.ID); err != nil {
		t.Fatal(err)
	}
	a.auto.Wait()
	if len(a.sessions.created) != 2 || lastEvent(t, a, s.ID) != "execução iniciada" {
		t.Fatalf("%v %s", a.sessions.created, lastEvent(t, a, s.ID))
	}
}

type busyLive struct {
	cp.LiveSource
	store cp.Store
	last  time.Time
	err   error
}

func (b *busyLive) List(ctx context.Context) ([]cp.LiveSandbox, error) {
	list, _ := liveAll{store: b.store}.List(ctx)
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
	a := setupAuto(t, fakeAccounts{username: "ana"})
	live := &busyLive{store: a.store, last: time.Now()}
	svc := cp.NewService(cp.Config{AgentKey: key, MaxPerUser: 5}, a.store, a.prov, live, nil, builtin, quietLog())
	auto := cp.NewAutomation(svc, a.store, a.sessions, fakeAccounts{username: "ana"}, clients(a.commenter), quietLog())
	auto.PollInterval, auto.ReadyTimeout, auto.SettleTime = 5*time.Millisecond, 2*time.Second, 0
	a.auto = auto
	s := newSchedule(t, a)
	run := func() error {
		err := auto.RunSchedule(ctx, a.ana, s.ID)
		auto.Wait()
		return err
	}
	if err := run(); err != nil {
		t.Fatal(err)
	}
	if err := run(); !errors.Is(err, cp.ErrBusy) {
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
	tasks, _ := a.store.ListTasks(ctx, a.ana.ID)
	_ = a.store.UpdateTask(ctx, tasks[0].ID, "", "", cp.TaskStarting, "")
	if err := run(); !errors.Is(err, cp.ErrBusy) {
		t.Fatalf("preparando: %v", err)
	}
}

func TestFalhasDoAgendamentoAparecem(t *testing.T) {
	ctx := context.Background()
	a := setupAuto(t, fakeAccounts{username: "ana"})
	s := newSchedule(t, a)
	a.sessions.createErr = errors.New("sem espaço")
	if err := a.auto.RunSchedule(ctx, a.ana, s.ID); err != nil {
		t.Fatal(err)
	}
	a.auto.Wait()
	if got := lastEvent(t, a, s.ID); !strings.Contains(got, "sem espaço") {
		t.Fatalf("a pessoa precisa ver o motivo: %s", got)
	}

	db := storetest.NewFaulty(a.store)
	auto := cp.NewAutomation(a.svc, db, a.sessions, fakeAccounts{username: "ana"}, clients(a.commenter), quietLog())
	later := time.Now().AddDate(0, 0, 10)
	for method, call := range map[string]func() error{
		"ListTriggers":     func() error { _, err := auto.CreateSchedule(ctx, a.ana, scheduleReq()); return err },
		"CreateTrigger":    func() error { _, err := auto.CreateSchedule(ctx, a.ana, scheduleReq()); return err },
		"UpdateSchedule":   func() error { _, err := auto.UpdateSchedule(ctx, a.ana, s.ID, scheduleReq()); return err },
		"DueSchedules":     func() error { return auto.RunDue(ctx, later) },
		"AdvanceSchedule":  func() error { return auto.RunDue(ctx, later) },
		"FindTaskByBranch": func() error { return auto.RunSchedule(ctx, a.ana, s.ID) },
		"UpdateTask":       func() error { return auto.RunSchedule(ctx, a.ana, s.ID) },
	} {
		db.Fail(method)
		if err := call(); err == nil {
			t.Errorf("%s: deveria falhar", method)
		}
	}
	db.Fail("CreateTask")
	if err := auto.RunSchedule(ctx, a.ana, newSchedule(t, a).ID); err == nil {
		t.Error("CreateTask: deveria falhar")
	}
}

func TestPromptDaExecucao(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	tr := cp.Trigger{Name: "Ronda", TimeZone: "America/Sao_Paulo", Instructions: "veja os logs"}
	got := cp.SchedulePrompt(tr, "agent/agenda-1", now)
	if !strings.Contains(got, "20/12/2026 09:00") || !strings.Contains(got, "veja os logs") || strings.Contains(got, "merge request") {
		t.Fatalf("sem repositório: %s", got)
	}
	tr.RepoURL = "https://gitlab.com/g/p"
	if got := cp.SchedulePrompt(tr, "agent/agenda-1", now); !strings.Contains(got, "agent/agenda-1-20261220-0900") {
		t.Fatalf("com repositório: %s", got)
	}
}
