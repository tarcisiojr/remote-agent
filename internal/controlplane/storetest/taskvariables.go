package storetest

import (
	"errors"
	"fmt"
	"slices"
	"testing"

	cp "remote-agents/internal/controlplane"
)

func testTaskVariables(t *testing.T, s cp.Store) {
	ana, _ := s.UpsertUser(ctx, cp.User{Subject: "ana", Email: "ana@x.com", Name: "Ana"})
	all, none := cp.VariableChoice{Mode: cp.VariablesAll}, cp.VariableChoice{Mode: cp.VariablesNone}
	named := func(names ...string) cp.VariableChoice {
		return cp.VariableChoice{Mode: cp.VariablesNamed, Names: names}
	}
	must := func(errs ...error) {
		t.Helper()
		if err := errors.Join(errs...); err != nil {
			t.Fatal(err)
		}
	}
	trigger := func(id, provider string, c cp.VariableChoice) cp.Trigger {
		return cp.Trigger{ID: id, Provider: provider, OwnerID: ana.ID, Blueprint: "linux", PermissionMode: "auto", OwnVariables: c}
	}
	box := func(id string, c *cp.VariableChoice) cp.Sandbox {
		return cp.Sandbox{ID: id, OwnerID: ana.ID, Blueprint: "linux", State: cp.StateRunning, OwnVariables: c}
	}
	agenda := trigger("trg-2", cp.ProviderSchedule, all)
	reserve := box("sbx-reserva", &all)
	reserve.Pool = "trg-1"
	must(
		s.CreateTrigger(ctx, trigger("trg-novo", cp.ProviderGitLab, cp.VariableChoice{})),
		s.CreateTrigger(ctx, trigger("trg-1", cp.ProviderGitLab, all)),
		s.CreateTrigger(ctx, agenda),
		s.CreateSandbox(ctx, box("sbx-1", &all), cp.Quota{}), s.CreateSandbox(ctx, box("sbx-2", &all), cp.Quota{}),
		s.CreateSandbox(ctx, box("sbx-pessoa", nil), cp.Quota{}), s.CreateSandbox(ctx, reserve, cp.Quota{}),
		s.CreateTask(ctx, cp.Task{ID: "tsk-1", TriggerID: "trg-1", OwnerID: ana.ID, Branch: "a", State: cp.TaskStarting}),
		s.CreateTask(ctx, cp.Task{ID: "tsk-2", TriggerID: "trg-2", OwnerID: ana.ID, Branch: agenda.ScheduleBranch(), State: cp.TaskStarting}),
		s.CreateSandbox(ctx, box("sbx-velha", &all), cp.Quota{}),
		s.CreateTask(ctx, cp.Task{ID: "tsk-velha", TriggerID: "trg-2", OwnerID: ana.ID, Branch: "outro-repositorio", State: cp.TaskStarting}), s.UpdateTask(ctx, "tsk-velha", "sbx-velha", "", cp.TaskRunning, ""),
		s.UpdateTask(ctx, "tsk-1", "sbx-1", "", cp.TaskRunning, ""), s.UpdateTask(ctx, "tsk-2", "sbx-2", "", cp.TaskRunning, ""),
	)
	of := func(id string) string {
		t.Helper()
		sb, err := s.GetSandbox(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if sb.OwnVariables == nil {
			return "pessoa"
		}
		return fmt.Sprint(sb.OwnVariables.Mode, sb.OwnVariables.Names)
	}
	if tr, err := s.GetTrigger(ctx, "trg-novo"); err != nil || tr.OwnVariables.Mode != cp.VariablesNone {
		t.Errorf("um novo nasce com nenhuma: %+v %v", tr.OwnVariables, err)
	}
	if of("sbx-1") != "all[]" || of("sbx-pessoa") != "pessoa" {
		t.Errorf("ao nascer: %s %s", of("sbx-1"), of("sbx-pessoa"))
	}

	// Fechar alcança as sandboxes das tarefas dele, e só elas; abrir de novo, nenhuma.
	must(s.SetTriggerVariables(ctx, "trg-1", named("A", "B")))
	if of("sbx-1") != "named[A B]" || of("sbx-2") != "all[]" || of("sbx-pessoa") != "pessoa" || of("sbx-reserva") != "all[]" {
		t.Errorf("fechado: %s %s %s %s", of("sbx-1"), of("sbx-2"), of("sbx-pessoa"), of("sbx-reserva"))
	}
	must(s.SetTriggerVariables(ctx, "trg-1", named("B", "C")))
	if of("sbx-1") != "named[B]" {
		t.Errorf("trocado: %s", of("sbx-1"))
	}
	must(s.SetTriggerVariables(ctx, "trg-1", all))
	if tr, _ := s.GetTrigger(ctx, "trg-1"); of("sbx-1") != "named[B]" || !tr.OwnVariables.Equal(all) {
		t.Errorf("reaberto: %s %+v", of("sbx-1"), tr.OwnVariables)
	}

	// Num gatilho de issue também: fechar tira as liberadas.
	must(s.ReleaseVariable(ctx, "sbx-1", "SOLTA", true), s.SetTriggerVariables(ctx, "trg-1", named("B")))
	if sb, err := s.GetSandbox(ctx, "sbx-1"); err != nil || len(sb.FreedVariables) != 0 {
		t.Errorf("liberadas ao fechar: %v %v", sb.FreedVariables, err)
	}

	// A que nasceu com a escolha antiga fecha ao ser ligada à tarefa.
	must(s.SetTriggerVariables(ctx, "trg-1", none), s.CreateSandbox(ctx, box("sbx-atrasada", &all), cp.Quota{}),
		s.UpdateTask(ctx, "tsk-1", "sbx-atrasada", "", cp.TaskRunning, ""))
	if of("sbx-atrasada") != "none[]" {
		t.Errorf("ligada depois: %s", of("sbx-atrasada"))
	}

	freed := func(id string) []string {
		t.Helper()
		sb, err := s.GetSandbox(ctx, id)
		must(err)
		return sb.FreedVariables
	}
	// O agendamento grava a escolha junto com o resto, e só se ela mudou.
	old, err := s.GetTrigger(ctx, "trg-2")
	must(err)
	next := old
	next.Name = "Outro"
	must(s.UpdateSchedule(ctx, old, next))
	if of("sbx-2") != "all[]" {
		t.Errorf("sem mudar a escolha: %s", of("sbx-2"))
	}
	next.OwnVariables = named("A")
	must(s.UpdateSchedule(ctx, old, next))
	if tr, _ := s.GetTrigger(ctx, "trg-2"); of("sbx-2") != "named[A]" || !tr.OwnVariables.Equal(named("A")) {
		t.Errorf("no agendamento: %s %+v", of("sbx-2"), tr.OwnVariables)
	}
	// Nele, abrir também alcança a sandbox das próximas execuções, e não a de outro repositório.
	choose := func(c cp.VariableChoice) {
		t.Helper()
		old, err := s.GetTrigger(ctx, "trg-2")
		must(err)
		next := old
		next.OwnVariables = c
		must(s.UpdateSchedule(ctx, old, next))
	}
	must(s.ReleaseVariable(ctx, "sbx-2", "X", true), s.ReleaseVariable(ctx, "sbx-2", "B", true))
	choose(named("A", "B"))
	if of("sbx-2") != "named[A B]" || of("sbx-velha") != "named[A]" || !slices.Equal(freed("sbx-2"), []string{"B", "X"}) {
		t.Errorf("abrir: %s %s %v", of("sbx-2"), of("sbx-velha"), freed("sbx-2"))
	}
	// Fechar tira as liberadas que a escolha nova não deixa; depois, o dono libera de novo.
	choose(named("B"))
	if of("sbx-2") != "named[B]" || !slices.Equal(freed("sbx-2"), []string{"B"}) {
		t.Errorf("fechar: %s %v", of("sbx-2"), freed("sbx-2"))
	}
	choose(none)
	must(s.ReleaseVariable(ctx, "sbx-2", "X", true), s.UpdateTask(ctx, "tsk-2", "sbx-2", "", cp.TaskRunning, ""))
	if of("sbx-2") != "none[]" || !slices.Equal(freed("sbx-2"), []string{"X"}) {
		t.Errorf("liberada depois de fechar: %s %v", of("sbx-2"), freed("sbx-2"))
	}
	// A sandbox que nascia enquanto o dono abria acompanha ao ser ligada.
	choose(all)
	must(s.CreateSandbox(ctx, box("sbx-3", &none), cp.Quota{}), s.UpdateTask(ctx, "tsk-2", "sbx-3", "", cp.TaskRunning, ""))
	if of("sbx-3") != "all[]" {
		t.Errorf("ligada depois de abrir: %s", of("sbx-3"))
	}
	// Voltar ao repositório de antes volta à sandbox dele, que passa a seguir a escolha.
	old, err = s.GetTrigger(ctx, "trg-2")
	must(err)
	next = old
	next.RepoURL = "https://git.example.com/acme/outro"
	must(s.CreateTask(ctx, cp.Task{ID: "tsk-volta", TriggerID: "trg-2", OwnerID: ana.ID, Branch: next.ScheduleBranch(), State: cp.TaskStarting}),
		s.CreateSandbox(ctx, box("sbx-volta", &none), cp.Quota{}))
	must(s.UpdateTask(ctx, "tsk-volta", "sbx-volta", "", cp.TaskRunning, ""))
	if of("sbx-volta") != "none[]" {
		t.Errorf("antes de voltar: %s", of("sbx-volta"))
	}
	must(s.UpdateSchedule(ctx, old, next))
	if of("sbx-volta") != "all[]" {
		t.Errorf("de volta: %s", of("sbx-volta"))
	}
	// A marca de quem veio da atualização some quando o dono confirma, sem mudar mais nada.
	inherited := all
	inherited.Unreviewed = true
	must(s.SetTriggerVariables(ctx, "trg-2", inherited))
	if tr, _ := s.GetTrigger(ctx, "trg-2"); !tr.OwnVariables.Unreviewed {
		t.Error("a marca não foi guardada")
	}
	choose(all)
	if tr, _ := s.GetTrigger(ctx, "trg-2"); tr.OwnVariables.Unreviewed || of("sbx-volta") != "all[]" {
		t.Errorf("confirmada: %+v %s", tr.OwnVariables, of("sbx-volta"))
	}

	must(s.ReleaseVariable(ctx, "sbx-1", "Z", true), s.ReleaseVariable(ctx, "sbx-1", "A", true), s.ReleaseVariable(ctx, "sbx-1", "Z", true))
	if got := freed("sbx-1"); !slices.Equal(got, []string{"A", "Z"}) {
		t.Errorf("liberadas: %v", got)
	}
	must(s.ReleaseVariable(ctx, "sbx-1", "A", false), s.ReleaseVariable(ctx, "sbx-1", "NUNCA", false))
	if got := freed("sbx-1"); !slices.Equal(got, []string{"Z"}) {
		t.Errorf("desfeita: %v", got)
	}
	for i := range cp.MaxOwnVariables - 1 {
		must(s.ReleaseVariable(ctx, "sbx-1", fmt.Sprintf("V%d", i), true))
	}
	if err := s.ReleaseVariable(ctx, "sbx-1", "DEMAIS", true); !errors.Is(err, cp.ErrConflict) {
		t.Errorf("acima do limite: %v", err)
	}
	if a, b := s.ReleaseVariable(ctx, "nao", "A", true), s.SetTriggerVariables(ctx, "nao", none); !errors.Is(a, cp.ErrNotFound) || !errors.Is(b, cp.ErrNotFound) {
		t.Errorf("o que não existe: %v %v", a, b)
	}
}
