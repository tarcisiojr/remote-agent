package automation_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"remote-agents/internal/adapter"
	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/automation"
	"remote-agents/internal/controlplane/cptest"
)

// audited são os registros da ação, do mais recente para o mais antigo.
func audited(t *testing.T, a cptest.AutoEnv, action string) []cp.AuditEntry {
	t.Helper()
	list, err := a.Store.PageAudit(context.Background(), cp.PageQuery{Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	return slices.DeleteFunc(list, func(e cp.AuditEntry) bool { return e.Action != action })
}

// scheduleOf é um agendamento da Ana no time "web", que o Leo mantém.
func scheduleOf(t *testing.T, edit bool) (cptest.AutoEnv, cp.User, cp.Trigger, automation.ScheduleRequest) {
	t.Helper()
	a := cptest.SetupAuto(t, cptest.Accounts{Username: "ana"})
	a.MaintainersEdit(t, edit)
	leo := a.Person(t, "leo", cp.RoleDev)
	a.Team(t, "web", map[*cp.User]cp.TeamRole{&a.Ana: cp.TeamMember, &leo: cp.TeamMaintainer})
	req := cptest.ScheduleRequest()
	req.TeamID = "web"
	s, err := a.Auto.CreateSchedule(context.Background(), a.Ana, req)
	if err != nil {
		t.Fatal(err)
	}
	return a, leo, s, req
}

// De fábrica, o maintainer apaga o que é do time, mas não faz agentes agirem
// com a conta dos outros.
func TestMaintainerSemEdicaoSoApaga(t *testing.T) {
	ctx := context.Background()
	a := cptest.SetupAuto(t, cptest.Accounts{Username: "ana"})
	leo := a.Person(t, "leo", cp.RoleDev)
	a.Team(t, "web", map[*cp.User]cp.TeamRole{&a.Ana: cp.TeamMember, &leo: cp.TeamMaintainer})
	req := cptest.ScheduleRequest()
	req.TeamID = "web"
	s, err := a.Auto.CreateSchedule(ctx, a.Ana, req)
	if err != nil {
		t.Fatal(err)
	}
	tr, _, err := a.Auto.CreateTrigger(ctx, a.Ana, automation.CreateTriggerRequest{RepoURL: "https://gitlab.com/grupo/api.git", Blueprint: "linux-claude", TeamID: "web"})
	if err != nil {
		t.Fatal(err)
	}
	text := "x"
	if _, err := a.Auto.UpdateSchedule(ctx, leo, s.ID, req); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("altera o agendamento: %v", err)
	}
	if err := a.Auto.RunSchedule(ctx, leo, s.ID); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("executa: %v", err)
	}
	if _, err := a.Auto.UpdateTrigger(ctx, leo, tr.ID, automation.TriggerPatch{Instructions: &text}); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("altera o gatilho: %v", err)
	}
	for _, id := range []string{s.ID, tr.ID} {
		if err := a.Auto.DeleteTrigger(ctx, leo, id); err != nil {
			t.Errorf("apaga: %v", err)
		}
	}
}

// Com a edição ligada, o que a conta da dona clona e executa segue com ela.
func TestMaintainerNaoTrocaOQueRodaComAContaDaDona(t *testing.T) {
	ctx := context.Background()
	a, leo, s, req := scheduleOf(t, true)
	for name, change := range map[string]func(*automation.ScheduleRequest){
		"repositório":       func(r *automation.ScheduleRequest) { r.RepoURL = "https://gitlab.com/ana/privado.git" },
		"blueprint":         func(r *automation.ScheduleRequest) { r.Blueprint = cp.AutoBlueprint },
		"modo de permissão": func(r *automation.ScheduleRequest) { r.PermissionMode = adapter.ModeDefault },
		"time":              func(r *automation.ScheduleRequest) { r.TeamID = "" },
		"repositório vazio": func(r *automation.ScheduleRequest) { r.RepoURL = "" },
		"blueprint alheio":  func(r *automation.ScheduleRequest) { r.Blueprint = "nao-existe" },
		"modo desconhecido": func(r *automation.ScheduleRequest) { r.PermissionMode = "outro" },
	} {
		changed := req
		change(&changed)
		if _, err := a.Auto.UpdateSchedule(ctx, leo, s.ID, changed); !errors.Is(err, cp.ErrNotFound) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if now, _ := a.Store.GetTrigger(ctx, s.ID); now.RepoURL != req.RepoURL || now.Blueprint != req.Blueprint || now.TeamID != "web" {
		t.Errorf("mudou mesmo assim: %+v", now)
	}
	req.Instructions = "outra coisa"
	if got, err := a.Auto.UpdateSchedule(ctx, leo, s.ID, req); err != nil || got.Instructions != "outra coisa" {
		t.Errorf("as instruções podem: %+v %v", got, err)
	}
	// Com o modo omitido, continua o que a dona escolheu.
	req.PermissionMode = adapter.ModeDefault
	if _, err := a.Auto.UpdateSchedule(ctx, a.Ana, s.ID, req); err != nil {
		t.Fatal(err)
	}
	req.PermissionMode = ""
	if _, err := a.Auto.UpdateSchedule(ctx, leo, s.ID, req); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("omitir o modo volta ao autônomo, e isso é da dona: %v", err)
	}
}

// O time novo leva as sandboxes do agendamento, e com elas o que o dono mostra a outras
// pessoas: isso é conferido na hora, e só quando o time muda.
func TestTrocarOTimeConfereOQueASandboxMostra(t *testing.T) {
	ctx := context.Background()
	a, _, s, req := scheduleOf(t, true)
	checked := 0
	a.Auto.TeamChanged = func(context.Context) { checked++ }
	req.Instructions = "outra coisa"
	if _, err := a.Auto.UpdateSchedule(ctx, a.Ana, s.ID, req); err != nil || checked != 0 {
		t.Fatalf("no mesmo time: %d conferências, %v", checked, err)
	}
	req.TeamID = ""
	if _, err := a.Auto.UpdateSchedule(ctx, a.Ana, s.ID, req); err != nil || checked != 1 {
		t.Errorf("fora do time: %d conferências, %v", checked, err)
	}
}

func TestAuditoriaDizQuemPediuAExecucao(t *testing.T) {
	ctx := context.Background()
	a, leo, s, req := scheduleOf(t, true)
	if _, err := a.Auto.UpdateSchedule(ctx, leo, s.ID, req); err != nil {
		t.Fatal(err)
	}
	if got := audited(t, a, "schedule.update"); len(got) != 1 || got[0].ActorID != leo.ID ||
		!strings.Contains(got[0].Detail, req.RepoURL) || !strings.Contains(got[0].Detail, req.Blueprint) {
		t.Errorf("alteração: %+v", got)
	}
	if err := a.Auto.RunSchedule(ctx, leo, s.ID); err != nil {
		t.Fatal(err)
	}
	a.Auto.Wait()
	a.Svc.Wait()
	if got := audited(t, a, "schedule.run"); len(got) != 1 || got[0].ActorID != leo.ID {
		t.Errorf("execução pedida pelo maintainer: %+v", got)
	}
	now, _ := a.Store.GetTrigger(ctx, s.ID)
	if err := a.Auto.RunDue(ctx, now.NextRunAt.AddDate(0, 0, 1)); err != nil {
		t.Fatal(err)
	}
	a.Auto.Wait()
	a.Svc.Wait()
	if got := audited(t, a, "schedule.run"); len(got) != 2 || got[0].ActorID != "" || got[0].Actor == "" {
		t.Errorf("execução do relógio: %+v", got)
	}
}

// A sandbox das execuções acompanha o time do agendamento.
func TestSandboxAcompanhaOTimeDoAgendamento(t *testing.T) {
	ctx := context.Background()
	a, leo, s, req := scheduleOf(t, false)
	if err := a.Auto.RunSchedule(ctx, a.Ana, s.ID); err != nil {
		t.Fatal(err)
	}
	a.Auto.Wait()
	a.Svc.Wait()
	mine, _ := a.Store.ListSandboxes(ctx, cp.OwnedBy(a.Ana.ID))
	if len(mine) != 1 || mine[0].TeamID != "web" {
		t.Fatalf("%+v", mine)
	}
	other := cptest.RunningSandbox(t, a.Env)
	req.TeamID = ""
	if _, err := a.Auto.UpdateSchedule(ctx, a.Ana, s.ID, req); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Svc.Work(ctx, leo, mine[0].ID); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("o maintainer ainda lê a atividade: %v", err)
	}
	req.TeamID = "web"
	if _, err := a.Auto.UpdateSchedule(ctx, a.Ana, s.ID, req); err != nil {
		t.Fatal(err)
	}
	back, _ := a.Store.GetSandbox(ctx, mine[0].ID)
	untouched, _ := a.Store.GetSandbox(ctx, other.ID)
	if back.TeamID != "web" || untouched.TeamID != "" {
		t.Errorf("de volta ao time: %q; a que não é do agendamento: %q", back.TeamID, untouched.TeamID)
	}
}

// Pausar é como se para um agendamento com problema: não depende de o blueprint
// ainda estar ao alcance. Retomar depende.
func TestPausaComOBlueprintForaDeAlcance(t *testing.T) {
	ctx := context.Background()
	a := cptest.SetupAuto(t, cptest.Accounts{Username: "ana"})
	bp := cp.Blueprint{ID: "snap-x", Name: "x", CreatedBy: a.Ana.ID, Source: cp.BlueprintSnapshot}
	if err := a.Store.CreateBlueprint(ctx, bp); err != nil {
		t.Fatal(err)
	}
	req := cptest.ScheduleRequest()
	req.Blueprint = bp.ID
	s, err := a.Auto.CreateSchedule(ctx, a.Ana, req)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Store.DeleteBlueprint(ctx, bp.ID); err != nil {
		t.Fatal(err)
	}
	req.Paused = true
	if got, err := a.Auto.UpdateSchedule(ctx, a.Ana, s.ID, req); err != nil || got.NextRunAt != nil {
		t.Errorf("pausar: %+v %v", got, err)
	}
	req.Paused = false
	if _, err := a.Auto.UpdateSchedule(ctx, a.Ana, s.ID, req); !errors.Is(err, cp.ErrInvalidInput) {
		t.Errorf("retomar: %v", err)
	}
	req.Paused, req.Blueprint = true, "outro-que-nao-existe"
	if _, err := a.Auto.UpdateSchedule(ctx, a.Ana, s.ID, req); !errors.Is(err, cp.ErrInvalidInput) {
		t.Errorf("pausar trocando por um blueprint que não existe: %v", err)
	}
}

// meanwhile muda o banco entre a leitura e a gravação do agendamento.
type meanwhile struct {
	cp.Store
	during func()
}

func (m *meanwhile) GetUser(ctx context.Context, id string) (cp.User, error) {
	if m.during != nil {
		during := m.during
		m.during = nil
		during()
	}
	return m.Store.GetUser(ctx, id)
}

// A edição feita sobre dados antigos não desfaz o que a dona mudou no meio.
func TestEdicaoSimultaneaDoAgendamento(t *testing.T) {
	ctx := context.Background()
	a, leo, s, req := scheduleOf(t, true)
	owner := a.Auto
	db := &meanwhile{Store: a.Store}
	a.BuildAuto(db, cptest.Accounts{Username: "ana"})
	personal := req
	personal.TeamID = ""
	db.during = func() {
		if _, err := owner.UpdateSchedule(ctx, a.Ana, s.ID, personal); err != nil {
			t.Error(err)
		}
	}
	if _, err := a.Auto.UpdateSchedule(ctx, leo, s.ID, req); !errors.Is(err, cp.ErrConflict) {
		t.Errorf("edição sobre o agendamento que acabou de virar pessoal: %v", err)
	}
	if now, _ := a.Store.GetTrigger(ctx, s.ID); now.TeamID != "" {
		t.Errorf("voltou ao time: %+v", now)
	}
}

// O limite é de cada dona: os agendamentos dos colegas não contam.
func TestLimiteDeAgendamentosPorPessoa(t *testing.T) {
	ctx := context.Background()
	a, leo, _, req := scheduleOf(t, false)
	for {
		mine, err := a.Auto.ListSchedules(ctx, a.Ana)
		if err != nil {
			t.Fatal(err)
		}
		if len(mine) == 30 {
			break
		}
		if _, err := a.Auto.CreateSchedule(ctx, a.Ana, req); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := a.Auto.CreateSchedule(ctx, a.Ana, req); !errors.Is(err, cp.ErrConflict) {
		t.Errorf("passou do limite: %v", err)
	}
	if _, err := a.Auto.CreateSchedule(ctx, leo, req); err != nil {
		t.Errorf("o colega, que vê todos: %v", err)
	}
}

// Quem perdeu o acesso não faz mais agentes trabalharem.
func TestAgendamentoDeQuemVirouAuditora(t *testing.T) {
	ctx := context.Background()
	a, _, s, _ := scheduleOf(t, false)
	if err := a.Store.SetUserAccess(ctx, a.Ana.ID, cp.RoleAuditor, false); err != nil {
		t.Fatal(err)
	}
	now, _ := a.Store.GetTrigger(ctx, s.ID)
	if err := a.Auto.RunDue(ctx, now.NextRunAt.AddDate(0, 0, 1)); err != nil {
		t.Fatal(err)
	}
	a.Auto.Wait()
	if tasks, _ := a.Store.ListTasks(ctx, a.Ana.ID); len(tasks) != 0 {
		t.Errorf("abriu uma tarefa: %+v", tasks)
	}
}

// Uma reserva feita quando o gatilho era do time não serve ao gatilho pessoal.
func TestReservaDeOutroTimeEDescartada(t *testing.T) {
	ctx := context.Background()
	a := cptest.SetupAuto(t, cptest.Accounts{Username: "ana"})
	a.Team(t, "web", map[*cp.User]cp.TeamRole{&a.Ana: cp.TeamMember})
	tr, _ := cptest.NewTrigger(t, a)
	setWarm(t, a, tr.ID, 1)
	old := cp.Sandbox{ID: "sbx-antiga", OwnerID: a.Ana.ID, TeamID: "web", Blueprint: tr.Blueprint, RepoURL: tr.RepoURL, Pool: tr.ID, State: cp.StateSuspended, ProviderRef: "ref"}
	if err := a.Store.CreateSandbox(ctx, old, cp.Quota{}); err != nil {
		t.Fatal(err)
	}
	if err := a.Auto.KeepWarm(ctx); err != nil {
		t.Fatal(err)
	}
	if got := pooled(t, a, tr.ID); len(got) != 1 || got[0].ID == old.ID || got[0].TeamID != "" {
		t.Errorf("reservas: %+v", got)
	}
}

// O blueprint é conferido pelos olhos da dona, que é com quem ele roda, e não
// pelos de quem edita.
func TestEdicaoConfereOBlueprintDaDona(t *testing.T) {
	ctx := context.Background()
	a, leo, s, req := scheduleOf(t, true)
	mine := cp.Blueprint{ID: "snap-da-ana", Name: "x", CreatedBy: a.Ana.ID, Private: true, Source: cp.BlueprintSnapshot}
	if err := a.Store.CreateBlueprint(ctx, mine); err != nil {
		t.Fatal(err)
	}
	req.Blueprint = mine.ID
	if _, err := a.Auto.UpdateSchedule(ctx, a.Ana, s.ID, req); err != nil {
		t.Fatal(err)
	}
	req.Instructions = "outra coisa"
	if _, err := a.Auto.UpdateSchedule(ctx, leo, s.ID, req); err != nil {
		t.Errorf("o maintainer não vê o blueprint, mas a dona sim: %v", err)
	}
}

// Quem perdeu o acesso não mantém reservas ligadas à espera de tarefa.
func TestReservaDeQuemPerdeuOAcesso(t *testing.T) {
	ctx := context.Background()
	a := cptest.SetupAuto(t, cptest.Accounts{Username: "ana"})
	tr, _ := cptest.NewTrigger(t, a)
	setWarm(t, a, tr.ID, 1)
	for name, c := range map[string]struct {
		role     cp.Role
		disabled bool
	}{"bloqueada": {cp.RoleDev, true}, "auditora": {cp.RoleAuditor, false}} {
		if err := a.Store.SetUserAccess(ctx, a.Ana.ID, cp.RoleDev, false); err != nil {
			t.Fatal(err)
		}
		if err := a.Auto.KeepWarm(ctx); err != nil {
			t.Fatal(err)
		}
		a.Svc.Wait()
		if got := pooled(t, a, tr.ID); len(got) != 1 {
			t.Fatalf("com acesso: %+v", got)
		}
		if err := a.Store.SetUserAccess(ctx, a.Ana.ID, c.role, c.disabled); err != nil {
			t.Fatal(err)
		}
		if err := a.Auto.KeepWarm(ctx); err != nil {
			t.Fatal(err)
		}
		a.Svc.Wait()
		if got := pooled(t, a, tr.ID); len(got) != 0 {
			t.Errorf("%s: reservas: %+v", name, got)
		}
	}
}
