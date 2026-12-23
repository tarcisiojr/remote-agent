package network

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/provider"
	"remote-agents/internal/controlplane/storetest"
	"remote-agents/internal/protocol"
)

var quiet = cptest.QuietLog()

func TestDeQuemEOEndereco(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.sandbox(t, "sbx-a", "bp-a", "10.0.0.1", nil)
		w.sandbox(t, "sbx-b", "bp-a", "10.0.0.2", nil)
		w.up = append(w.up,
			provider.Endpoint{IPs: []string{"10.0.0.3"}, Build: true},
			provider.Endpoint{IPs: []string{"10.0.0.4"}},                                       // de ninguém que se conheça
			provider.Endpoint{IPs: []string{"10.0.0.2"}, Sandbox: "sbx-velha", Stopping: true}, // o antigo dono, saindo
			provider.Endpoint{IPs: []string{"10.0.0.5"}, Sandbox: "sbx-a"}, provider.Endpoint{IPs: []string{"10.0.0.5"}, Sandbox: "sbx-b"},
			provider.Endpoint{IPs: []string{"10.0.0.6"}, Sandbox: "sbx-apagada"},
			provider.Endpoint{IPs: []string{"10.0.0.7"}, Sandbox: "sbx-a", Stopping: true},
		)
		w.agents.Installing = []string{"instalar.example"}
		w.restrict(t, "bp-a")
		for ip, want := range map[string]string{
			"10.0.0.1": "sandbox sbx-a", "10.0.0.2": "sandbox sbx-b", "10.0.0.3": "build ", "10.0.0.4": "unknown ",
			"10.0.0.5": "ambiguous ", "10.0.0.6": "unknown ", "10.0.0.7": "sandbox sbx-a", "10.0.0.9": "unknown ", "não é um IP": "unknown ",
		} {
			got, err := w.Caller(t.Context(), ip)
			if err != nil || got.Kind+" "+got.Sandbox != want {
				t.Errorf("%s: %+v %v", ip, got, err)
			}
			if got.Kind != protocol.CallerSandbox && got.Kind != protocol.CallerBuild && (got.Allow == nil || len(got.Allow) != 0) {
				t.Errorf("%s: sem dono, nada passa: %+v", ip, got)
			}
			// A construção segue a organização, com os destinos da instalação do agente.
			if got.Kind == protocol.CallerBuild && (!cp.HostWithin(got.Allow, "pypi.org") || !cp.HostWithin(got.Allow, "instalar.example")) {
				t.Errorf("construção: %+v", got)
			}
		}
	})
}

func TestUmaListagemServeATodos(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.sandbox(t, "sbx-a", "bp-a", "10.0.0.1", nil)
		ask := func(n int) {
			var all sync.WaitGroup
			for range n {
				all.Go(func() {
					if got, err := w.Caller(t.Context(), "10.0.0.1"); err != nil || got.Sandbox != "sbx-a" {
						t.Errorf("%+v %v", got, err)
					}
				})
			}
			all.Wait()
		}
		w.listings = 0
		ask(50)
		if w.listings != 1 {
			t.Fatalf("%d listagens para o mesmo segundo", w.listings)
		}
		time.Sleep(listingAge)
		ask(50)
		if w.listings != 2 {
			t.Fatalf("%d listagens em dois segundos", w.listings)
		}
	})
}

func TestQuemAcabouDeSubirNaoERecusado(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.sandbox(t, "sbx-a", "bp-a", "10.0.0.1", nil)
		w.allows(t, "10.0.0.1", "api.modelo.example", "ghcr.io", ".github.com", "proxy.golang.org", "pypi.org", "sum.golang.org")
		started := time.Now()
		go func() {
			time.Sleep(1500 * time.Millisecond)
			w.directory.turn <- struct{}{}
			w.up = append(w.up, provider.Endpoint{IPs: []string{"10.0.0.8"}, Sandbox: "sbx-a"})
			<-w.directory.turn
		}()
		if got, err := w.Caller(t.Context(), "10.0.0.8"); err != nil || got.Sandbox != "sbx-a" || time.Since(started) > newcomerWait {
			t.Fatalf("%+v %v depois de %v", got, err, time.Since(started))
		}
		// Quem não é de ninguém também recebe resposta, sem prender o proxy.
		started = time.Now()
		if got, err := w.Caller(t.Context(), "10.0.0.99"); err != nil || got.Kind != protocol.CallerUnknown || time.Since(started) > newcomerWait+time.Second {
			t.Fatalf("%+v %v depois de %v", got, err, time.Since(started))
		}
	})
}

func TestConsultaComOProvedorFora(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.down = errors.New("provedor fora")
		if _, err := w.Caller(t.Context(), "10.0.0.1"); !errors.Is(err, w.down) {
			t.Fatalf("a falha não vira resposta: %v", err)
		}
		w.down = nil
		gone, cancel := context.WithCancel(t.Context())
		go func() { time.Sleep(time.Second / 2); cancel() }()
		if _, err := w.Caller(gone, "10.0.0.1"); !errors.Is(err, context.Canceled) {
			t.Fatalf("quem desistiu enquanto esperava: %v", err)
		}
		w.directory.turn <- struct{}{}
		if _, err := w.Caller(gone, "10.0.0.1"); !errors.Is(err, context.Canceled) {
			t.Fatalf("quem desistiu na fila: %v", err)
		}
	})
}

func TestEstadoDaIdentificacao(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.now = time.Now
		w.sandbox(t, "sbx-a", "bp-a", "10.0.0.1", nil)
		state := func(want string) {
			t.Helper()
			if got, err := w.Identity(t.Context()); err != nil || got.State != want {
				t.Fatalf("%+v %v, esperado %s", got, err, want)
			}
		}
		round := func(sources ...string) { time.Sleep(15 * time.Second); w.sync(t, sources...) }

		round()
		state(cp.IdentityOK)
		round("10.9.9.9") // uma construção que já acabou
		state(cp.IdentityOK)
		round("10.0.0.1", "10.9.9.9")
		round("10.9.9.9")
		state(cp.IdentityOK)
		round("10.9.9.9")
		state(cp.IdentityFailing)
		if got := w.audit.last(); got != "network.identity : de ok para failing" {
			t.Fatal(got)
		}
		round() // sem tráfego, continua o que se sabia
		state(cp.IdentityFailing)
		round("10.0.0.1")
		state(cp.IdentityOK)

		// O provedor e o banco fora não mudam o que se sabe, nem derrubam a sincronia.
		w.down = errors.New("provedor fora")
		round("10.9.9.9")
		round("10.9.9.9")
		state(cp.IdentityOK)
		w.down = nil
		w.store.Fail("SetNetworkIdentity")
		round("10.9.9.9")
		round("10.9.9.9")
		state(cp.IdentityOK)
		w.store.Fail("NetworkIdentity")
		round("10.9.9.9")
		if _, err := w.SetList(t.Context(), dev, "bp-a", ListRequest{Hosts: []string{}}); !errors.Is(err, storetest.ErrInjected) {
			t.Fatalf("sem saber, a primeira lista espera: %v", err)
		}
		w.store.Fail()

		// O que não muda só é gravado de vez em quando.
		round("10.0.0.1")
		before, _ := w.Identity(t.Context())
		round("10.0.0.1")
		if again, _ := w.Identity(t.Context()); !again.CheckedAt.Equal(before.CheckedAt) {
			t.Fatal("gravou de novo sem mudar")
		}
		time.Sleep(identityRefresh)
		w.sync(t, "10.0.0.1")
		if again, _ := w.Identity(t.Context()); !again.CheckedAt.After(before.CheckedAt) {
			t.Fatal("a data da conferência envelheceu")
		}
	})
}

func TestProxyAntigoComListas(t *testing.T) {
	w := newWorld(t)
	old := protocol.EgressSync{Base: base}
	if p, err := w.Sync(t.Context(), old); err != nil || len(p.Allow) == 0 {
		t.Fatalf("sem listas, ele continua servindo: %+v %v", p, err)
	}
	w.restrict(t, "bp-a", "pypi.org")
	if _, err := w.Sync(t.Context(), old); !errors.Is(err, ErrOldProxy) || !strings.Contains(err.Error(), "atualize") {
		t.Fatalf("com listas: %v", err)
	}
	if p := w.sync(t); !p.Narrowed {
		t.Fatal("o proxy novo precisa saber que há listas")
	}
}
