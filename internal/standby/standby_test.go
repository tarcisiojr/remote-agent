package standby

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

var quiet = slog.New(slog.DiscardHandler)

// ledger é um registro em memória. down é o banco fora do ar para uma réplica.
type ledger struct {
	mu    sync.Mutex
	turn  Turn
	down  map[string]error
	newer map[string]int
	seen  map[string]bool
	hang  map[string]bool // o pedido não volta até o prazo dele
	fail  int             // quantos Take ainda são recusados
	mute  int             // quantos Take ainda dão certo sem que a resposta chegue
}

func newLedger() *ledger {
	return &ledger{down: map[string]error{}, newer: map[string]int{}, seen: map[string]bool{}, hang: map[string]bool{}}
}

func (l *ledger) set(fn func()) { l.mu.Lock(); defer l.mu.Unlock(); fn() }

func (l *ledger) reach(ctx context.Context, id string) error {
	l.mu.Lock()
	hang, err := l.hang[id], l.down[id]
	l.mu.Unlock()
	if hang {
		<-ctx.Done()
		return ctx.Err()
	}
	return err
}

func (l *ledger) Watch(ctx context.Context, id string, ready bool) (Turn, int, error) {
	if err := l.reach(ctx, id); err != nil {
		return Turn{}, 0, err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.seen[id] = ready
	return l.turn, l.newer[id], nil
}

func (l *ledger) Take(ctx context.Context, seen Turn, id string) (Turn, error) {
	if err := l.reach(ctx, id); err != nil {
		return Turn{}, err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.turn.Epoch == seen.Epoch+1 && l.turn.Holder == id && !l.turn.Released {
		l.turn.Beat++
		return l.turn, l.answer(ctx)
	}
	if l.turn.Epoch != seen.Epoch || l.turn.Beat != seen.Beat {
		return Turn{}, ErrLost
	}
	if l.fail > 0 {
		l.fail--
		return Turn{}, errors.New("recusado")
	}
	l.turn = Turn{Epoch: l.turn.Epoch + 1, Beat: l.turn.Beat + 1, Holder: id, Since: time.Now()}
	delete(l.seen, id)
	return l.turn, l.answer(ctx)
}

// answer perde as respostas de Take que faltam perder: a vez foi gravada, e quem a tomou só
// vê o prazo do pedido acabar.
func (l *ledger) answer(ctx context.Context) error {
	if l.mute == 0 {
		return nil
	}
	l.mute--
	l.mu.Unlock()
	defer l.mu.Lock()
	<-ctx.Done()
	return ctx.Err()
}

func (l *ledger) Renew(ctx context.Context, mine Turn) (int, error) {
	if err := l.reach(ctx, mine.Holder); err != nil {
		return 0, err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.turn.Epoch != mine.Epoch {
		return 0, ErrLost
	}
	l.turn.Beat++
	return len(l.seen), nil
}

func (l *ledger) Release(ctx context.Context, mine Turn) error {
	if err := l.reach(ctx, mine.Holder); err != nil {
		return err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.turn.Epoch != mine.Epoch {
		return ErrLost
	}
	l.turn.Beat++
	l.turn.Released = true
	return nil
}

func (l *ledger) elector(id string) *Elector {
	return &Elector{Ledger: l, ID: id, TTL: DefaultTTL, Log: quiet}
}

// acquire disputa a vez em segundo plano.
func acquire(ctx context.Context, e *Elector) <-chan *Lease {
	out := make(chan *Lease, 1)
	go func() {
		if lease, err := e.Acquire(ctx); err == nil {
			out <- lease
		}
	}()
	return out
}

func start(t *testing.T, ctx context.Context, e *Elector) *Lease {
	t.Helper()
	lease := <-acquire(ctx, e)
	go lease.Keep(ctx)
	return lease
}

func TestQuemPerdeOBancoParaAntesDeAOutraComecar(t *testing.T) {
	for name, cut := range map[string]func(*ledger){
		"o banco recusa":       func(l *ledger) { l.down["a"] = errors.New("recusado") },
		"o banco não responde": func(l *ledger) { l.hang["a"] = true },
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				l := newLedger()
				a := start(t, ctx, l.elector("a"))
				b := acquire(ctx, l.elector("b"))
				time.Sleep(time.Minute)
				select {
				case <-b:
					t.Fatal("a reserva tomou a vez de quem a renovava")
				default:
				}
				l.set(func() { cut(l) })
				cutAt := time.Now()
				<-a.Lost()
				stopped := time.Now()
				if a.Valid() {
					t.Error("depois de perder a vez, ela não volta")
				}
				second := <-b
				gap := time.Since(stopped)
				if gap < DefaultTTL/6 || time.Since(cutAt) > DefaultTTL+5*time.Second {
					t.Errorf("a outra começou %s depois da parada e %s depois do corte", gap, time.Since(cutAt))
				}
				if second.Turn.Epoch != a.Turn.Epoch+1 {
					t.Errorf("vez %d depois da %d", second.Turn.Epoch, a.Turn.Epoch)
				}
				cancel()
			})
		})
	}
}

func TestBancoForaPorPoucoTempoNaoTiraAVez(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		l := newLedger()
		a := start(t, ctx, l.elector("a"))
		b := acquire(ctx, l.elector("b"))
		time.Sleep(time.Minute)
		l.set(func() { l.down["a"], l.down["b"] = errors.New("fora"), errors.New("fora") })
		time.Sleep(5 * time.Second)
		l.set(func() { clear(l.down) })
		time.Sleep(time.Minute)
		if !a.Valid() || len(b) != 0 {
			t.Error("a ativa voltou a renovar a tempo e continua na vez")
		}
		if a.Reserves() != 1 {
			t.Errorf("%d reservas", a.Reserves())
		}
	})
}

// O tempo em que a reserva não viu a vez não conta: ela pode ter sido renovada.
func TestReservaSemBancoRecomecaAEspera(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		l := newLedger()
		start(t, ctx, l.elector("a"))
		b := acquire(ctx, l.elector("b"))
		time.Sleep(time.Minute)
		l.set(func() { l.down["a"], l.down["b"] = errors.New("fora"), errors.New("fora") })
		time.Sleep(time.Minute)
		l.set(func() { delete(l.down, "b") })
		back := time.Now()
		<-b
		if waited := time.Since(back); waited < DefaultTTL {
			t.Errorf("assumiu %s depois de o banco voltar", waited)
		}
	})
}

func TestDuasSubindoJuntasSoUmaAssume(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		l := newLedger()
		var leases []*Lease
		all := make(chan *Lease, 5)
		for _, id := range []string{"a", "b", "c", "d", "e"} {
			go func() {
				if lease, err := l.elector(id).Acquire(ctx); err == nil {
					go lease.Keep(ctx)
					all <- lease
				}
			}()
		}
		time.Sleep(5 * time.Minute)
		for len(all) > 0 {
			leases = append(leases, <-all)
		}
		if len(leases) != 1 || !leases[0].Valid() || leases[0].Reserves() != 4 {
			t.Fatalf("%d na vez", len(leases))
		}
	})
}

func TestVezEntregueTrocaNaHoraEAMaisNovaPassaNaFrente(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		l := newLedger()
		keep, stop := context.WithCancel(ctx)
		a := <-acquire(ctx, l.elector("a"))
		go a.Keep(keep)
		l.newer["velha"] = 1
		old, fresh := acquire(ctx, l.elector("velha")), acquire(ctx, l.elector("nova"))
		time.Sleep(time.Minute)
		stop()
		if err := a.Release(ctx); err != nil {
			t.Fatal(err)
		}
		released := time.Now()
		lease := <-fresh
		if took := time.Since(released); took > 2*time.Second {
			t.Errorf("levou %s", took)
		}
		go lease.Keep(ctx)
		time.Sleep(time.Minute)
		if len(old) != 0 {
			t.Error("a réplica velha também assumiu")
		}
		// A que entregou não entrega de novo a vez da outra.
		if err := a.Release(ctx); !errors.Is(err, ErrLost) {
			t.Errorf("entrega repetida: %v", err)
		}
	})
}

func TestSemPoderAssumirNaoDisputa(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		l := newLedger()
		var able error = errors.New("o banco é de uma versão mais nova")
		e := l.elector("a")
		e.Able = func(context.Context) error { l.mu.Lock(); defer l.mu.Unlock(); return able }
		got := acquire(ctx, e)
		time.Sleep(time.Minute)
		if len(got) != 0 || len(l.seen) != 0 {
			t.Fatal("assumiu, ou se apresentou, sem poder")
		}
		l.set(func() { able = nil; l.turn.Blocked = "a versão anterior ainda usa o banco" })
		time.Sleep(time.Minute)
		if len(got) != 0 {
			t.Fatal("assumiu com outra no ar")
		}
		l.set(func() { l.turn.Blocked = "" })
		free := time.Now()
		<-got
		if waited := time.Since(free); waited < DefaultTTL-time.Second {
			t.Errorf("esperou só %s depois de a outra sair", waited)
		}
	})
}

func TestOutraNaVezEncerraNaRenovacao(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLedger()
		a := start(t, t.Context(), l.elector("a"))
		time.Sleep(time.Minute)
		l.set(func() { l.turn.Epoch++; l.turn.Holder = "b" })
		at := time.Now()
		<-a.Lost()
		if took := time.Since(at); took > 3*time.Second {
			t.Errorf("levou %s para perceber", took)
		}
	})
}

// jumpy é o relógio da máquina com o de parede acertado no meio do caminho.
type jumpy struct{ off atomic.Int64 }

func (j *jumpy) now() Instant {
	n := Now()
	n.Wall = n.Wall.Add(time.Duration(j.off.Load()))
	return n
}

// O relógio de parede da reserva não a faz tomar a vez de quem ainda trabalha, nem atrasa a
// troca quando a outra para. O da ativa, para a frente, só entrega a vez cedo.
func TestSaltoDoRelogioDeParede(t *testing.T) {
	for name, jump := range map[string]time.Duration{"para a frente": time.Hour, "para trás": -time.Hour, "pouco mais que o prazo": DefaultTTL + time.Second} {
		t.Run("na reserva, "+name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				l, clock := newLedger(), &jumpy{}
				a := start(t, ctx, l.elector("a"))
				reserve := l.elector("b")
				reserve.Now = clock.now
				b := acquire(ctx, reserve)
				time.Sleep(time.Minute)
				for range 20 { // em vários pontos entre uma renovação e outra
					clock.off.Add(int64(jump))
					time.Sleep(1300 * time.Millisecond)
				}
				if len(b) != 0 || !a.Valid() {
					t.Fatal("a reserva tomou a vez com a ativa trabalhando")
				}
				if !reserve.Ready() {
					t.Error("a reserva deixou de poder assumir")
				}
				l.set(func() { l.hang["a"] = true })
				cut := time.Now()
				time.Sleep(5 * time.Second)
				clock.off.Add(int64(jump))
				<-a.Lost()
				stopped := time.Now()
				<-b
				if gap, all := time.Since(stopped), time.Since(cut); gap < DefaultTTL/6 || all > DefaultTTL+5*time.Second {
					t.Errorf("assumiu %s depois da parada e %s depois do corte", gap, all)
				}
			})
		})
		t.Run("na ativa, "+name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				l, clock := newLedger(), &jumpy{}
				e := l.elector("a")
				e.Now = clock.now
				a := start(t, ctx, e)
				time.Sleep(time.Minute)
				clock.off.Add(int64(jump))
				if a.Valid() != (jump < 0) {
					t.Errorf("na vez: %v", jump >= 0)
				}
				if jump > 0 {
					return
				}
				// Com o de parede atrasado, o monotônico ainda a faz parar no prazo.
				l.set(func() { l.hang["a"] = true })
				cut := time.Now()
				<-a.Lost()
				if took := time.Since(cut); took > DefaultTTL*2/3+time.Second {
					t.Errorf("parou %s depois do corte", took)
				}
			})
		})
	}
}

// clock é um relógio que só anda quando o teste manda.
type clock struct {
	mu sync.Mutex
	at Instant
}

func (c *clock) now() Instant { c.mu.Lock(); defer c.mu.Unlock(); return c.at }
func (c *clock) pass(mono, wall time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.at = Instant{c.at.Mono + mono, c.at.Wall.Add(wall)}
}

func frozen(t *testing.T) (*clock, *Lease) {
	t.Helper()
	c := &clock{at: Instant{Wall: time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)}}
	e := newLedger().elector("a")
	e.Now = c.now
	lease, err := e.take(t.Context(), Turn{})
	if err != nil {
		t.Fatal(err)
	}
	return c, lease
}

// O processo congelado volta com o prazo vencido e não faz mais nada, mesmo antes de o
// vigia rodar.
func TestCongeladaVoltaForaDaVez(t *testing.T) {
	for name, tt := range map[string]struct {
		mono, wall time.Duration
		valid      bool
	}{
		"dentro do prazo":                   {9 * time.Second, 9 * time.Second, true},
		"parada por muito tempo":            {time.Minute, time.Minute, false},
		"máquina pausada, sem o monotônico": {time.Second, time.Minute, false},
		"relógio de parede atrasado":        {time.Minute, -time.Hour, false},
	} {
		t.Run(name, func(t *testing.T) {
			c, lease := frozen(t)
			c.pass(tt.mono, tt.wall)
			if lease.Valid() != tt.valid {
				t.Errorf("na vez: %v", !tt.valid)
			}
			// O relógio acertado depois não devolve a vez.
			c.pass(-tt.mono, -tt.wall)
			if lease.Valid() != tt.valid {
				t.Error("a vez perdida voltou")
			}
			if err := lease.Release(t.Context()); (err == nil) != tt.valid {
				t.Errorf("entrega: %v", err)
			}
		})
	}
}

func TestGuardaFechaQuemPerdeuAVez(t *testing.T) {
	c, lease := frozen(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var g Guard
	in := g.Listener(ln)
	defer in.Close()
	accepted := make(chan net.Conn, 4)
	go func() {
		for {
			conn, err := in.Accept()
			if err != nil {
				return
			}
			accepted <- conn
		}
	}()
	dial := g.Dial((&net.Dialer{}).DialContext)
	out, err := dial(t.Context(), "tcp", ln.Addr().String()) // antes da vez, os testes de saúde passam
	if err != nil {
		t.Fatal(err)
	}
	server := <-accepted
	g.Hold(lease)
	if _, err := out.Write([]byte("oi")); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 2)
	if _, err := io.ReadFull(server, buf); err != nil || string(buf) != "oi" {
		t.Fatalf("%q %v", buf, err)
	}
	if _, err := server.Write([]byte("sim")); err != nil {
		t.Fatal(err)
	}
	c.pass(time.Minute, time.Minute)
	if _, err := out.Write([]byte("atrasado")); !errors.Is(err, ErrNotActive) {
		t.Errorf("escrita fora da vez: %v", err)
	}
	if n, err := out.Read(make([]byte, 3)); n != 0 || !errors.Is(err, ErrNotActive) {
		t.Errorf("leitura fora da vez: %d %v", n, err)
	}
	if _, err := dial(t.Context(), "tcp", ln.Addr().String()); !errors.Is(err, ErrNotActive) {
		t.Errorf("conexão nova fora da vez: %v", err)
	}
	if raw, err := net.Dial("tcp", ln.Addr().String()); err == nil {
		defer raw.Close()
		if n, err := raw.Read(buf); err == nil {
			t.Errorf("a escuta atendeu fora da vez: %d", n)
		}
	}
	select {
	case <-accepted:
		t.Error("a escuta entregou uma conexão fora da vez")
	default:
	}
}

func TestCorteDescartaOQueNaoSaiu(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	var g Guard
	dial := g.Dial((&net.Dialer{}).DialContext)
	out, err := dial(t.Context(), "tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	peer, err := ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	other, err := dial(t.Context(), "tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	if err := other.Close(); err != nil {
		t.Fatal(err)
	}
	g.Cut()
	if _, err := out.Write([]byte("x")); !errors.Is(err, ErrNotActive) {
		t.Error("escreveu depois do corte")
	}
	if _, err := peer.Read(make([]byte, 1)); err == nil || errors.Is(err, io.EOF) {
		t.Errorf("o outro lado deveria ver a conexão cortada, e não encerrada: %v", err)
	}
	if _, err := dial(t.Context(), "tcp", ln.Addr().String()); !errors.Is(err, ErrNotActive) {
		t.Errorf("conexão depois do corte: %v", err)
	}
	unused := g.Dial(func(context.Context, string, string) (net.Conn, error) {
		t.Error("conectou para depois recusar")
		return nil, io.EOF
	})
	if _, err := unused(t.Context(), "tcp", ln.Addr().String()); !errors.Is(err, ErrNotActive) {
		t.Errorf("conexão depois do corte: %v", err)
	}
}

func TestFimDoEnvioPassaPelaGuarda(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	var g Guard
	out, err := g.Dial((&net.Dialer{}).DialContext)(t.Context(), "tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	peer, err := ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	if err := out.(interface{ CloseWrite() error }).CloseWrite(); err != nil {
		t.Fatal(err)
	}
	if _, err := peer.Read(make([]byte, 1)); !errors.Is(err, io.EOF) {
		t.Errorf("fim do envio: %v", err)
	}
	if _, err := peer.Write([]byte("resposta")); err != nil {
		t.Fatal(err)
	}
	if got, err := io.ReadAll(io.LimitReader(out, 8)); err != nil || string(got) != "resposta" {
		t.Errorf("%q %v", got, err)
	}
}

func TestPortaDaReserva(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		l := newLedger()
		start(t, ctx, l.elector("a"))
		e := l.elector("b")
		front := &Front{Elector: e}
		get := func(path string) (int, string) {
			rec := httptest.NewRecorder()
			front.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
			return rec.Code, strings.TrimSpace(rec.Body.String())
		}
		expect := func(what, path string, code int, body string) {
			t.Helper()
			if gotCode, got := get(path); gotCode != code || got != body {
				t.Errorf("%s, %s: %d %s", what, path, gotCode, got)
			}
		}
		expect("subindo", "/api/readyz", 503, `{"status":"unavailable","role":"standby"}`)
		b := acquire(ctx, e)
		time.Sleep(2 * time.Second)
		told := func() (ready bool) { l.set(func() { ready = l.seen["b"] }); return ready }
		if told() {
			t.Error("dada por pronta antes de alguém perguntar")
		}
		expect("pronta", "/api/readyz", 200, `{"status":"ok","role":"standby"}`)
		time.Sleep(2 * time.Second)
		if !told() {
			t.Error("a prontidão que o cluster já viu não foi registrada")
		}
		expect("pronta", "/api/v1/sandboxes", 503, "esta réplica está de reserva")
		l.set(func() { l.down["b"] = errors.New("fora") })
		time.Sleep(time.Minute)
		expect("sem banco", "/api/readyz", 503, `{"status":"unavailable","role":"standby"}`)
		expect("sem banco", "/api/healthz", 200, "ok")
		l.set(func() { delete(l.down, "b"); l.down["a"] = errors.New("fora") })
		<-b
		front.Begin()
		expect("assumindo", "/api/readyz", 503, `{"status":"unavailable","role":"starting"}`)
		front.Serve(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ativa")) }))
		expect("na vez", "/api/readyz", 200, "ativa")
	})
}

// O Relay tem outros caminhos de saúde, e a prontidão dele é sempre a de Front. A rota da vez
// dele, no control plane, vale em qualquer papel.
func TestCaminhosDeCadaServico(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		front := &Front{
			Elector: newLedger().elector("a"), Health: "/healthz", Ready: "/readyz",
			Always: map[string]http.Handler{"/vez": http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "vez") })},
		}
		get := func(path string) (int, string) {
			rec := httptest.NewRecorder()
			front.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
			return rec.Code, rec.Body.String()
		}
		expect := func(path string, code int, body string) {
			t.Helper()
			if got, text := get(path); got != code || !strings.Contains(text, body) {
				t.Errorf("%s: %d %q", path, got, text)
			}
		}
		expect("/healthz", http.StatusOK, "ok")
		expect("/readyz", http.StatusServiceUnavailable, RoleReserve)
		expect("/api/healthz", http.StatusServiceUnavailable, "reserva")
		expect("/vez", http.StatusOK, "vez")
		start(t, t.Context(), front.Elector)
		front.Begin()
		expect("/readyz", http.StatusServiceUnavailable, RoleStarting)
		front.Serve(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "trabalho") }))
		expect("/readyz", http.StatusOK, RoleActive)
		expect("/healthz", http.StatusOK, "trabalho")
		expect("/vez", http.StatusOK, "vez")
	})
}

// Uma réplica que reinicia ainda com o tráfego apontado para ela não pode ficar com quem
// tenta de novo pela mesma conexão: a outra já assumiu, e ele nunca chegaria a ela.
func TestReservaNaoSeguraAConexaoDeQuemRecusa(t *testing.T) {
	srv := httptest.NewServer(&Front{Elector: newLedger().elector("a")})
	defer srv.Close()
	resp, err := srv.Client().Get(srv.URL + "/v1/agent/connect")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusServiceUnavailable || !resp.Close {
		t.Errorf("situação %d, fecha a conexão: %v", resp.StatusCode, resp.Close)
	}
}

// Uma falha de um instante ao tomar a vez não custa outro prazo inteiro.
func TestFalhaAoTomarAVezNaoRecomecaAEspera(t *testing.T) {
	for name, tt := range map[string]struct {
		fail, mute int
		limit      time.Duration
	}{
		"nenhuma falha":             {limit: DefaultTTL + 2*time.Second},
		"uma falha":                 {fail: 1, limit: DefaultTTL + 3*time.Second},
		"três falhas":               {fail: 3, limit: DefaultTTL + 5*time.Second},
		"a resposta se perde":       {mute: 1, limit: DefaultTTL + 6*time.Second},
		"três respostas se perdem":  {mute: 3, limit: DefaultTTL + 14*time.Second},
		"falha e resposta que some": {fail: 2, mute: 1, limit: DefaultTTL + 8*time.Second},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				l := newLedger()
				l.turn = Turn{Epoch: 3, Holder: "a"} // morreu sem entregar a vez
				l.fail, l.mute = tt.fail, tt.mute
				began := time.Now()
				lease := <-acquire(ctx, l.elector("b"))
				if waited := time.Since(began); waited < DefaultTTL || waited > tt.limit {
					t.Errorf("assumiu em %s", waited)
				}
				if lease.Turn.Epoch != 4 {
					t.Errorf("gastou vezes: %d", lease.Turn.Epoch)
				}
			})
		})
	}
}

// Quem toma a vez de novo depois de perder a resposta conta o prazo a partir da repetição: a
// outra reserva não pode estar contando desde a primeira.
func TestRespostaPerdidaNaoAbreDuasVezes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		l := newLedger()
		l.turn = Turn{Epoch: 3, Holder: "a"}
		l.mute = 4 // quase um prazo inteiro sem resposta
		b := acquire(ctx, l.elector("b"))
		time.Sleep(500 * time.Millisecond)
		c := acquire(ctx, l.elector("c"))
		first := <-b // e ninguém a renova: congelou logo depois
		for first.Valid() {
			select {
			case <-c:
				t.Fatal("duas réplicas na vez")
			case <-time.After(100 * time.Millisecond):
			}
		}
		<-c
	})
}
