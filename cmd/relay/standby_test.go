package main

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

	"remote-agents/internal/agenttoken"
	"remote-agents/internal/metrics"
	"remote-agents/internal/standby"
	"remote-agents/internal/standby/remote"
)

var quiet = slog.New(slog.DiscardHandler)

// books é um registro em que a vez está livre até outro Relay tomá-la.
type books struct {
	taken, entered atomic.Bool
	refuse         atomic.Bool
}

func (b *books) Watch(context.Context, string, bool) (standby.Turn, int, error) {
	return standby.Turn{Epoch: 6, Released: true}, 0, nil
}

func (b *books) Take(_ context.Context, seen standby.Turn, id string) (standby.Turn, error) {
	return standby.Turn{Epoch: seen.Epoch + 1, Holder: id}, nil
}

func (b *books) Renew(context.Context, standby.Turn) (int, error) {
	if b.taken.Load() {
		return 0, standby.ErrLost
	}
	return 1, nil
}

func (b *books) Release(context.Context, standby.Turn) error {
	if b.refuse.Load() {
		return errors.New("sem registro")
	}
	b.entered.Store(true)
	return nil
}

func waiting(b *books) *turn {
	elector := &standby.Elector{Ledger: b, ID: "a", TTL: standby.DefaultTTL, Log: quiet}
	return &turn{log: quiet, guard: &standby.Guard{}, front: &standby.Front{Elector: elector, Health: "/healthz", Ready: "/readyz"}}
}

// pipe é uma conexão que sempre abre: só a guarda a recusa.
func pipe(context.Context, string, string) (net.Conn, error) { a, _ := net.Pipe(); return a, nil }

func ask(h http.Handler, path string) (int, string) {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	return rec.Code, rec.Body.String()
}

var working = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "trabalho") })

func TestSoQuemEstaNaVezAtende(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := &books{}
		turn, srv, exited := waiting(b), &http.Server{Handler: working}, make(chan struct{})
		turn.open(nil, srv)
		if code, body := ask(srv.Handler, "/v1/sandboxes"); code != http.StatusServiceUnavailable || strings.Contains(body, "trabalho") {
			t.Errorf("a reserva atendeu: %d %s", code, body)
		}
		if code, _ := ask(srv.Handler, "/healthz"); code != http.StatusOK {
			t.Errorf("a reserva parece morta: %d", code)
		}
		if err := turn.assume(t.Context(), working, func() { close(exited) }); err != nil {
			t.Fatal(err)
		}
		if _, body := ask(srv.Handler, "/v1/sandboxes"); body != "trabalho" {
			t.Errorf("quem está na vez não atende: %s", body)
		}
		if code, body := ask(srv.Handler, "/readyz"); code != http.StatusOK || !strings.Contains(body, standby.RoleActive) {
			t.Errorf("%d %s", code, body)
		}
		if _, err := turn.guard.Dial(pipe)(t.Context(), "tcp", "x"); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Minute)
		b.taken.Store(true)
		select {
		case <-exited:
		case <-time.After(5 * time.Second):
			t.Fatal("outro Relay está na vez e este continuou de pé")
		}
		if _, err := turn.guard.Dial(pipe)(t.Context(), "tcp", "x"); !errors.Is(err, standby.ErrNotActive) {
			t.Errorf("conexão depois de perder a vez: %v", err)
		}
		turn.leave()
		if b.entered.Load() {
			t.Error("entregou uma vez que já não era sua")
		}
	})
}

// Um processo descongelado escreveria antes de o vigia rodar: cada conexão confere o prazo.
func TestDescongeladoNaoFalaComMaisNinguem(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := &books{}
		turn, exited := waiting(b), make(chan struct{})
		var asleep atomic.Int64
		turn.front.Elector.Now = func() standby.Instant {
			now := standby.Now()
			now.Wall = now.Wall.Add(time.Duration(asleep.Load()))
			return now
		}
		if err := turn.assume(t.Context(), working, func() { close(exited) }); err != nil {
			t.Fatal(err)
		}
		conn, err := turn.guard.Dial(func(context.Context, string, string) (net.Conn, error) {
			a, b := net.Pipe()
			go func() { _, _ = io.Copy(io.Discard, b) }()
			return a, nil
		})(t.Context(), "tcp", "x")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := conn.Write([]byte("na vez")); err != nil {
			t.Fatal(err)
		}
		asleep.Store(int64(time.Hour))
		if _, err := conn.Write([]byte("tarde")); err == nil {
			t.Error("escreveu com a vez vencida")
		}
		<-exited
		time.Sleep(time.Minute) // o vigia termina com a vez vencida
	})
}

// Quem só espera uma resposta não confere prazo nenhum: perder a vez fecha o que está aberto,
// de fora para dentro e de dentro para fora.
func TestPerderAVezFechaOQueEstaAberto(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	b := &books{}
	turn, srv, exited := waiting(b), &http.Server{}, make(chan struct{})
	turn.front.Elector.TTL = standby.MinTTL
	guarded := turn.open(ln, srv)
	defer guarded.Close()
	if err := turn.assume(t.Context(), working, func() { close(exited) }); err != nil {
		t.Fatal(err)
	}
	screen, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer screen.Close()
	in, err := guarded.Accept()
	if err != nil {
		t.Fatal(err)
	}
	out, err := turn.guard.Dial(pipe)(t.Context(), "tcp", "x")
	if err != nil {
		t.Fatal(err)
	}
	ended := make(chan string, 2)
	for name, conn := range map[string]net.Conn{"entrada": in, "saída": out} {
		go func() { _, _ = conn.Read(make([]byte, 1)); ended <- name }()
	}
	b.taken.Store(true)
	<-exited
	for range 2 {
		select {
		case <-ended:
		case <-time.After(30 * time.Second):
			t.Fatal("uma conexão continuou aberta depois de perder a vez")
		}
	}
}

// O registro só pode ver a vez entregue com tudo já cortado.
func TestAParadaCortaEEntregaAVez(t *testing.T) {
	for _, refuse := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			b := &books{}
			b.refuse.Store(refuse)
			turn := waiting(b)
			ctx, stop := context.WithCancel(t.Context())
			if err := turn.assume(ctx, working, func() {}); err != nil {
				t.Fatal(err)
			}
			stop()
			time.Sleep(time.Minute)
			if !turn.lease.Valid() {
				t.Fatal("a vez venceu durante a parada")
			}
			turn.leave()
			if b.entered.Load() == refuse {
				t.Errorf("entregue: %v", b.entered.Load())
			}
			if _, err := turn.guard.Dial(pipe)(t.Context(), "tcp", "x"); !errors.Is(err, standby.ErrNotActive) {
				t.Errorf("conexão depois de entregar a vez: %v", err)
			}
			time.Sleep(time.Minute) // o vigia termina com a vez vencida
			turn.lease.Valid()
		})
	}
}

func TestPararEnquantoEsperaNaoAssume(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	turn := waiting(&books{})
	if err := turn.assume(ctx, working, func() {}); !errors.Is(err, context.Canceled) {
		t.Errorf("%v", err)
	}
	turn.leave()
}

func TestConfiguracaoDaReserva(t *testing.T) {
	base := http.DefaultTransport.(*http.Transport)
	before := base.DialContext
	defer func() { base.DialContext = before }()
	good := map[string]string{
		"RELAY_STANDBY": "true", "POD_NAME": "relay-a", "RELAY_POD_IP": "10.0.0.1",
		"RELAY_TURN_URL": "http://controlplane-turn:8090", "RELAY_API_TOKEN": "interno",
	}
	for name, tt := range map[string]struct {
		set  map[string]string
		want string
	}{
		"certa":              {nil, ""},
		"opção desconhecida": {map[string]string{"RELAY_STANDBY": "sim"}, "RELAY_STANDBY"},
		"prazo curto":        {map[string]string{"RELAY_STANDBY_TTL": "2s"}, "RELAY_STANDBY_TTL"},
		"prazo inválido":     {map[string]string{"RELAY_STANDBY_TTL": "x"}, "RELAY_STANDBY_TTL"},
		"sem pod":            {map[string]string{"POD_NAME": ""}, "POD_NAME"},
		"sem endereço":       {map[string]string{"RELAY_POD_IP": ""}, "RELAY_POD_IP"},
		"sem control plane":  {map[string]string{"RELAY_TURN_URL": ""}, "RELAY_TURN_URL"},
		"sem token":          {map[string]string{"RELAY_API_TOKEN": ""}, "token"},
	} {
		t.Run(name, func(t *testing.T) {
			for key, value := range good {
				t.Setenv(key, value)
			}
			for key, value := range tt.set {
				t.Setenv(key, value)
			}
			turn, err := newTurn(quiet, nil)
			if tt.want != "" {
				if err == nil || !strings.Contains(err.Error(), tt.want) {
					t.Errorf("%v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			turn.measure(metrics.New("relay", "teste"))
			if turn.drain() >= 10*time.Second {
				t.Error("a parada segura a troca")
			}
			// Os clientes do Relay partem do transporte padrão.
			turn.guard.Cut()
			if _, err := base.DialContext(t.Context(), "tcp", "127.0.0.1:1"); !errors.Is(err, standby.ErrNotActive) {
				t.Errorf("o transporte padrão está fora da guarda: %v", err)
			}
		})
	}
}

func TestSemReservaNadaMuda(t *testing.T) {
	turn, err := newTurn(quiet, nil)
	if turn != nil || err != nil {
		t.Fatalf("%v %v", turn, err)
	}
	srv := &http.Server{Handler: working}
	if ln := turn.open(nil, srv); ln != nil {
		t.Error("a porta mudou")
	}
	if err := turn.assume(t.Context(), working, func() { t.Error("terminou") }); err != nil {
		t.Error(err)
	}
	if _, body := ask(srv.Handler, "/v1/sandboxes"); body != "trabalho" {
		t.Error(body)
	}
	turn.measure(nil)
	turn.leave()
	if turn.drain() != 10*time.Second {
		t.Error("a parada mudou")
	}
}

// lane é o registro que o control plane guarda: outro Relay está na vez até a entregar.
type lane struct {
	books
	mu   sync.Mutex
	turn standby.Turn
	cuts map[string]time.Time
}

func (l *lane) Watch(context.Context, string, bool) (standby.Turn, int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.turn.Beat++
	return l.turn, 0, nil
}

func (l *lane) Cuts(context.Context, bool) (map[string]time.Time, error) { return l.cuts, nil }

// O comando inteiro: em espera ele não atende, e ao assumir já recusa quem foi cortado antes.
func TestOComandoEsperaAVezERecebeOsCortes(t *testing.T) {
	base := http.DefaultTransport.(*http.Transport)
	before := base.DialContext
	defer func() { base.DialContext = before }()
	now := time.Now()
	l := &lane{turn: standby.Turn{Epoch: 1, Holder: remote.Holder("relay-b", "10.0.0.2", "y")}, cuts: map[string]time.Time{"sbx-cortada": now}}
	platform := httptest.NewServer(&remote.Handler{Books: l, Token: "interno", Log: quiet, Clear: func(context.Context) error { return nil }})
	defer platform.Close()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	key := strings.Repeat("k", agenttoken.MinKeySize)
	for name, value := range map[string]string{
		"RELAY_ADDR": addr, "RELAY_AGENT_KEY": key, "RELAY_API_TOKEN": "interno", "RELAY_STANDBY": "true",
		"POD_NAME": "relay-a", "RELAY_POD_IP": "127.0.0.1", "RELAY_TURN_URL": platform.URL,
	} {
		t.Setenv(name, value)
	}
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- run(ctx, quiet, func() {}) }()
	defer func() {
		stop()
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()
	get := func(path, token string) int {
		req, _ := http.NewRequest(http.MethodGet, "http://"+addr+path, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := (&http.Client{Transport: &http.Transport{DisableKeepAlives: true}}).Do(req)
		if err != nil {
			return 0
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	until := func(what string, ok func() bool) {
		t.Helper()
		for limit := time.Now().Add(30 * time.Second); !ok(); time.Sleep(20 * time.Millisecond) {
			if time.Now().After(limit) {
				t.Fatal(what)
			}
		}
	}
	until("não abriu a porta", func() bool { return get("/healthz", "") == http.StatusOK })
	if code := get("/v1/sandboxes", "interno"); code != http.StatusServiceUnavailable {
		t.Errorf("com outro na vez, atendeu: %d", code)
	}
	l.mu.Lock()
	l.turn.Released = true
	l.mu.Unlock()
	until("não assumiu", func() bool { return get("/v1/sandboxes", "interno") == http.StatusOK })
	for id, want := range map[string]int{"sbx-cortada": http.StatusUnauthorized, "sbx-outra": http.StatusUpgradeRequired} {
		token, err := agenttoken.Keys{Current: []byte(key)}.Issue(agenttoken.Access, id, time.Hour, now.Add(-time.Second))
		if err != nil {
			t.Fatal(err)
		}
		if code := get("/v1/agent/connect", token); code != want {
			t.Errorf("%s: %d, esperado %d", id, code, want)
		}
	}
}
