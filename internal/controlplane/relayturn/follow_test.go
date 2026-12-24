package relayturn

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"remote-agents/internal/controlplane/provider"
	"remote-agents/internal/standby"
	"remote-agents/internal/standby/remote"
)

// world é o registro, os pods e o Relay de mentira.
type world struct {
	mu       sync.Mutex
	turn     standby.Turn
	reserves int
	pods     []provider.PlatformPod
	addr     string
	moves    int
	label    string
	labels   int
	cuts     []string
	down     map[string]error
	slow     time.Duration // quanto a API do cluster demora
	looks    int
}

func (w *world) set(fn func()) { w.mu.Lock(); defer w.mu.Unlock(); fn() }

func (w *world) Current(context.Context) (standby.Turn, int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.turn, w.reserves, w.down["banco"]
}

func (w *world) Cut(_ context.Context, id string, _ time.Time) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.down["banco"] == nil {
		w.cuts = append(w.cuts, id)
	}
	return w.down["banco"]
}

func (w *world) Pods(ctx context.Context) ([]provider.PlatformPod, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.looks++
	if slow := w.slow; slow > 0 {
		w.mu.Unlock()
		defer w.mu.Lock()
		select {
		case <-time.After(slow):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		return []provider.PlatformPod{{Name: "relay-a", Aware: true}}, nil
	}
	return w.pods, w.down["cluster"]
}

func (w *world) To(_ context.Context, pod string) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.labels++
	if w.down["rótulo"] == nil {
		w.label = pod
	}
	return w.down["rótulo"]
}

func (w *world) Redirect(addr string) { w.set(func() { w.addr = addr; w.moves++ }) }

func (w *world) Revoke(context.Context, string, time.Time) error { return w.down["relay"] }

func follow(w *world) *Follower {
	return &Follower{Books: w, Route: w, Relay: w, Port: "8080", Log: slog.New(slog.DiscardHandler)}
}

// expect confere para onde o tráfego vai depois de o seguidor alcançar o mundo.
func (w *world) expect(t *testing.T, addr, label string) {
	t.Helper()
	time.Sleep(2 * followEvery)
	synctest.Wait()
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.addr != addr || w.label != label {
		t.Errorf("tráfego em %q com o rótulo em %q; queria %q e %q", w.addr, w.label, addr, label)
	}
}

func TestTrafegoAcompanhaAVez(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := &world{down: map[string]error{}, reserves: 1, pods: []provider.PlatformPod{{Name: "relay-a", Aware: true}, {Name: "relay-b", Aware: true}}}
		f := follow(w)
		go f.Run(t.Context())
		w.expect(t, "", "")
		w.set(func() { w.turn = standby.Turn{Epoch: 1, Holder: remote.Holder("relay-a", "10.0.0.1", "x")} })
		w.expect(t, "10.0.0.1:8080", "relay-a")
		var moves int
		w.set(func() { moves = w.moves })
		time.Sleep(time.Minute)
		w.set(func() {
			if w.moves != moves {
				t.Error("cortou as conexões sem que a vez mudasse")
			}
			if w.labels < 4 {
				t.Errorf("o rótulo não é conferido: %d vezes em um minuto", w.labels)
			}
		})
		w.set(func() { w.turn = standby.Turn{Epoch: 2, Holder: remote.Holder("relay-b", "10.0.0.2", "y")} })
		w.expect(t, "10.0.0.2:8080", "relay-b")
		// A mesma réplica que volta com outra vez também corta: a memória dela é outra.
		w.set(func() { w.turn.Epoch++; moves = w.moves })
		w.expect(t, "10.0.0.2:8080", "relay-b")
		w.set(func() {
			if w.moves != moves+1 {
				t.Error("a vez nova não cortou o que era da anterior")
			}
		})
		// Sem banco, segue onde está.
		w.set(func() { w.down["banco"] = errors.New("fora") })
		w.expect(t, "10.0.0.2:8080", "relay-b")
	})
}

func TestRotuloQueFalhaETentadoDeNovo(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, broken := range []string{"rótulo", "cluster"} {
			ctx, stop := context.WithCancel(t.Context())
			w := &world{
				down: map[string]error{broken: errors.New("recusado")}, pods: []provider.PlatformPod{{Name: "relay-a", Aware: true}},
				turn: standby.Turn{Epoch: 1, Holder: remote.Holder("relay-a", "10.0.0.1", "x")},
			}
			f := follow(w)
			go f.Run(ctx)
			w.expect(t, "10.0.0.1:8080", "")
			if f.Routed(ctx) == nil {
				t.Errorf("%s: as sandboxes sem caminho, e a saúde não avisa", broken)
			}
			w.set(func() { delete(w.down, broken) })
			w.expect(t, "10.0.0.1:8080", "relay-a")
			if err := f.Routed(ctx); err != nil {
				t.Errorf("%s: %v", broken, err)
			}
			// Já com o rótulo posto, a conferência de rotina também avisa e se recupera.
			w.set(func() { w.down[broken] = errors.New("recusado") })
			time.Sleep(2 * routeEvery)
			if f.Routed(ctx) == nil {
				t.Errorf("%s: falhou depois, e a saúde não avisa", broken)
			}
			w.set(func() { delete(w.down, broken); w.turn = standby.Turn{Epoch: 2} })
			time.Sleep(2 * routeEvery)
			if err := f.Routed(ctx); err != nil {
				t.Errorf("%s: sem ninguém na vez, quem avisa é outro alerta: %v", broken, err)
			}
			stop()
		}
	})
}

// Voltar a uma versão sem reserva deixa no registro um Relay que já saiu.
func TestPodQueSaiuNaoRecebe(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := &world{
			down: map[string]error{}, pods: []provider.PlatformPod{{Name: "relay-velho"}},
			turn: standby.Turn{Epoch: 1, Holder: remote.Holder("relay-a", "10.0.0.1", "x")},
		}
		go follow(w).Run(t.Context())
		w.expect(t, "", "")
	})
}

func TestSoAssumeSemRelayAntigoNoAr(t *testing.T) {
	w := &world{down: map[string]error{}, pods: []provider.PlatformPod{{Name: "relay-a", Aware: true}}}
	if err := Clear(t.Context(), w); err != nil {
		t.Error(err)
	}
	w.pods = append(w.pods, provider.PlatformPod{Name: "relay-velho"})
	if err := Clear(t.Context(), w); err == nil || !strings.Contains(err.Error(), "relay-velho") {
		t.Errorf("%v", err)
	}
	w.down["cluster"] = errors.New("https://10.0.0.1 recusou")
	if err := Clear(t.Context(), w); err == nil || strings.Contains(err.Error(), "10.0.0.1") {
		t.Errorf("sem saber, não assume: %v", err)
	}
}

func TestCorteDeAcessoFicaRegistrado(t *testing.T) {
	for name, tt := range map[string]struct {
		held bool
		down []string
		fail bool
	}{
		"tudo no ar":                   {held: true},
		"Relay fora, com um na vez":    {held: true, down: []string{"relay"}},
		"Relay fora, ninguém na vez":   {down: []string{"relay"}, fail: true},
		"Relay fora e nada registrado": {held: true, down: []string{"relay", "banco"}, fail: true},
		"só o registro fora":           {held: true, down: []string{"banco"}},
	} {
		w := &world{down: map[string]error{}}
		for _, what := range tt.down {
			w.down[what] = errors.New("fora")
		}
		f := follow(w)
		f.held.Store(tt.held)
		if err := f.Revoke(t.Context(), "sbx-1", time.Now()); (err != nil) != tt.fail {
			t.Errorf("%s: %v", name, err)
		}
		if w.down["banco"] == nil && len(w.cuts) != 1 {
			t.Errorf("%s: o próximo Relay não saberia do corte", name)
		}
	}
}

func TestSaudeDizSeHaReserva(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := &world{down: map[string]error{}}
		f := follow(w)
		go f.Run(t.Context())
		synctest.Wait()
		if f.Reserve(t.Context()) == nil {
			t.Error("sem reserva, a saúde não avisa")
		}
		w.set(func() { w.reserves = 1 })
		time.Sleep(2 * followEvery)
		if err := f.Reserve(t.Context()); err != nil {
			t.Error(err)
		}
	})
}

// A consulta que passa do que quem pede espera não se perde: o pedido seguinte a aproveita.
func TestAPILentaAdiaATomadaSemImpedir(t *testing.T) {
	// Com 2 s, a resposta chega entre um pedido e outro; com 3,5 s, durante um deles.
	for _, slow := range []time.Duration{2 * time.Second, 3500 * time.Millisecond} {
		synctest.Test(t, func(t *testing.T) {
			w := &world{down: map[string]error{}, slow: slow}
			c := &Clearance{Route: w, Wait: 1500 * time.Millisecond}
			began, tries := time.Now(), 0
			for c.Clear(t.Context()) != nil {
				if tries++; time.Since(began) > 10*time.Second {
					t.Fatalf("com a API levando %s, ninguém assume", slow)
				}
				time.Sleep(time.Second)
			}
			if waited := time.Since(began); waited > 5*time.Second || tries == 0 {
				t.Errorf("liberou em %s, com %d recusas", waited, tries)
			}
			// O resultado envelhece: um Relay antigo pode ter voltado.
			time.Sleep(lookFresh)
			w.set(func() { w.slow, w.pods = 0, []provider.PlatformPod{{Name: "relay-velho"}} })
			if c.Clear(t.Context()) == nil {
				t.Error("valeu uma consulta velha")
			}
			// Uma recusa não fica guardada.
			w.set(func() { w.pods = nil })
			if err := c.Clear(t.Context()); err != nil {
				t.Error(err)
			}
		})
	}
}

// Uma API que não responde não acumula consultas, nem libera a vez.
func TestAPIMudaNaoLibera(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := &world{down: map[string]error{}, slow: time.Hour}
		c := &Clearance{Route: w, Wait: 1500 * time.Millisecond}
		for range 4 {
			began := time.Now()
			if c.Clear(t.Context()) == nil {
				t.Fatal("sem saber, liberou")
			}
			if time.Since(began) != c.Wait {
				t.Errorf("segurou o pedido por %s", time.Since(began))
			}
		}
		w.set(func() {
			if w.looks != 1 {
				t.Errorf("%d consultas ao mesmo tempo", w.looks)
			}
		})
		gone, cancel := context.WithCancel(t.Context())
		cancel()
		if c.Clear(gone) == nil {
			t.Error("liberou quem já foi embora")
		}
		time.Sleep(lookTimeout) // a consulta termina sozinha
	})
}
