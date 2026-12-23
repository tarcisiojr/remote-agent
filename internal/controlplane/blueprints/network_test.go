package blueprints_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/blueprints"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/network"
	"remote-agents/internal/protocol"
)

// narrowed é o ambiente com as listas por blueprint, e "fechado", que só alcança o pypi.org.
func narrowed(t *testing.T) (cptest.Env, *network.Service) {
	t.Helper()
	e := roomy(t)
	ctx := t.Context()
	n := network.New(e.Store, e.Svc, cptest.QuietLog())
	n.Agents, n.Blueprints = e.Svc.AgentHosts, e.Blueprints.UserBlueprint
	e.Svc.UseNetwork(n)
	if _, err := n.Sync(ctx, protocol.EgressSync{Base: []string{"pypi.org", "ghcr.io"}, Identifies: true}); err != nil {
		t.Fatal(err)
	}
	closed := cp.Blueprint{ID: "fechado", Name: "Fechado", SessionInit: "claude", Source: cp.BlueprintSnapshot, CreatedBy: e.Ana.ID, CreatedAt: time.Now(), Network: []string{"pypi.org"}}
	if err := e.Store.CreateBlueprint(ctx, closed); err != nil {
		t.Fatal(err)
	}
	return e, n
}

func listOf(t *testing.T, e cptest.Env, id string) []string {
	t.Helper()
	list, err := e.Store.NetworkList(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if list == nil {
		return nil
	}
	return list.Hosts
}

// O agente não chega, por nenhum caminho dele, a um destino que a sandbox não alcança.
func TestAgenteNaoAmpliaARede(t *testing.T) {
	e, n := narrowed(t)
	ctx := t.Context()
	sb, err := e.Svc.CreateSandbox(ctx, e.Ana, cp.CreateSandboxRequest{Blueprint: "fechado", RepoURL: autoRepo})
	e.Svc.Wait()
	if err != nil {
		t.Fatal(err)
	}
	reaches := func(sb cp.Sandbox) bool {
		t.Helper()
		hosts, err := n.SandboxHosts(ctx, sb)
		if err != nil || !slices.Contains(hosts, "pypi.org") {
			t.Fatalf("%v %v", hosts, err)
		}
		return slices.Contains(hosts, "ghcr.io")
	}
	if env, err := e.Blueprints.AgentEnvironment(ctx, sb.ID); err != nil || slices.Contains(env.Network, "ghcr.io") || !slices.Contains(env.Network, "pypi.org") {
		t.Fatalf("o agente lê a rede que tem: %v %v", env.Network, err)
	}

	// Escolher um mais aberto para as próximas.
	if _, err := e.Blueprints.AgentUse(ctx, sb.ID, "linux-claude"); !errors.Is(err, cp.ErrInvalidInput) || !strings.Contains(err.Error(), "não alcança") {
		t.Fatalf("AgentUse: %v", err)
	}
	// Trocar a sandbox por uma mais aberta: ela nasce, com o alcance da atual.
	moved, err := e.Svc.MoveSandbox(ctx, e.Ana, sb.ID, "linux-claude", true, nil)
	e.Svc.Wait()
	if err != nil || moved.NetworkLimit == nil || reaches(moved) {
		t.Fatalf("troca: %v %v", moved.NetworkLimit, err)
	}
	if id, err := e.Store.RepoBlueprint(ctx, e.Ana.ID, cp.RepoKey(autoRepo)); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("a troca virou a escolha das próximas, que nasceriam sem o limite: %q %v", id, err)
	}
	// Voltar não apaga o limite; e outra troca continua dentro dele.
	again, err := e.Svc.MoveSandbox(ctx, e.Ana, moved.ID, "fechado", true, nil)
	e.Svc.Wait()
	if err != nil || !slices.Equal(again.NetworkLimit, moved.NetworkLimit) {
		t.Fatalf("de volta: %v %v", again.NetworkLimit, err)
	}
	// Guardar a sandbox num blueprint novo leva a lista e o limite.
	saved, err := e.Blueprints.AgentCreate(ctx, again.ID, blueprints.SaveRequest{Name: "Do agente"})
	if err != nil || !slices.Equal(listOf(t, e, saved.ID), []string{"pypi.org"}) {
		t.Fatalf("blueprint do agente: %v %v", listOf(t, e, saved.ID), err)
	}
	if _, err := e.Blueprints.AgentUse(ctx, again.ID, saved.ID); err != nil {
		t.Fatalf("o que não alcança mais, ele escolhe: %v", err)
	}
	// A pessoa, criando uma sandbox, usa a rede do blueprint.
	if free, err := e.Svc.CreateSandbox(ctx, e.Ana, cp.CreateSandboxRequest{Blueprint: "linux-claude"}); err != nil || !reaches(free) {
		t.Fatalf("escolha da pessoa: %v", err)
	}
	e.Svc.Wait()
}

func TestCopiaLevaALista(t *testing.T) {
	e, _ := narrowed(t)
	ctx := t.Context()
	copied, err := e.Blueprints.Duplicate(ctx, e.Bia, "fechado")
	if err != nil || !slices.Equal(listOf(t, e, copied.ID), []string{"pypi.org"}) {
		t.Fatalf("%v %v", listOf(t, e, copied.ID), err)
	}
	if free, err := e.Blueprints.Duplicate(ctx, e.Ana, "linux-claude"); err != nil || listOf(t, e, free.ID) != nil {
		t.Fatalf("sem lista, a cópia também não tem: %v", err)
	}
}

// Logo após um reinício não se sabe até onde a organização alcança, e o fechado pareceria
// igual aos outros: o agente que tentasse nessa hora sairia do limite para sempre.
func TestAgenteNaoAmpliaAposUmReinicio(t *testing.T) {
	e, _ := narrowed(t)
	ctx := t.Context()
	sb, err := e.Svc.CreateSandbox(ctx, e.Ana, cp.CreateSandboxRequest{Blueprint: "fechado", RepoURL: autoRepo})
	e.Svc.Wait()
	if err != nil {
		t.Fatal(err)
	}
	restarted := network.New(e.Store, e.Svc, cptest.QuietLog())
	restarted.Agents, restarted.Blueprints = e.Svc.AgentHosts, e.Blueprints.UserBlueprint
	e.Svc.UseNetwork(restarted)

	if _, err := e.Blueprints.AgentUse(ctx, sb.ID, "linux-claude"); !errors.Is(err, network.ErrNotReady) {
		t.Fatalf("AgentUse: %v", err)
	}
	if _, err := e.Svc.MoveSandbox(ctx, e.Ana, sb.ID, "linux-claude", true, nil); !errors.Is(err, network.ErrNotReady) {
		t.Fatalf("troca: %v", err)
	}
	e.Svc.Wait()
	if kept, err := e.Store.GetSandbox(ctx, sb.ID); err != nil || kept.Blueprint != "fechado" || kept.State != cp.StateRunning {
		t.Fatalf("a sandbox segue como estava: %+v %v", kept, err)
	}
}

// A troca grava quais nomes do limite quem administra liberou: a lista do blueprint não basta.
func TestTrocaGuardaOsNomesCompletos(t *testing.T) {
	e, n := narrowed(t)
	ctx := t.Context()
	n.AllBlueprints = func(context.Context) ([]cp.Blueprint, error) { return nil, nil }
	at := time.Now().UTC()
	for _, c := range []struct{ blueprint, host string }{{"fechado", "git.corp.example"}, {"linux-claude", "novo.corp.example"}} {
		q, err := e.Store.CreateNetworkRequest(ctx, cp.NetworkRequest{ID: "nrq-" + c.host, BlueprintID: c.blueprint, Host: c.host, Reason: "r", RequestedBy: e.Ana.ID, CreatedAt: at, ExpiresAt: at.Add(time.Hour)}, 9)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := e.Store.DecideNetworkRequest(ctx, q.ID, cp.NetworkDecision{Status: cp.RequestApproved, At: at, Grant: &cp.NetworkGrant{BlueprintID: c.blueprint, Host: c.host, CreatedAt: at}}); err != nil {
			t.Fatal(err)
		}
	}
	list, err := e.Store.NetworkList(ctx, "fechado")
	if err != nil {
		t.Fatal(err)
	}
	list.Hosts = []string{"pypi.org", "git.corp.example"}
	if _, err := e.Store.PutNetworkList(ctx, *list); err != nil {
		t.Fatal(err)
	}
	sb, err := e.Svc.CreateSandbox(ctx, e.Ana, cp.CreateSandboxRequest{Blueprint: "fechado"})
	e.Svc.Wait()
	if err != nil {
		t.Fatal(err)
	}
	moved, err := e.Svc.MoveSandbox(ctx, e.Ana, sb.ID, "linux-claude", true, nil)
	e.Svc.Wait()
	if err != nil || len(moved.NetworkLimit) != 2 || !slices.Equal(moved.NetworkLimitExact, []string{"git.corp.example"}) {
		t.Fatalf("troca: %v %v %v", moved.NetworkLimit, moved.NetworkLimitExact, err)
	}
}
