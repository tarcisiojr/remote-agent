package main

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"remote-agents/internal/metrics"
	"remote-agents/internal/standby"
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
