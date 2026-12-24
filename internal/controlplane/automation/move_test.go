package automation_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"remote-agents/internal/agenttoken"
	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/automation"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/scm"
	"remote-agents/internal/protocol"
)

// bigger cria um blueprint com Docker e mais memória, visível para todos.
func bigger(t *testing.T, a cptest.AutoEnv) {
	t.Helper()
	err := a.Store.CreateBlueprint(context.Background(), cp.Blueprint{
		ID: "maior", Name: "Linux + Docker", SessionInit: "claude", MemoryMB: 6144, Docker: true, Source: cp.BlueprintSnapshot,
	})
	if err != nil {
		t.Fatal(err)
	}
}

// runningTask abre a tarefa da issue 7 e espera ela rodar.
func runningTask(t *testing.T, a cptest.AutoEnv) (cp.Trigger, cp.Task) {
	t.Helper()
	ctx := context.Background()
	tr, _ := cptest.NewTrigger(t, a)
	if _, err := a.Auto.StartIssueTask(ctx, tr, automation.IssueInput{Project: "grupo/api", IID: 7, Author: "ana", Title: "Subir a stack"}); err != nil {
		t.Fatal(err)
	}
	a.Auto.Wait()
	a.Svc.Wait()
	task, _ := a.Store.FindTaskByIssue(ctx, tr.ID, 7)
	if task.State != cp.TaskRunning {
		t.Fatalf("tarefa: %+v", task)
	}
	return tr, task
}

func TestAgenteTrocaPorSandboxMaiorSemPerderATarefa(t *testing.T) {
	a := cptest.SetupAuto(t, cptest.Accounts{Username: "ana"})
	a.Auto.PublicURL = "https://agentes.exemplo"
	bigger(t, a)
	ctx := context.Background()
	tr, task := runningTask(t, a)
	old := task.SandboxID

	moved, err := a.Auto.MoveSandbox(ctx, old, "", "maior", "o projeto sobe Postgres e Keycloak com Docker")
	if err != nil || moved.ID == old || moved.Blueprint != "maior" {
		t.Fatalf("MoveSandbox = %+v, %v", moved, err)
	}
	a.Svc.Wait()
	a.Auto.Wait()

	got, _ := a.Store.FindTaskByIssue(ctx, tr.ID, 7)
	if got.SandboxID != moved.ID || got.State != cp.TaskRunning || got.Session != "issue-7" {
		t.Fatalf("a tarefa deveria seguir na sandbox nova: %+v", got)
	}
	if _, err := a.Store.GetSandbox(ctx, old); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("a sandbox anterior deveria sumir: %v", err)
	}
	for _, call := range []string{"stop ref-" + old, "copy ra-cfg-" + old + " ra-cfg-" + moved.ID, "create " + moved.ID} {
		if !slices.Contains(a.Prov.Calls, call) {
			t.Errorf("faltou %q em %v", call, a.Prov.Calls)
		}
	}
	spec := a.Prov.Specs[len(a.Prov.Specs)-1]
	if spec.TemplateVolume != "ra-ws-"+old || spec.Env[cp.MovedEnv] != old || spec.Env[cp.MovedContinueEnv] != "" || !spec.Docker || spec.MemoryMB != 6144 {
		t.Fatalf("spec da sandbox nova: %+v", spec)
	}
	last := a.Sessions.Created[len(a.Sessions.Created)-1]
	if !strings.HasPrefix(last, moved.ID+"|issue-7|claude --resume=") || !strings.Contains(last, "siga de onde parou") {
		t.Fatalf("sessão na sandbox nova: %s", last)
	}
	comment := a.Commenter.Comments[len(a.Commenter.Comments)-1]
	if !strings.Contains(comment, "o projeto sobe Postgres") || !strings.Contains(comment, "agentes.exemplo/#/sandbox/"+moved.ID) {
		t.Fatalf("comentário: %s", comment)
	}
}

func TestTrocaDeSandboxRecusaPedidosRuins(t *testing.T) {
	a := cptest.SetupAuto(t, cptest.Accounts{Username: "ana"})
	bigger(t, a)
	ctx := context.Background()
	_, task := runningTask(t, a)
	for name, call := range map[string][2]string{
		"sem motivo":      {"maior", " "},
		"mesmo blueprint": {"linux-claude", "mais memória"},
		"inexistente":     {"nao-existe", "mais memória"},
	} {
		if _, err := a.Auto.MoveSandbox(ctx, task.SandboxID, "", call[0], call[1]); err == nil {
			t.Errorf("%s: deveria recusar", name)
		}
	}
	if _, err := a.Auto.MoveSandbox(ctx, "sbx-nao-existe", "", "maior", "mais memória"); err == nil {
		t.Error("sandbox inexistente")
	}
}

func TestTrocaQueFalhaVoltaParaASandboxAnterior(t *testing.T) {
	a := cptest.SetupAuto(t, cptest.Accounts{Username: "ana"})
	bigger(t, a)
	ctx := context.Background()
	tr, task := runningTask(t, a)
	a.Prov.Fail["copy"] = errors.New("disco cheio")

	if _, err := a.Auto.MoveSandbox(ctx, task.SandboxID, "", "maior", "preciso de Docker"); err != nil {
		t.Fatal(err)
	}
	a.Svc.Wait()
	a.Auto.Wait()

	got, _ := a.Store.FindTaskByIssue(ctx, tr.ID, 7)
	sb, _ := a.Store.GetSandbox(ctx, task.SandboxID)
	if got.SandboxID != task.SandboxID || sb.State != cp.StateRunning {
		t.Fatalf("deveria voltar à sandbox anterior: tarefa %+v, sandbox %s", got, sb.State)
	}
	last := a.Sessions.Created[len(a.Sessions.Created)-1]
	if !strings.HasPrefix(last, task.SandboxID+"|issue-7|") || !strings.Contains(last, "disco cheio") {
		t.Fatalf("sessão de volta: %s", last)
	}
}

func TestTrocaForaDeTarefaContinuaAConversaMaisRecente(t *testing.T) {
	a := cptest.SetupAuto(t, cptest.Accounts{Username: "ana"})
	bigger(t, a)
	ctx := context.Background()
	sb := cptest.RunningSandbox(t, a.Env)

	moved, err := a.Auto.MoveSandbox(ctx, sb.ID, "", "maior", "compilar o projeto precisa de mais memória")
	if err != nil {
		t.Fatal(err)
	}
	a.Svc.Wait()
	a.Auto.Wait()
	// Quem continua é o agentd da sandbox nova, na sessão em que a conversa estava.
	for _, created := range a.Sessions.Created {
		if strings.HasPrefix(created, moved.ID+"|") {
			t.Fatalf("o control plane não pode abrir outra sessão na mesma conversa: %s", created)
		}
	}
	if spec := a.Prov.Specs[len(a.Prov.Specs)-1]; spec.Env[cp.MovedContinueEnv] != "true" {
		t.Fatalf("o agentd precisa saber que continua: %v", spec.Env)
	}
}

func TestTrocaQueFalhaForaDeTarefaAvisaNaSessaoQueVoltou(t *testing.T) {
	a := cptest.SetupAuto(t, cptest.Accounts{Username: "ana"})
	// A sandbox que volta reabre a sessão guardada, com a conversa do agente.
	a.Build(cp.Config{AgentKeys: agenttoken.Keys{Current: cptest.Key}, MaxPerUser: 5}, a.Store, a.Prov,
		cptest.LiveAll{Store: a.Store, Sessions: []protocol.SessionInfo{{Name: "s1"}}}, nil)
	a.BuildAuto(a.Store, cptest.Accounts{Username: "ana"})
	bigger(t, a)
	ctx := context.Background()
	sb := cptest.RunningSandbox(t, a.Env)
	a.Prov.Fail["copy"] = errors.New("disco cheio")

	if _, err := a.Auto.MoveSandbox(ctx, sb.ID, "", "maior", "preciso de Docker"); err != nil {
		t.Fatal(err)
	}
	a.Svc.Wait()
	a.Auto.Wait()
	if len(a.Sessions.Inputs) != 1 || !strings.Contains(a.Sessions.Inputs[0], "s1") || !strings.Contains(a.Sessions.Inputs[0], "disco cheio") {
		t.Fatalf("aviso: %v", a.Sessions.Inputs)
	}
	for _, created := range a.Sessions.Created {
		if strings.HasPrefix(created, sb.ID+"|") {
			t.Fatalf("nenhuma sessão nova sobre a mesma conversa: %s", created)
		}
	}
}

func TestTrocaQueFalhaSemSessaoAbreUmaQueContinua(t *testing.T) {
	a := cptest.SetupAuto(t, cptest.Accounts{Username: "ana"})
	bigger(t, a)
	ctx := context.Background()
	sb := cptest.RunningSandbox(t, a.Env)
	a.Prov.Fail["create"] = errors.New("sem memória")

	if _, err := a.Auto.MoveSandbox(ctx, sb.ID, "", "maior", "preciso de Docker"); err != nil {
		t.Fatal(err)
	}
	a.Svc.Wait()
	a.Auto.Wait()
	last := a.Sessions.Created[len(a.Sessions.Created)-1]
	if !strings.HasPrefix(last, sb.ID+"|continua|claude --continue $'") || !strings.Contains(last, "sem memória") {
		t.Fatalf("sessão: %s", last)
	}
}

// Sem o gatilho, a tarefa não segue para a sandbox nova, mas a origem sim.
func TestTrocaLevaAOrigemMesmoSemOGatilho(t *testing.T) {
	ctx := context.Background()
	a := cptest.SetupAuto(t, cptest.Accounts{Username: "ana"})
	bigger(t, a)
	tr, task := runningTask(t, a)
	if err := a.Store.DeleteTrigger(ctx, tr.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Auto.MoveSandbox(ctx, task.SandboxID, "", "maior", "preciso de Docker"); err != nil {
		t.Fatal(err)
	}
	a.Svc.Wait()
	a.Auto.Wait()
	list, _ := a.Store.ListSandboxes(ctx, cp.OwnedBy(task.OwnerID))
	if len(list) != 1 || list[0].ID == task.SandboxID || list[0].OriginTask != task.ID {
		t.Errorf("%+v", list)
	}
}

func TestTrocaQueNaoConsegueSeguirMarcaATarefa(t *testing.T) {
	ctx := context.Background()
	for name, c := range map[string]struct {
		prepare func(cptest.AutoEnv)
		want    string
	}{
		"sessão não abre": {func(a cptest.AutoEnv) { a.Sessions.CreateErr = errors.New("relay fora") }, "relay fora"},
		"nem a nova nem a anterior": {func(a cptest.AutoEnv) {
			a.Prov.Fail["create"], a.Prov.Fail["start"] = errors.New("nó cheio"), errors.New("nó cheio")
		}, "nó cheio"},
	} {
		a := cptest.SetupAuto(t, cptest.Accounts{Username: "ana"})
		bigger(t, a)
		tr, task := runningTask(t, a)
		c.prepare(a)
		if _, err := a.Auto.MoveSandbox(ctx, task.SandboxID, "", "maior", "preciso de Docker"); err != nil {
			t.Fatal(err)
		}
		a.Svc.Wait()
		a.Auto.Wait()
		got, _ := a.Store.FindTaskByIssue(ctx, tr.ID, 7)
		if got.State != cp.TaskFailed || !strings.Contains(got.Detail, c.want) {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

func TestTrocaSegueMesmoSemPoderComentarNaIssue(t *testing.T) {
	ctx := context.Background()
	a := cptest.SetupAuto(t, cptest.Accounts{Username: "ana"})
	bigger(t, a)
	tr, task := runningTask(t, a)
	a.Commenter.Err = scm.ErrUnauthorized
	moved, err := a.Auto.MoveSandbox(ctx, task.SandboxID, "", "maior", "preciso de Docker")
	if err != nil {
		t.Fatal(err)
	}
	a.Svc.Wait()
	a.Auto.Wait()
	if got, _ := a.Store.FindTaskByIssue(ctx, tr.ID, 7); got.SandboxID != moved.ID || got.State != cp.TaskRunning {
		t.Fatalf("a tarefa segue: %+v", got)
	}
	// Só a pessoa resolve a permissão do token: o aviso fica no gatilho.
	if got, _ := a.Store.GetTrigger(ctx, tr.ID); !strings.Contains(got.LastEvent, "token não deixa o agente comentar") {
		t.Fatalf("aviso no gatilho: %q", got.LastEvent)
	}
}

// crowded é um banco em que outra sandbox toma a última vaga antes da retomada.
type crowded struct{ cp.Store }

func (c crowded) ResumeSandbox(ctx context.Context, id string, from cp.SandboxState, running int) error {
	old, err := c.GetSandbox(ctx, id)
	if err != nil {
		return err
	}
	taken := cp.Sandbox{ID: "sbx-tomou", OwnerID: old.OwnerID, Blueprint: old.Blueprint, Title: "Segredo", State: cp.StateRunning}
	if err := c.CreateSandbox(ctx, taken, cp.Quota{}); err != nil {
		return err
	}
	return c.Store.ResumeSandbox(ctx, id, from, running)
}

// inbox guarda o que chegaria ao canal da pessoa.
type inbox chan string

func (b inbox) Notify(_ context.Context, userID, text string) error {
	b <- userID + "|" + text
	return nil
}

func TestTrocaQueFalhaSemVagaParaVoltarAvisaODono(t *testing.T) {
	ctx := context.Background()
	a := cptest.SetupAuto(t, cptest.Accounts{Username: "ana"})
	a.Build(cp.Config{AgentKeys: agenttoken.Keys{Current: cptest.Key}, MaxPerUser: 5}, crowded{a.Store}, a.Prov, cptest.LiveAll{Store: a.Store}, nil)
	a.BuildAuto(a.Store, cptest.Accounts{Username: "ana"})
	oneRunning(t, a)
	bigger(t, a)
	sent := make(inbox, 5)
	a.Svc.UseNotifier(sent, "")
	sb := cptest.RunningSandbox(t, a.Env)
	a.Prov.Fail["copy"] = errors.New("disco cheio")
	if _, err := a.Auto.MoveSandbox(ctx, sb.ID, "", "maior", "preciso de Docker"); err != nil {
		t.Fatal(err)
	}
	a.Svc.Wait()
	a.Auto.Wait()
	if len(sent) != 1 {
		t.Fatalf("avisos: %d", len(sent))
	}
	if text := <-sent; !strings.HasPrefix(text, a.Ana.ID+"|") || !strings.Contains(text, "ficou suspensa") || strings.Contains(text, "Segredo") {
		t.Fatalf("aviso: %q", text)
	}
}
