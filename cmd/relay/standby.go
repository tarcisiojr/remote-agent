package main

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"remote-agents/internal/metrics"
	"remote-agents/internal/standby"
	"remote-agents/internal/standby/remote"
)

// Este arquivo liga a reserva do Relay (RELAY_STANDBY, ADR 0062): a réplica disputa a vez
// pelo control plane, e só quem está nela atende.

// turn é a vez desta réplica. nil é um Relay sem reserva.
type turn struct {
	log   *slog.Logger
	guard *standby.Guard
	front *standby.Front
	// lease e stopKeeping existem depois de assume.
	lease       *standby.Lease
	stopKeeping context.CancelFunc
}

// newTurn lê a configuração da reserva. Chame antes de criar qualquer cliente HTTP: a guarda
// fica no transporte de que eles partem.
func newTurn(log *slog.Logger, revoke func(sandboxID string, before time.Time)) (*turn, error) {
	switch envOr("RELAY_STANDBY", "false") {
	case "false":
		return nil, nil
	case "true":
	default:
		return nil, errors.New("RELAY_STANDBY precisa ser true ou false")
	}
	ttl, err := time.ParseDuration(envOr("RELAY_STANDBY_TTL", standby.DefaultTTL.String()))
	if err != nil || ttl < standby.MinTTL || ttl > standby.MaxTTL {
		return nil, fmt.Errorf("RELAY_STANDBY_TTL precisa ser uma duração de %s a %s", standby.MinTTL, standby.MaxTTL)
	}
	id := remote.Holder(os.Getenv("POD_NAME"), os.Getenv("RELAY_POD_IP"), strings.ToLower(rand.Text()[:8]))
	if _, _, ok := remote.ParseHolder(id); !ok {
		return nil, errors.New("RELAY_STANDBY exige POD_NAME e RELAY_POD_IP, o endereço em que o control plane o alcança")
	}
	client, err := remote.NewClient(os.Getenv("RELAY_TURN_URL"), os.Getenv("RELAY_API_TOKEN"), revoke)
	if err != nil {
		return nil, fmt.Errorf("RELAY_TURN_URL: %w", err)
	}
	t := &turn{log: log, guard: &standby.Guard{}}
	t.front = &standby.Front{
		Elector: &standby.Elector{Ledger: client, ID: id, TTL: ttl, Log: log},
		Health:  "/healthz", Ready: "/readyz",
	}
	base := http.DefaultTransport.(*http.Transport)
	base.DialContext = t.guard.Dial(base.DialContext)
	return t, nil
}

// open prende srv à vez: a porta abre já, e até a vez chegar só responde a saúde.
func (t *turn) open(ln net.Listener, srv *http.Server) net.Listener {
	if t == nil {
		return ln
	}
	srv.Handler = t.front
	return t.guard.Listener(ln)
}

// assume espera a vez e passa a atender com handler. Se ela se perder, exit termina o
// processo: a outra réplica vai começar, e nada do que está aberto aqui vale mais.
func (t *turn) assume(ctx context.Context, handler http.Handler, exit func()) error {
	if t == nil {
		return nil
	}
	lease, err := t.front.Elector.Acquire(ctx)
	if err != nil {
		return err
	}
	t.lease = lease
	t.guard.Hold(lease)
	keep, stop := context.WithCancel(context.WithoutCancel(ctx)) // a vez dura até a parada terminar
	t.stopKeeping = stop
	go lease.Keep(keep)
	go func() {
		<-lease.Lost()
		t.guard.Cut()
		t.log.Error("este Relay perdeu a vez e vai terminar; ele volta como reserva")
		exit()
	}()
	t.front.Serve(handler)
	t.log.Info("Relay na vez", "vez", lease.Turn.Epoch)
	return nil
}

// leave corta o que ficou aberto e entrega a vez: daqui em diante nada mais sai deste
// processo, e a outra réplica pode começar.
func (t *turn) leave() {
	if t == nil || t.lease == nil {
		return
	}
	t.guard.Cut()
	t.stopKeeping()
	if err := t.lease.Release(context.Background()); err != nil {
		t.log.Warn("a vez não foi entregue; a reserva assume quando o prazo vencer", "erro", err)
		return
	}
	t.log.Info("vez entregue", "vez", t.lease.Turn.Epoch)
}

// drain é quanto a parada espera os pedidos em andamento. Com uma reserva esperando, menos:
// enquanto isso, ninguém recebe conexões novas.
func (t *turn) drain() time.Duration {
	if t == nil {
		return 10 * time.Second
	}
	return 5 * time.Second
}

// measure publica o papel desta réplica, onde há reserva.
func (t *turn) measure(reg *metrics.Registry) {
	if t != nil {
		standby.Measure(reg, t.front.Lease)
	}
}
