package blueprints_test

import (
	"context"
	"errors"
	"io"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/network"
	"remote-agents/internal/controlplane/provider"
	"remote-agents/internal/protocol"
)

// restrict liga as listas à instalação, que alcança pypi.org e ghcr.io, e deixa ao
// blueprint do teste só o pypi.org.
func (e *upkeepEnv) restrict(t *testing.T) *network.Service {
	t.Helper()
	n := network.New(e.Store, e.Svc, cptest.QuietLog())
	n.Agents, n.Blueprints = e.Svc.AgentHosts, e.Blueprints.UserBlueprint
	n.Identify(func(ctx context.Context) ([]provider.Endpoint, error) { return e.Prov.Endpoints(ctx, "sandboxes") })
	e.Svc.UseNetwork(n)
	if _, err := n.Sync(t.Context(), protocol.EgressSync{Base: []string{"pypi.org", "ghcr.io"}, Identifies: true}); err != nil {
		t.Fatal(err)
	}
	if err := e.Store.SetNetworkIdentity(t.Context(), cp.NetworkIdentity{State: cp.IdentityOK, CheckedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if _, err := n.SetList(t.Context(), e.Ana, e.id, network.ListRequest{Hosts: []string{"pypi.org"}}); err != nil {
		t.Fatal(err)
	}
	return n
}

// checkTrialNetwork confere o que o proxy recebe de quem conecta da sandbox de teste.
func (e *upkeepEnv) checkTrialNetwork(t *testing.T, n *network.Service) cp.Sandbox {
	t.Helper()
	trials := e.trials(t)
	if len(trials) != 1 {
		t.Fatalf("a sandbox de teste: %+v", trials)
	}
	e.Prov.Join(provider.Endpoint{IPs: []string{"10.0.0.9"}, Sandbox: trials[0].ID})
	caller, err := n.Caller(t.Context(), "10.0.0.9")
	if err != nil || caller.Kind != protocol.CallerSandbox || caller.Sandbox != trials[0].ID {
		t.Fatalf("quem conecta: %+v %v", caller, err)
	}
	if !slices.Contains(caller.Allow, "pypi.org") || slices.Contains(caller.Allow, "ghcr.io") {
		t.Fatalf("o teste só alcança a lista do blueprint: %v", caller.Allow)
	}
	return trials[0]
}

func TestSandboxDeTesteSoAlcancaALista(t *testing.T) {
	e := upkeepSetup(t, nil)
	n := e.restrict(t)
	e.save(t, e.Ana, 0, onlyFiles, "")
	e.pass(t, 2)
	sb := e.checkTrialNetwork(t, n)
	for _, user := range []cp.User{e.Ana, e.Admin} {
		if _, err := n.Sandbox(t.Context(), user, sb.ID); !errors.Is(err, cp.ErrNotFound) {
			t.Errorf("as recusas dela não aparecem para %s: %v", user.Name, err)
		}
	}
}

func TestAtualizacaoAutomaticaNaoMudaALista(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := refreshSetup(t, nil)
		n := e.restrict(t)
		before, err := e.Store.NetworkList(t.Context(), e.id)
		if err != nil {
			t.Fatal(err)
		}
		same := func(when string) {
			t.Helper()
			now, err := e.Store.NetworkList(t.Context(), e.id)
			if err != nil || now == nil || now.Revision != before.Revision || !slices.Equal(now.Hosts, before.Hosts) {
				t.Fatalf("%s: %+v %v, antes %+v", when, now, err, before)
			}
		}
		time.Sleep(8 * 24 * time.Hour)
		e.answer(protocol.Trial{})
		e.mu.Lock()
		e.result.Done = false // o teste fica em curso
		e.mu.Unlock()
		e.pass(t, 3)
		e.checkTrialNetwork(t, n)
		e.answer(protocol.Trial{Passed: true})
		e.pass(t, 3)
		if d := e.detail(t); d.Version != 2 || !d.Versions[0].Automatic {
			t.Fatalf("a versão automática não entrou: %+v", d.Versions[0])
		}
		same("versão que passou")

		// A que falha também não mexe na lista.
		e.Builder.Build = func(provider.BuildRequest, io.Writer) error { return errors.New("o pacote sumiu") }
		time.Sleep(8 * 24 * time.Hour)
		e.pass(t, 5)
		if run := e.last(t); run.State != cp.RunFailed || e.detail(t).Version != 2 {
			t.Fatalf("a segunda atualização deveria falhar: %+v", run)
		}
		same("versão que falhou")
	})
}
