package automation_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"remote-agents/internal/agenttoken"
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

// offline é um Relay a que nenhuma sandbox se conectou.
type offline struct{}

func (offline) List(context.Context) ([]cp.LiveSandbox, error) { return nil, nil }

func TestReservaQueAindaClonaEhApagadaAoCeder(t *testing.T) {
	ctx := context.Background()
	a := cptest.SetupAuto(t, cptest.Accounts{Username: "ana"})
	a.Build(cp.Config{AgentKeys: agenttoken.Keys{Current: cptest.Key}, MaxPerUser: 5}, a.Store, a.Prov, offline{}, nil)
	oneRunning(t, a)
	reserve := cp.Sandbox{ID: "sbx-reserva", OwnerID: a.Ana.ID, Blueprint: "linux-claude", Pool: "trg-1", State: cp.StateRunning, ProviderRef: "x"}
	if err := a.Store.CreateSandbox(ctx, reserve, cp.Quota{}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Svc.CreateSandbox(ctx, a.Ana, cp.CreateSandboxRequest{Blueprint: "linux-claude"}); err != nil {
		t.Fatal(err)
	}
	a.Svc.Wait()
	if sb, err := a.Store.GetSandbox(ctx, reserve.ID); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("pela metade, ela não serve a nenhuma tarefa: %+v %v", sb, err)
	}
}

func TestReservaPegaQueNaoLigaNaoFicaOrfa(t *testing.T) {
	ctx := context.Background()
	a := cptest.SetupAuto(t, cptest.Accounts{Username: "ana"})
	a.Build(cp.Config{AgentKeys: agenttoken.Keys{Current: cptest.Key}, MaxPerUser: 5}, crowded{a.Store}, a.Prov, cptest.LiveAll{Store: a.Store}, nil)
	a.BuildAuto(a.Store, cptest.Accounts{Username: "ana"})
	oneRunning(t, a)
	tr, _ := cptest.NewTrigger(t, a)
	setWarm(t, a, tr.ID, 1)
	tr, _ = a.Store.GetTrigger(ctx, tr.ID)
	reserve := cp.Sandbox{ID: "sbx-reserva", OwnerID: a.Ana.ID, Blueprint: "linux-claude", RepoURL: tr.RepoURL, Pool: tr.ID, ConnectionID: tr.ConnectionID, State: cp.StateSuspended, OwnVariables: &tr.OwnVariables}
	if err := a.Store.CreateSandbox(ctx, reserve, cp.Quota{}); err != nil {
		t.Fatal(err)
	}
	if task := start(t, a, tr, 9); task.State != cp.TaskWaiting {
		t.Fatalf("sem vaga, a tarefa espera: %+v", task)
	}
	if sb, err := a.Store.GetSandbox(ctx, reserve.ID); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("a reserva pega ficou sem dono: %+v %v", sb, err)
	}
}

type refresher []string

func (r *refresher) Refresh(_ context.Context, id string) { *r = append(*r, id) }

// A reserva partiu antes: o perfil pode ter mudado até a tarefa a pegar.
func TestReservaRecebeOPerfilDeAgora(t *testing.T) {
	a := cptest.SetupAuto(t, cptest.Accounts{Username: "ana"})
	ctx, seen := context.Background(), &refresher{}
	a.Auto = automation.New(automation.Deps{
		Keys: agenttoken.Keys{Current: cptest.Key}, Sandboxes: a.Svc, Blueprints: a.Blueprints.Library, Store: a.Store, Sessions: a.Sessions,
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

// taker é um Relay que responde devagar: enquanto isso, uma tarefa pega a reserva.
type taker struct {
	cp.Store
	connected bool
	take      bool
}

func (r *taker) List(ctx context.Context) ([]cp.LiveSandbox, error) {
	if r.take {
		r.take = false
		if _, err := r.ClaimWarmSandbox(ctx, "trg-1", "linux-claude", "", 0); err != nil {
			return nil, err
		}
	}
	if r.connected {
		return []cp.LiveSandbox{{ID: "sbx-reserva"}}, nil
	}
	return nil, nil
}

func TestReservaPegaDuranteAConsultaNaoCede(t *testing.T) {
	ctx := context.Background()
	for name, connected := range map[string]bool{"pronta, que seria suspensa": true, "clonando, que seria apagada": false} {
		t.Run(name, func(t *testing.T) {
			a := cptest.SetupAuto(t, cptest.Accounts{Username: "ana"})
			relay := &taker{Store: a.Store, connected: connected}
			a.Build(cp.Config{AgentKeys: agenttoken.Keys{Current: cptest.Key}, MaxPerUser: 5}, a.Store, a.Prov, relay, nil)
			oneRunning(t, a)
			for _, sb := range []cp.Sandbox{{ID: "sbx-minha"}, {ID: "sbx-reserva", Pool: "trg-1"}} {
				sb.OwnerID, sb.Blueprint, sb.State = a.Ana.ID, "linux-claude", cp.StateRunning
				if err := a.Store.CreateSandbox(ctx, sb, cp.Quota{}); err != nil {
					t.Fatal(err)
				}
			}
			relay.take = true
			if err := a.Svc.YieldReserves(ctx, a.Ana.ID); err != nil {
				t.Fatal(err)
			}
			a.Svc.Wait()
			if sb, err := a.Store.GetSandbox(ctx, "sbx-reserva"); err != nil || sb.State != cp.StateRunning || sb.Pool != "" || relay.take {
				t.Fatalf("a sandbox é da tarefa agora: %+v %v", sb, err)
			}
		})
	}
}

// Proibido o Docker, as reservas com ele são apagadas, e a tarefa não começa numa
// que ainda esteja lá.
func TestReservaComDockerQueARegraProibe(t *testing.T) {
	a := cptest.SetupAuto(t, cptest.Accounts{Username: "ana"})
	ctx := context.Background()
	if err := a.Store.CreateBlueprint(ctx, cp.Blueprint{ID: "stack", Name: "Stack", SessionInit: "claude", Docker: true, Source: cp.BlueprintSnapshot}); err != nil {
		t.Fatal(err)
	}
	tr, _, err := a.Auto.CreateTrigger(ctx, a.Ana, automation.CreateTriggerRequest{RepoURL: "https://gitlab.com/grupo/api.git", Blueprint: "stack"})
	if err != nil {
		t.Fatal(err)
	}
	setWarm(t, a, tr.ID, 1)
	if err := a.Auto.KeepWarm(ctx); err != nil {
		t.Fatal(err)
	}
	if got := pooled(t, a, tr.ID); len(got) != 1 {
		t.Fatalf("a reserva antes da regra: %+v", got)
	}
	if err := a.Store.SetOrganization(ctx, cp.Organization{Name: "Acme", Policy: cp.TeamPolicy{Sandbox: cp.SandboxRules{Docker: new(false)}}}); err != nil {
		t.Fatal(err)
	}
	tr, _ = a.Store.GetTrigger(ctx, tr.ID)
	_, _ = a.Auto.StartIssueTask(ctx, tr, automation.IssueInput{Project: "grupo/api", IID: 7, Title: "x", Author: "ana"})
	a.Auto.Wait()
	if got := pooled(t, a, tr.ID); len(got) != 1 {
		t.Errorf("a tarefa pegou a reserva: %+v", got)
	}
	if err := a.Auto.KeepWarm(ctx); err != nil {
		t.Fatal(err)
	}
	if got := pooled(t, a, tr.ID); len(got) != 0 {
		t.Errorf("a reserva ficou: %+v", got)
	}
}

// A reserva guarda o Docker com que nasceu, mesmo que o blueprint o tenha tirado.
func TestReservaQueNasceuComDocker(t *testing.T) {
	a := cptest.SetupAuto(t, cptest.Accounts{Username: "ana"})
	ctx := context.Background()
	stack := cp.Blueprint{ID: "stack", Name: "Stack", SessionInit: "claude", Docker: true, Source: cp.BlueprintSnapshot}
	if err := a.Store.CreateBlueprint(ctx, stack); err != nil {
		t.Fatal(err)
	}
	tr, _, err := a.Auto.CreateTrigger(ctx, a.Ana, automation.CreateTriggerRequest{RepoURL: "https://gitlab.com/grupo/api.git", Blueprint: "stack"})
	if err != nil {
		t.Fatal(err)
	}
	setWarm(t, a, tr.ID, 1)
	if err := a.Auto.KeepWarm(ctx); err != nil {
		t.Fatal(err)
	}
	born := pooled(t, a, tr.ID)
	stack.Docker = false
	err = errors.Join(
		a.Store.DeleteBlueprint(ctx, "stack"), a.Store.CreateBlueprint(ctx, stack),
		a.Store.SetOrganization(ctx, cp.Organization{Name: "Acme", Policy: cp.TeamPolicy{Sandbox: cp.SandboxRules{Docker: new(false)}}}),
	)
	if err != nil || len(born) != 1 {
		t.Fatalf("%+v %v", born, err)
	}
	if sb, err := a.Svc.ClaimWarm(ctx, a.Ana, tr.ID, "stack", born[0].ConnectionID, "", cp.VariableChoice{}); !errors.Is(err, cp.ErrInvalidInput) || sb.ID != born[0].ID {
		t.Errorf("a tarefa recebeu a reserva: %+v %v", sb, err)
	}
	if err := a.Store.DeleteSandbox(ctx, born[0].ID); err != nil {
		t.Fatal(err)
	}
	if err := a.Store.CreateSandbox(ctx, born[0], cp.Quota{}); err != nil { // de volta à reserva
		t.Fatal(err)
	}
	if err := a.Auto.KeepWarm(ctx); err != nil {
		t.Fatal(err)
	}
	a.Svc.Wait()
	got := pooled(t, a, tr.ID)
	if len(got) != 1 || got[0].ID == born[0].ID || got[0].Docker == nil || *got[0].Docker {
		t.Errorf("a reserva não foi trocada: %+v", got)
	}
}

// Uma versão nova do blueprint tem outra imagem: a reserva da anterior sai.
func TestReservaDeImagemAnteriorNaoServe(t *testing.T) {
	a := cptest.SetupAuto(t, cptest.Accounts{Username: "ana"})
	ctx := t.Context()
	tr, _, err := a.Auto.CreateTrigger(ctx, a.Ana, automation.CreateTriggerRequest{RepoURL: "https://gitlab.com/grupo/api.git", Blueprint: "linux-claude"})
	if err != nil {
		t.Fatal(err)
	}
	setWarm(t, a, tr.ID, 1)
	if err := a.Auto.KeepWarm(ctx); err != nil {
		t.Fatal(err)
	}
	a.Svc.Wait()
	born := pooled(t, a, tr.ID)[0]
	// Como se ela tivesse nascido de uma imagem construída antes.
	old := born
	old.ImageDigest = cptest.DigestOf("anterior")
	if err := errors.Join(a.Store.DeleteSandbox(ctx, born.ID), a.Store.CreateSandbox(ctx, old, cp.Quota{})); err != nil {
		t.Fatal(err)
	}
	if err := a.Svc.CheckReserve(ctx, old); !errors.Is(err, cp.ErrInvalidInput) {
		t.Fatalf("a tarefa a receberia: %v", err)
	}
	if err := a.Auto.KeepWarm(ctx); err != nil {
		t.Fatal(err)
	}
	a.Svc.Wait()
	if got := pooled(t, a, tr.ID); len(got) != 1 || got[0].ID == born.ID || got[0].ImageDigest != "" {
		t.Errorf("a reserva não foi trocada: %+v", got)
	}
	browser := pooled(t, a, tr.ID)[0]
	browser.Browser = true
	if err := a.Svc.CheckReserve(ctx, browser); !errors.Is(err, cp.ErrInvalidInput) {
		t.Errorf("a reserva tem o navegador, e o blueprint não o liga mais: %v", err)
	}
	old.Blueprint = "sumiu"
	if err := a.Svc.CheckReserve(ctx, old); !errors.Is(err, cp.ErrInvalidInput) {
		t.Errorf("blueprint apagado: %v", err)
	}
}
