package automation_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/automation"
	"remote-agents/internal/controlplane/cptest"
)

var (
	everyVar = &cp.VariableChoice{Mode: cp.VariablesAll}
	noVar    = &cp.VariableChoice{Mode: cp.VariablesNone}
	oneVar   = &cp.VariableChoice{Mode: cp.VariablesNamed, Names: []string{"CHAVE"}}
)

func triggerWith(c *cp.VariableChoice) automation.CreateTriggerRequest {
	return automation.CreateTriggerRequest{RepoURL: "https://gitlab.com/grupo/api.git", Blueprint: "linux-claude", Variables: c}
}

// received escreve o que a sandbox da tarefa da issue recebe da pessoa.
func received(t *testing.T, a cptest.AutoEnv, sandboxID string) string {
	t.Helper()
	got, err := a.Svc.StartingVariables(context.Background(), sandboxID)
	if err != nil {
		t.Fatal(err)
	}
	return got.Values["CHAVE"] + got.Values["OUTRA"]
}

func sandboxOf(t *testing.T, a cptest.AutoEnv, trigger string, issue int) string {
	t.Helper()
	a.Auto.Wait()
	a.Svc.Wait()
	task, err := a.Store.FindTaskByIssue(context.Background(), trigger, issue)
	if err != nil || task.SandboxID == "" {
		t.Fatalf("%+v %v", task, err)
	}
	return task.SandboxID
}

func TestTarefaDaIssueRecebeSoOQueODonoEscolheu(t *testing.T) {
	ctx := context.Background()
	a, _ := cptest.SetupFaulty(t, cptest.Secrets{Vars: map[string]string{"CHAVE": "1", "OUTRA": "2"}})
	for name, c := range map[string]struct {
		choice *cp.VariableChoice
		want   string
	}{"sem dizer": {nil, ""}, "nenhuma": {noVar, ""}, "uma": {oneVar, "1"}, "todas": {everyVar, "12"}} {
		tr, _, err := a.Auto.CreateTrigger(ctx, a.Ana, triggerWith(c.choice))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := a.Auto.StartIssueTask(ctx, tr, automation.IssueInput{Project: "grupo/api", IID: 7, Title: "x", Author: "ana"}); err != nil {
			t.Fatal(err)
		}
		id := sandboxOf(t, a, tr.ID, 7)
		if got := received(t, a, id); got != c.want {
			t.Errorf("%s: %q", name, got)
		}
		// Reabrir a tarefa por um comentário não muda o que ela recebe.
		if err := a.Auto.HandleNote(ctx, tr, automation.NoteInput{Project: "grupo/api", IssueIID: 7, Author: "ana", Body: "/agent continue"}); err != nil {
			t.Fatal(err)
		}
		if again := sandboxOf(t, a, tr.ID, 7); again != id || received(t, a, again) != c.want {
			t.Errorf("%s, depois do comentário: %q", name, received(t, a, again))
		}
		if err := a.Svc.Delete(ctx, a.Ana, id); err != nil {
			t.Fatal(err)
		}
		a.Svc.Wait()
	}
}

func TestSoODonoEscolheAsVariaveis(t *testing.T) {
	ctx := context.Background()
	a, db := cptest.SetupFaulty(t, cptest.Secrets{})
	a.MaintainersEdit(t, true)
	a.Team(t, "web", map[*cp.User]cp.TeamRole{&a.Ana: cp.TeamMember, &a.Bia: cp.TeamMaintainer})
	req := triggerWith(oneVar)
	req.TeamID = "web"
	tr, _, err := a.Auto.CreateTrigger(ctx, a.Ana, req)
	if err != nil {
		t.Fatal(err)
	}
	token := a.Ana
	token.Token = &cp.TokenUse{ID: "t", Scopes: cp.Scopes}
	schedule := cptest.ScheduleRequest()
	schedule.TeamID = "web"
	s, err := a.Auto.CreateSchedule(ctx, token, schedule)
	if err != nil || s.OwnVariables.Mode != cp.VariablesNone {
		t.Fatalf("um token cria com nenhuma: %+v %v", s.OwnVariables, err)
	}
	open := schedule
	open.Variables = everyVar
	for name, c := range map[string]struct {
		do   func(cp.User) error
		user cp.User
		want error
	}{
		"gatilho, maintainer": {func(u cp.User) error {
			_, err := a.Auto.UpdateTrigger(ctx, u, tr.ID, automation.TriggerPatch{Variables: everyVar})
			return err
		}, a.Bia, cp.ErrNotFound},
		"gatilho, até para fechar": {func(u cp.User) error {
			_, err := a.Auto.UpdateTrigger(ctx, u, tr.ID, automation.TriggerPatch{Variables: noVar})
			return err
		}, a.Bia, cp.ErrNotFound},
		"gatilho, token": {func(u cp.User) error {
			_, err := a.Auto.UpdateTrigger(ctx, u, tr.ID, automation.TriggerPatch{Variables: everyVar})
			return err
		}, token, cp.ErrTokenForbidden},
		"agendamento, maintainer":  {func(u cp.User) error { _, err := a.Auto.UpdateSchedule(ctx, u, s.ID, open); return err }, a.Bia, cp.ErrNotFound},
		"agendamento, token":       {func(u cp.User) error { _, err := a.Auto.UpdateSchedule(ctx, u, s.ID, open); return err }, token, cp.ErrTokenForbidden},
		"criar gatilho, token":     {func(u cp.User) error { _, _, err := a.Auto.CreateTrigger(ctx, u, triggerWith(oneVar)); return err }, token, cp.ErrTokenForbidden},
		"criar agendamento, token": {func(u cp.User) error { _, err := a.Auto.CreateSchedule(ctx, u, open); return err }, token, cp.ErrTokenForbidden},
		"gatilho, escolha inválida": {func(u cp.User) error {
			_, err := a.Auto.UpdateTrigger(ctx, u, tr.ID, automation.TriggerPatch{Variables: &cp.VariableChoice{Mode: "x"}})
			return err
		}, a.Ana, cp.ErrInvalidInput},
		"criar com escolha inválida": {func(u cp.User) error {
			_, _, err := a.Auto.CreateTrigger(ctx, u, triggerWith(&cp.VariableChoice{Mode: "x"}))
			return err
		}, a.Ana, cp.ErrInvalidInput},
	} {
		if err := c.do(c.user); !errors.Is(err, c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// Quem edita o agendamento sem falar das variáveis não as muda.
	if _, err := a.Auto.UpdateSchedule(ctx, a.Ana, s.ID, open); err != nil {
		t.Fatal(err)
	}
	schedule.Name = "Outro nome"
	if got, err := a.Auto.UpdateSchedule(ctx, a.Bia, s.ID, schedule); err != nil || got.OwnVariables.Mode != cp.VariablesAll {
		t.Errorf("a maintainer só mudou o nome: %+v %v", got.OwnVariables, err)
	}
	db.Fail("SetTriggerVariables")
	if _, err := a.Auto.UpdateTrigger(ctx, a.Ana, tr.ID, automation.TriggerPatch{Variables: everyVar}); err == nil {
		t.Error("sem o banco, a troca falha")
	}
	db.Fail("Organization")
	if _, err := a.Auto.UpdateTrigger(ctx, a.Ana, tr.ID, automation.TriggerPatch{Variables: everyVar}); err == nil {
		t.Error("sem saber a regra, a troca falha")
	}
	db.Fail()

	// A regra fechada recusa abrir, e nunca fechar.
	if err := a.Store.SetOrganization(ctx, cp.Organization{Name: "Acme", Policy: cp.TeamPolicy{Sandbox: cp.SandboxRules{TaskVariables: new(false)}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Auto.UpdateTrigger(ctx, a.Ana, tr.ID, automation.TriggerPatch{Variables: everyVar}); !errors.Is(err, cp.ErrInvalidInput) {
		t.Errorf("abrir contra a regra: %v", err)
	}
	if got, err := a.Auto.UpdateTrigger(ctx, a.Ana, tr.ID, automation.TriggerPatch{Variables: noVar}); err != nil || got.OwnVariables.Open() {
		t.Errorf("fechar: %+v %v", got.OwnVariables, err)
	}
	log, _ := a.Store.PageAudit(ctx, cp.PageQuery{Limit: 100})
	changes := 0
	for _, e := range log {
		if strings.Contains(e.Detail, "CHAVE") {
			t.Errorf("o nome foi à auditoria: %+v", e)
		}
		if e.Action == "trigger.variables" {
			changes++
		}
	}
	if changes != 2 {
		t.Errorf("uma linha por mudança: %d", changes)
	}
}

// O agendamento usa a mesma sandbox em todas as execuções: abrir e fechar precisam alcançá-la.
func TestEscolhaDoAgendamentoAlcancaASandboxDele(t *testing.T) {
	ctx := context.Background()
	a, _ := cptest.SetupFaulty(t, cptest.Secrets{Vars: map[string]string{"CHAVE": "1", "OUTRA": "2"}})
	relay := &refreshed{}
	a.Svc.UseEnv(relay)
	req := cptest.ScheduleRequest()
	req.Variables = everyVar
	s, err := a.Auto.CreateSchedule(ctx, a.Ana, req)
	if err == nil {
		err = a.Auto.RunSchedule(ctx, a.Ana, s.ID)
	}
	if err != nil {
		t.Fatal(err)
	}
	a.Auto.Wait()
	a.Svc.Wait()
	mine, _ := a.Store.ListSandboxes(ctx, cp.OwnedBy(a.Ana.ID))
	if len(mine) != 1 || received(t, a, mine[0].ID) != "12" {
		t.Fatalf("%+v", mine)
	}
	for _, c := range []struct {
		choice *cp.VariableChoice
		want   string
		told   int
	}{{nil, "12", 0}, {oneVar, "1", 1}, {everyVar, "12", 1}, {noVar, "", 1}} {
		relay.got, req.Variables = nil, c.choice
		if _, err := a.Auto.UpdateSchedule(ctx, a.Ana, s.ID, req); err != nil {
			t.Fatal(err)
		}
		a.Svc.Wait()
		if got := received(t, a, mine[0].ID); got != c.want || len(relay.got) != c.told {
			t.Errorf("%+v: %q, %d avisos", c.choice, got, len(relay.got))
		}
	}
}

// A tarefa que espera na fila começa com a escolha de agora, e não com a de quando entrou.
func TestTarefaDaFilaUsaAEscolhaDeAgora(t *testing.T) {
	ctx := context.Background()
	a, _ := cptest.SetupFaulty(t, cptest.Secrets{Vars: map[string]string{"CHAVE": "1"}})
	oneRunning(t, a)
	blocker, err := a.Svc.CreateSandbox(ctx, a.Ana, cp.CreateSandboxRequest{Blueprint: "linux-claude"})
	if err != nil {
		t.Fatal(err)
	}
	a.Svc.Wait()
	tr, _, err := a.Auto.CreateTrigger(ctx, a.Ana, triggerWith(everyVar))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.Auto.StartIssueTask(ctx, tr, automation.IssueInput{Project: "grupo/api", IID: 7, Title: "x", Author: "ana"}); err != nil {
		t.Fatal(err)
	}
	a.Auto.Wait()
	if task, _ := a.Store.FindTaskByIssue(ctx, tr.ID, 7); task.State != cp.TaskWaiting {
		t.Fatalf("deveria esperar: %+v", task)
	}
	if _, err := a.Auto.UpdateTrigger(ctx, a.Ana, tr.ID, automation.TriggerPatch{Variables: noVar}); err != nil {
		t.Fatal(err)
	}
	if err := a.Svc.Delete(ctx, a.Ana, blocker.ID); err != nil {
		t.Fatal(err)
	}
	a.Svc.Wait()
	if err := a.Auto.StartWaiting(ctx); err != nil {
		t.Fatal(err)
	}
	if got := received(t, a, sandboxOf(t, a, tr.ID, 7)); got != "" {
		t.Errorf("recebeu %q", got)
	}
}

// A reserva preparada com outra escolha sai, e a tarefa que chega antes disso não a usa.
func TestReservaComOutraEscolhaEhDescartada(t *testing.T) {
	ctx := context.Background()
	a, _ := cptest.SetupFaulty(t, cptest.Secrets{Vars: map[string]string{"CHAVE": "1"}})
	tr, _, err := a.Auto.CreateTrigger(ctx, a.Ana, triggerWith(everyVar))
	if err != nil {
		t.Fatal(err)
	}
	setWarm(t, a, tr.ID, 1)
	refill := func() cp.Sandbox {
		t.Helper()
		if err := a.Auto.KeepWarm(ctx); err != nil {
			t.Fatal(err)
		}
		got := pooled(t, a, tr.ID)
		if len(got) != 1 {
			t.Fatalf("%+v", got)
		}
		return got[0]
	}
	old := refill()
	if same := refill(); same.ID != old.ID || !old.BornWith(*everyVar) {
		t.Fatalf("a reserva com a mesma escolha fica: %+v", old)
	}
	if _, err := a.Auto.UpdateTrigger(ctx, a.Ana, tr.ID, automation.TriggerPatch{Variables: noVar}); err != nil {
		t.Fatal(err)
	}
	tr, _ = a.Store.GetTrigger(ctx, tr.ID)
	if _, err := a.Auto.StartIssueTask(ctx, tr, automation.IssueInput{Project: "grupo/api", IID: 7, Title: "x", Author: "ana"}); err != nil {
		t.Fatal(err)
	}
	if id := sandboxOf(t, a, tr.ID, 7); id == old.ID || received(t, a, id) != "" {
		t.Errorf("a tarefa usou a reserva antiga: %s %q", id, received(t, a, id))
	}
	if next := refill(); next.ID == old.ID || !next.BornWith(*noVar) {
		t.Errorf("a reserva nova: %+v", next)
	}
}

// Quem veio da atualização fica marcado até o dono confirmar, e editar outra coisa não confirma.
func TestSoAEscolhaDoDonoTiraAMarcaDaAtualizacao(t *testing.T) {
	ctx := context.Background()
	a, _ := cptest.SetupFaulty(t, cptest.Secrets{})
	inherited := cp.VariableChoice{Mode: cp.VariablesAll, Unreviewed: true}
	tr, _, err := a.Auto.CreateTrigger(ctx, a.Ana, triggerWith(&inherited))
	if err != nil || tr.OwnVariables.Unreviewed {
		t.Fatalf("a marca não vem do pedido: %+v %v", tr.OwnVariables, err)
	}
	s, err := a.Auto.CreateSchedule(ctx, a.Ana, cptest.ScheduleRequest())
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{tr.ID, s.ID} {
		if err := a.Store.SetTriggerVariables(ctx, id, inherited); err != nil {
			t.Fatal(err)
		}
	}
	marks := func() (out [2]bool) {
		for i, id := range []string{tr.ID, s.ID} {
			got, _ := a.Store.GetTrigger(ctx, id)
			out[i] = got.OwnVariables.Unreviewed && got.OwnVariables.Mode == cp.VariablesAll
		}
		return out
	}
	days, req := 3, cptest.ScheduleRequest()
	req.Name = "Outro nome"
	_, e1 := a.Auto.UpdateTrigger(ctx, a.Ana, tr.ID, automation.TriggerPatch{WaitDays: &days})
	_, e2 := a.Auto.UpdateSchedule(ctx, a.Ana, s.ID, req)
	if err := errors.Join(e1, e2); err != nil || marks() != [2]bool{true, true} {
		t.Fatalf("editar outra coisa: %v %v", marks(), err)
	}
	req.Variables = everyVar
	_, e1 = a.Auto.UpdateTrigger(ctx, a.Ana, tr.ID, automation.TriggerPatch{Variables: everyVar})
	_, e2 = a.Auto.UpdateSchedule(ctx, a.Ana, s.ID, req)
	if err := errors.Join(e1, e2); err != nil || marks() != [2]bool{} {
		t.Errorf("confirmar: %v %v", marks(), err)
	}
}
