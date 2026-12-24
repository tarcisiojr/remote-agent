package main

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"remote-agents/internal/controlplane/provider"
	"remote-agents/internal/controlplane/relayclient"
	"remote-agents/internal/metrics"
	"remote-agents/internal/standby"
	"remote-agents/internal/standby/remote"
)

// books é um registro em que a vez está livre até outra réplica tomá-la.
type books struct {
	fenced  atomic.Int32
	stuck   error
	taken   atomic.Bool
	entered atomic.Bool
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
func (b *books) Release(context.Context, standby.Turn) error { b.entered.Store(true); return nil }
func (b *books) Fence(_ context.Context, epoch int32) error  { b.fenced.Store(epoch); return b.stuck }
func (b *books) Close()                                      {}

func waiting(b *books) *turn {
	log := slog.New(slog.DiscardHandler)
	elector := &standby.Elector{Ledger: b, ID: "a", TTL: standby.DefaultTTL, Log: log}
	return &turn{log: log, ledger: b, guard: &standby.Guard{}, front: &standby.Front{Elector: elector}}
}

// pipe é uma conexão que sempre abre: só a guarda a recusa.
func pipe(context.Context, string, string) (net.Conn, error) { a, _ := net.Pipe(); return a, nil }

func TestQuemPerdeAVezTermina(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := &books{}
		turn, exited := waiting(b), make(chan struct{})
		if err := turn.assume(t.Context(), func() { close(exited) }); err != nil {
			t.Fatal(err)
		}
		if b.fenced.Load() != 7 {
			t.Fatalf("começou sem a barreira da vez 7: %d", b.fenced.Load())
		}
		if turn.front.Lease() != nil {
			t.Error("conta como ativa antes de atender")
		}
		turn.front.Serve(nil)
		if turn.front.Lease() == nil {
			t.Error("atende e não conta como ativa")
		}
		time.Sleep(time.Minute)
		select {
		case <-exited:
			t.Fatal("terminou com a vez renovada")
		default:
		}
		if _, err := turn.guard.Dial(pipe)(t.Context(), "tcp", "x"); err != nil {
			t.Fatal(err)
		}
		b.taken.Store(true)
		select {
		case <-exited:
		case <-time.After(5 * time.Second):
			t.Fatal("outra réplica está na vez e esta continuou de pé")
		}
		if _, err := turn.guard.Dial(pipe)(t.Context(), "tcp", "x"); !errors.Is(err, standby.ErrNotActive) {
			t.Errorf("conexão depois de perder a vez: %v", err)
		}
	})
}

func TestBarreiraQueFalhaEntregaAVez(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := &books{stuck: errors.New("sem permissão")}
		turn := waiting(b)
		if err := turn.assume(t.Context(), func() {}); !errors.Is(err, b.stuck) || !b.entered.Load() {
			t.Errorf("%v, entregue: %v", err, b.entered.Load())
		}
		// O vigia só termina com a vez perdida, e o teste espera por ele.
		b.taken.Store(true)
		turn.lease.Keep(t.Context())
	})
}

// Os clientes de webhook e de MCP não partem do transporte padrão.
func TestClientesDeSaidaFicamNaGuarda(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	t.Setenv("CP_WEBHOOK_ALLOWED_CIDRS", "127.0.0.0/8")
	t.Setenv("CP_MCP_ALLOWED_CIDRS", "127.0.0.0/8")
	turn := waiting(&books{})
	sender, mcp, err := outboundClients(turn)
	if err != nil {
		t.Fatal(err)
	}
	for name, client := range map[string]interface {
		WrapDial(wrap func(standby.Dial) standby.Dial)
	}{"webhooks": sender, "MCP": mcp} {
		var dial standby.Dial
		client.WrapDial(func(now standby.Dial) standby.Dial { dial = now; return now })
		if c, err := dial(t.Context(), "tcp", ln.Addr().String()); err != nil {
			t.Errorf("%s: %v", name, err)
		} else {
			c.Close()
		}
		defer func() {
			if _, err := dial(t.Context(), "tcp", ln.Addr().String()); !errors.Is(err, standby.ErrNotActive) {
				t.Errorf("%s fala com alguém fora da vez: %v", name, err)
			}
		}()
	}
	turn.guard.Cut()
}

func TestReservaRecusaConfiguracaoErrada(t *testing.T) {
	quiet := slog.New(slog.DiscardHandler)
	base := map[string]string{
		"CP_STANDBY": "true", "POD_NAME": "controlplane-a", "POD_NAMESPACE": "ra-control", "CP_PROVIDER": "docker", "CP_AUTH_MODE": "dev",
		"CP_BLUEPRINTS_DIR": "../../deploy/blueprints", "CP_DATABASE_URL": "postgres://nada.invalid:1/x", "RELAY_API_TOKEN": strings.Repeat("r", 32), "AGENT_KEY": strings.Repeat("k", 32),
	}
	for name, tt := range map[string]struct {
		set  map[string]string
		want string
	}{
		"opção desconhecida":   {map[string]string{"CP_STANDBY": "sim"}, "CP_STANDBY"},
		"prazo curto":          {map[string]string{"CP_STANDBY_TTL": "2s"}, "CP_STANDBY_TTL"},
		"prazo longo":          {map[string]string{"CP_STANDBY_TTL": "1h"}, "CP_STANDBY_TTL"},
		"fora do Kubernetes":   {nil, "CP_PROVIDER=kubernetes"},
		"limite inválido":      {map[string]string{"CP_MAX_SANDBOXES_PER_USER": "0"}, "CP_MAX_SANDBOXES_PER_USER"},
		"chave curta":          {map[string]string{"AGENT_KEY": "curta"}, "chave"},
		"proxy inválido":       {map[string]string{"CP_WEBHOOK_PROXY": "ftp://x"}, "CP_WEBHOOK_PROXY"},
		"login não escolhido":  {map[string]string{"CP_AUTH_MODE": ""}, "CP_AUTH_MODE"},
		"catálogo que não lê":  {map[string]string{"CP_BLUEPRINTS_DIR": t.TempDir() + "/nada"}, "nada"},
		"CA do Relay que some": {map[string]string{"CP_RELAY_CA_FILE": "/nao/existe.crt"}, "nao/existe.crt"},
	} {
		t.Run(name, func(t *testing.T) {
			for key, value := range base {
				t.Setenv(key, value)
			}
			for key, value := range tt.set {
				t.Setenv(key, value)
			}
			got, err := waitTurn(t.Context(), quiet, metrics.New("controlplane", "teste"))
			if got != nil || err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("%v", err)
			}
		})
	}
}

func TestSemReservaNadaMuda(t *testing.T) {
	got, err := waitTurn(t.Context(), slog.New(slog.DiscardHandler), metrics.New("controlplane", "teste"))
	if got != nil || err != nil {
		t.Fatalf("%v %v", got, err)
	}
	// Tudo o que a partida e a parada chamam vale sem a vez.
	if _, _, err := outboundClients(got); err != nil {
		t.Error(err)
	}
	got.retire()
	got.cut()
	got.leave()
	if requests, work := got.drain(); requests != drainLimit || work != waitLimit || got.checks() != nil || got.role() != "" {
		t.Errorf("%s %s", requests, work)
	}
}

// relayLane é o registro da vez do Relay, com um pod na vez, e os pods do cluster.
type relayLane struct {
	books
	mu   sync.Mutex
	cuts []string
	pods []provider.PlatformPod
}

func (l *relayLane) Cuts(context.Context, bool) (map[string]time.Time, error) { return nil, nil }

func (l *relayLane) Current(context.Context) (standby.Turn, int, error) {
	return standby.Turn{Epoch: 1, Holder: remote.Holder("relay-a", "127.0.0.1", "x")}, 1, nil
}

func (l *relayLane) Cut(_ context.Context, sandboxID string, _ time.Time) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.cuts = append(l.cuts, sandboxID)
	return nil
}

func (l *relayLane) Pods(context.Context) ([]provider.PlatformPod, error) { return l.pods, nil }
func (l *relayLane) To(context.Context, string) error                     { return nil }

func TestRelayNaoTomaAVezComUmAntigoNoAr(t *testing.T) {
	lane := &relayLane{pods: []provider.PlatformPod{{Name: "relay-a", Aware: true}, {Name: "relay-velho"}}}
	token := strings.Repeat("r", 32)
	try := func() int {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, remote.Path, strings.NewReader(`{"op":"take","id":"relay-a/10.0.0.1/x","turn":{}}`))
		req.Header.Set("Authorization", "Bearer "+token)
		relayLedger(lane, lane, token, standby.DefaultTTL, slog.New(slog.DiscardHandler))[remote.Path].ServeHTTP(rec, req)
		return rec.Code
	}
	if code := try(); code != http.StatusServiceUnavailable {
		t.Errorf("com um Relay sem reserva no ar: %d", code)
	}
	lane.pods = lane.pods[:1]
	if code := try(); code != http.StatusOK {
		t.Errorf("sem ele: %d", code)
	}
}

// O control plane fala com o Relay que está na vez, e o que ele corta fica para o próximo.
func TestSegueORelayDaVezERegistraOsCortes(t *testing.T) {
	var fail atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if fail.Load() {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		_, _ = w.Write([]byte(`{"items":[]}`))
	}))
	defer srv.Close()
	at, _ := url.Parse(srv.URL)
	base := "http://relay.invalid:" + at.Port() // só responde a quem segue a vez
	relay, err := relayclient.New(base, "interno", "")
	if err != nil {
		t.Fatal(err)
	}
	lane := &relayLane{pods: []provider.PlatformPod{{Name: "relay-a", Aware: true}}}
	turn := waiting(&books{})
	turn.relayBooks, turn.relayRoute = lane, lane
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	access, checks := turn.followRelay(ctx, relay, base)
	for until := time.Now().Add(20 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if _, err = relay.List(ctx); err == nil {
			break
		}
		if time.Now().After(until) {
			t.Fatalf("não chegou ao Relay da vez: %v", err)
		}
	}
	for _, check := range checks {
		if err := check.Probe(ctx); err != nil {
			t.Errorf("%s: %v", check.Name, err)
		}
	}
	if len(checks) != 2 {
		t.Errorf("%d conferências do Relay", len(checks))
	}
	fail.Store(true) // congelado: quem assume precisa saber do corte
	if err := access.Revoke(ctx, "sbx-1", time.Now()); err != nil {
		t.Error(err)
	}
	if len(lane.cuts) != 1 || lane.cuts[0] != "sbx-1" {
		t.Errorf("cortes registrados: %v", lane.cuts)
	}
}
