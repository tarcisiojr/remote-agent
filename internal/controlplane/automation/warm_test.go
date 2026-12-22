package automation_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/automation"
	"remote-agents/internal/controlplane/cptest"
)

// pooled devolve as reservas do gatilho, já com as operações em andamento terminadas.
func pooled(t *testing.T, a cptest.AutoEnv, trigger string) []cp.Sandbox {
	t.Helper()
	a.Svc.Wait()
	all, err := a.Store.ListSandboxes(context.Background(), cp.Everything)
	if err != nil {
		t.Fatal(err)
	}
	return slices.DeleteFunc(all, func(sb cp.Sandbox) bool { return sb.Pool != trigger })
}

func setWarm(t *testing.T, a cptest.AutoEnv, id string, n int) {
	t.Helper()
	if _, err := a.Auto.UpdateTrigger(context.Background(), a.Ana, id, automation.TriggerPatch{Warm: &n}); err != nil {
		t.Fatal(err)
	}
}

func TestTarefaComecaNaReservaDoGatilho(t *testing.T) {
	a := cptest.SetupAuto(t, cptest.Accounts{Username: "ana"})
	ctx := context.Background()
	tr, _ := cptest.NewTrigger(t, a)
	for _, n := range []int{-1, cp.MaxWarm + 1} {
		if _, err := a.Auto.UpdateTrigger(ctx, a.Ana, tr.ID, automation.TriggerPatch{Warm: &n}); !errors.Is(err, cp.ErrInvalidInput) {
			t.Fatalf("reservas %d: %v", n, err)
		}
	}
	setWarm(t, a, tr.ID, 2)

	// Primeira volta cria; a segunda desliga as que ficaram prontas.
	if err := a.Auto.KeepWarm(ctx); err != nil {
		t.Fatal(err)
	}
	if got := pooled(t, a, tr.ID); len(got) != 2 || got[0].State != cp.StateRunning || got[0].Title == "" {
		t.Fatalf("reservas criadas: %+v", got)
	}
	if list, _ := a.Svc.List(ctx, a.Ana); len(list) != 0 {
		t.Fatalf("reservas não aparecem na lista: %+v", list)
	}
	if err := a.Auto.KeepWarm(ctx); err != nil {
		t.Fatal(err)
	}
	warm := pooled(t, a, tr.ID)
	if len(warm) != 2 || warm[0].State != cp.StateSuspended || warm[1].State != cp.StateSuspended {
		t.Fatalf("reservas desligadas: %+v", warm)
	}

	tr, _ = a.Store.GetTrigger(ctx, tr.ID)
	if _, err := a.Auto.StartIssueTask(ctx, tr, automation.IssueInput{Project: "grupo/api", IID: 7, Author: "ana", Title: "Corrigir login"}); err != nil {
		t.Fatal(err)
	}
	a.Auto.Wait()
	task, _ := a.Store.FindTaskByIssue(ctx, tr.ID, 7)
	sb, _ := a.Store.GetSandbox(ctx, task.SandboxID)
	fromPool := slices.ContainsFunc(warm, func(w cp.Sandbox) bool { return w.ID == sb.ID })
	if task.State != cp.TaskRunning || !fromPool || sb.Pool != "" || sb.State != cp.StateRunning || sb.Title != "Corrigir login" {
		t.Fatalf("a tarefa deveria pegar uma reserva: %+v %+v", task, sb)
	}

	// A reserva usada é reposta; com zero, as que sobraram saem.
	if err := a.Auto.KeepWarm(ctx); err != nil || len(pooled(t, a, tr.ID)) != 2 {
		t.Fatalf("reposição: %v", err)
	}
	setWarm(t, a, tr.ID, 0)
	if err := a.Auto.KeepWarm(ctx); err != nil || len(pooled(t, a, tr.ID)) != 0 {
		t.Fatalf("sem reservas: %v %+v", err, pooled(t, a, tr.ID))
	}
	if _, err := a.Store.GetSandbox(ctx, sb.ID); err != nil {
		t.Fatalf("a sandbox da tarefa fica: %v", err)
	}
}

func TestReservasDeGatilhoApagadoSaem(t *testing.T) {
	a := cptest.SetupAuto(t, cptest.Accounts{Username: "ana"})
	ctx := context.Background()
	tr, _ := cptest.NewTrigger(t, a)
	setWarm(t, a, tr.ID, 1)
	if err := a.Auto.KeepWarm(ctx); err != nil || len(pooled(t, a, tr.ID)) != 1 {
		t.Fatalf("reserva: %v", err)
	}
	if err := a.Auto.DeleteTrigger(ctx, a.Ana, tr.ID); err != nil {
		t.Fatal(err)
	}
	if err := a.Auto.KeepWarm(ctx); err != nil || len(pooled(t, a, tr.ID)) != 0 {
		t.Fatalf("órfãs: %v", err)
	}
}

func TestReservaQueNaoSobeDaLugarASandboxNova(t *testing.T) {
	a := cptest.SetupAuto(t, cptest.Accounts{Username: "ana"})
	ctx := context.Background()
	tr, _ := cptest.NewTrigger(t, a)
	setWarm(t, a, tr.ID, 1)
	_ = a.Auto.KeepWarm(ctx)
	pooled(t, a, tr.ID)
	_ = a.Auto.KeepWarm(ctx)
	warm := pooled(t, a, tr.ID)
	if len(warm) != 1 || warm[0].State != cp.StateSuspended {
		t.Fatalf("reserva: %+v", warm)
	}
	a.Prov.Fail["start"] = errors.New("nó cheio")
	tr, _ = a.Store.GetTrigger(ctx, tr.ID)
	if _, err := a.Auto.StartIssueTask(ctx, tr, automation.IssueInput{Project: "grupo/api", IID: 8, Author: "ana"}); err != nil {
		t.Fatal(err)
	}
	a.Auto.Wait()
	task, _ := a.Store.FindTaskByIssue(ctx, tr.ID, 8)
	if task.State != cp.TaskRunning || task.SandboxID == warm[0].ID {
		t.Fatalf("a tarefa segue numa sandbox nova: %+v", task)
	}
}

func TestReservaNoLimiteDeSandboxes(t *testing.T) {
	a := cptest.SetupAuto(t, cptest.Accounts{Username: "ana"})
	ctx := context.Background()
	_ = a.Store.SetLimits(ctx, &cp.Limits{DoneSuspend: -1, DoneKeep: -1, SandboxesPerUser: 1, NotesPerHour: 5})
	tr, _ := cptest.NewTrigger(t, a)
	setWarm(t, a, tr.ID, 2)
	if err := a.Auto.KeepWarm(ctx); err == nil || len(pooled(t, a, tr.ID)) != 1 {
		t.Fatalf("no limite, a reposição para e avisa: %v", err)
	}
}

type refresher []string

func (r *refresher) Refresh(_ context.Context, id string) { *r = append(*r, id) }

// A reserva partiu antes: o perfil pode ter mudado até a tarefa a pegar.
func TestReservaRecebeOPerfilDeAgora(t *testing.T) {
	a := cptest.SetupAuto(t, cptest.Accounts{Username: "ana"})
	ctx, seen := context.Background(), &refresher{}
	a.Auto = automation.New(automation.Deps{
		Key: cptest.Key, Sandboxes: a.Svc, Blueprints: a.Blueprints.Library, Store: a.Store, Sessions: a.Sessions,
		Accounts: cptest.Accounts{Username: "ana"}, SCM: cptest.SCM(a.Commenter), Log: cptest.QuietLog(), Profiles: seen,
	})
	a.Auto.PollInterval, a.Auto.SettleTime = time.Millisecond, 0
	tr, _ := cptest.NewTrigger(t, a)
	setWarm(t, a, tr.ID, 1)
	if err := a.Auto.KeepWarm(ctx); err != nil {
		t.Fatal(err)
	}
	warm := pooled(t, a, tr.ID)
	tr, _ = a.Store.GetTrigger(ctx, tr.ID)
	if _, err := a.Auto.StartIssueTask(ctx, tr, automation.IssueInput{Project: "grupo/api", IID: 9, Author: "ana"}); err != nil {
		t.Fatal(err)
	}
	a.Auto.Wait()
	if len(warm) != 1 || len(*seen) != 1 || (*seen)[0] != warm[0].ID {
		t.Errorf("reserva %+v, atualizadas %v", warm, *seen)
	}
}
