package main

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"remote-agents/internal/agenttoken"
	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/blueprints"
	"remote-agents/internal/controlplane/health"
	"remote-agents/internal/controlplane/mcpservers"
	"remote-agents/internal/controlplane/pgstore"
	"remote-agents/internal/controlplane/provider"
	"remote-agents/internal/controlplane/relayclient"
	"remote-agents/internal/controlplane/relayturn"
	"remote-agents/internal/controlplane/telemetry"
	"remote-agents/internal/controlplane/webhooks"
	"remote-agents/internal/logging"
	"remote-agents/internal/metrics"
	"remote-agents/internal/standby"
	"remote-agents/internal/standby/remote"
)

// Este arquivo liga a reserva do control plane (CP_STANDBY, ADR 0058): a réplica espera a
// vez aqui, antes de abrir o banco, e daí em diante a partida é a de sempre.

const (
	// routeEvery é de quanto em quanto tempo se confere para onde o tráfego vai.
	routeEvery = 10 * time.Second
	// Com uma reserva esperando, a parada é mais curta: o que não couber recomeça nela.
	reserveDrain = 5 * time.Second
	reserveWait  = 10 * time.Second
)

// ledger é o registro da vez, com a barreira que encerra as conexões de quem a perdeu.
type ledger interface {
	standby.Ledger
	Fence(ctx context.Context, epoch int32) error
	Close()
}

// turn é a vez desta réplica. nil é uma plataforma sem reserva.
type turn struct {
	log    *slog.Logger
	ledger ledger
	lease  *standby.Lease
	guard  *standby.Guard
	front  *standby.Front
	route  *provider.ActiveRoute
	pod    string
	errc   chan error
	// relayBooks é a vez do Relay, que esta réplica leva a ele em qualquer papel, e
	// relayRoute, a rota até os pods dele (ADR 0062).
	relayBooks relayBooks
	relayRoute relayturn.Route
	// stopKeeping para a renovação.
	stopKeeping context.CancelFunc
}

// waitTurn espera a vez, se CP_STANDBY a liga. Enquanto espera, a réplica só confere se
// poderia assumir e responde a prontidão.
func waitTurn(ctx context.Context, log *slog.Logger, reg *metrics.Registry) (*turn, error) {
	switch env("CP_STANDBY", "false") {
	case "false":
		return nil, nil
	case "true":
	default:
		return nil, errors.New("CP_STANDBY precisa ser true ou false")
	}
	ttl, err := time.ParseDuration(env("CP_STANDBY_TTL", standby.DefaultTTL.String()))
	if err != nil || ttl < standby.MinTTL || ttl > standby.MaxTTL {
		return nil, fmt.Errorf("CP_STANDBY_TTL precisa ser uma duração de %s a %s", standby.MinTTL, standby.MaxTTL)
	}
	t := &turn{log: log, pod: must("POD_NAME"), guard: &standby.Guard{}, errc: make(chan error, 1)}
	// Antes de qualquer cliente: quase todos partem deste transporte.
	base := http.DefaultTransport.(*http.Transport)
	base.DialContext = t.guard.Dial(base.DialContext)
	prov, err := preflight(ctx, log)
	if err != nil {
		return nil, err
	}
	kube, ok := prov.(*provider.Kubernetes)
	if !ok {
		return nil, errors.New("CP_STANDBY só vale com CP_PROVIDER=kubernetes")
	}
	t.route = kube.ActiveRoute(must("POD_NAMESPACE"), "controlplane")
	if os.Getenv("CP_OPENBAO_URL") == "" {
		return nil, errors.New("CP_STANDBY exige CP_OPENBAO_URL: sem o cofre, cada réplica teria os próprios segredos")
	}
	turns, err := pgstore.OpenTurns(ctx, must("CP_DATABASE_URL"), ttl, log)
	if err != nil {
		return nil, err
	}
	t.ledger = turns
	elector := &standby.Elector{Ledger: turns, ID: t.pod + "/" + strings.ToLower(rand.Text()[:8]), TTL: ttl, Log: log, Able: turns.Able}
	t.relayRoute = kube.ActiveRoute(must("POD_NAMESPACE"), "relay")
	relayTurns, err := pgstore.OpenRelayTurns(ctx, must("CP_DATABASE_URL"), ttl, log)
	if err != nil {
		return nil, err
	}
	t.relayBooks = relayTurns
	t.front = &standby.Front{Elector: elector, Always: relayLedger(t.relayBooks, t.relayRoute, must("RELAY_API_TOKEN"), ttl, log)}
	standby.Measure(reg, t.front.Lease)
	if err := t.listen(ctx); err != nil {
		return nil, err
	}
	if err := t.assume(ctx, func() { os.Exit(1) }); err != nil {
		return nil, err
	}
	return t, nil
}

// relayLedger atende a vez do Relay, em qualquer papel desta réplica. O Relay espera um
// quinto do prazo por resposta: a consulta ao cluster leva no máximo metade disso.
func relayLedger(books remote.Books, route relayturn.Route, token string, ttl time.Duration, log *slog.Logger) map[string]http.Handler {
	clearance := &relayturn.Clearance{Route: route, Wait: ttl / 10}
	return map[string]http.Handler{remote.Path: &remote.Handler{Books: books, Token: token, Clear: clearance.Clear, Log: log}}
}

// relayBooks é o registro da vez do Relay.
type relayBooks interface {
	remote.Books
	relayturn.Books
	Close()
}

// assume espera a vez e só volta quando nada da réplica anterior pode mais gravar. Se a vez
// se perder depois disso, exit termina o processo.
func (t *turn) assume(ctx context.Context, exit func()) (err error) {
	if t.lease, err = t.front.Elector.Acquire(ctx); err != nil {
		return err
	}
	t.front.Begin()
	t.guard.Hold(t.lease)
	keep, stop := context.WithCancel(context.WithoutCancel(ctx)) // a vez dura até a parada terminar
	t.stopKeeping = stop
	go t.lease.Keep(keep)
	go t.exitWhenLost(exit)
	if err := t.ledger.Fence(ctx, t.lease.Turn.Epoch); err != nil {
		t.leave()
		return err
	}
	return nil
}

// exitWhenLost termina o processo se a vez acabar: a outra réplica já pode estar para
// começar, e nada do que está na memória daqui vale mais.
func (t *turn) exitWhenLost(exit func()) {
	<-t.lease.Lost()
	t.guard.Cut()
	t.log.Error("esta réplica perdeu a vez e vai terminar; ela volta como reserva")
	exit()
}

func (t *turn) listen(ctx context.Context) error {
	srv := &http.Server{Addr: env("CP_ADDR", ":8090"), Handler: t.front, ReadHeaderTimeout: 10 * time.Second, ErrorLog: logging.ServerErrors(t.log)}
	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", srv.Addr)
	if err != nil {
		return err
	}
	go func() { t.errc <- srv.Serve(t.guard.Listener(ln)) }()
	t.front.Server = srv
	return nil
}

// open abre o banco para esta vez.
func (t *turn) open(ctx context.Context, url string) (*pgstore.Store, error) {
	if t == nil {
		return pgstore.Open(ctx, url)
	}
	return pgstore.OpenActive(ctx, url, t.lease.Turn.Epoch, t.guard.Dial)
}

// followRelay acompanha a vez do Relay até ctx acabar. Sem reserva, o cliente do Relay fica
// como está.
func (t *turn) followRelay(ctx context.Context, relay *relayclient.Client, relayURL string) (cp.AgentAccess, []health.Check) {
	if t == nil {
		return relay, nil
	}
	port := "8080"
	if u, err := url.Parse(relayURL); err == nil {
		port = cmp.Or(u.Port(), port)
	}
	follower := &relayturn.Follower{Books: t.relayBooks, Route: t.relayRoute, Relay: relay, Port: port, Log: t.log}
	go follower.Run(ctx)
	return follower, []health.Check{{Name: telemetry.RelayReserve, Probe: follower.Reserve}, {Name: telemetry.RelayRoute, Probe: follower.Routed}}
}

// checks é o que a saúde mostra a mais: falta de reserva não tira a plataforma do ar.
func (t *turn) checks() []health.Check {
	if t == nil {
		return nil
	}
	return []health.Check{{Name: telemetry.Reserve, Probe: func(context.Context) error {
		if t.lease.Reserves() == 0 {
			return errors.New("nenhuma outra réplica pode assumir agora")
		}
		return nil
	}}}
}

// role é o papel que a prontidão mostra; vazio sem reserva.
func (t *turn) role() string {
	if t == nil {
		return ""
	}
	return standby.RoleActive
}

// attend atende com handler e traz o tráfego para cá.
func (t *turn) attend(ctx context.Context, handler http.Handler) (*http.Server, <-chan error) {
	t.front.Serve(handler)
	go func() {
		failing := false
		for ctx.Err() == nil {
			err := t.route.To(ctx, t.pod)
			pause := routeEvery
			if err != nil && ctx.Err() == nil {
				pause = time.Second
				if !failing {
					t.log.Error("o tráfego não veio para a réplica ativa; tentando de novo", "erro", err)
				}
			}
			failing = err != nil
			select {
			case <-ctx.Done():
			case <-time.After(pause):
			}
		}
	}()
	t.log.Info("control plane na vez", "endereco", t.front.Server.Addr, "vez", t.lease.Turn.Epoch)
	return t.front.Server, t.errc
}

// drain é quanto a parada espera os pedidos e o trabalho em andamento.
func (t *turn) drain() (requests, work time.Duration) {
	if t == nil {
		return drainLimit, waitLimit
	}
	return reserveDrain, reserveWait
}

// retire deixa de receber tráfego novo. O que está aberto continua até leave.
func (t *turn) retire() {
	if t == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := t.route.Leave(ctx, t.pod); err != nil {
		t.log.Warn("o tráfego só sai desta réplica quando a outra assumir", "erro", err)
	}
}

// cut encerra o que ficou aberto. Vem antes de fechar o banco, que espera quem ainda usa
// uma conexão.
func (t *turn) cut() {
	if t != nil {
		t.guard.Cut()
	}
}

// outboundClients cria os clientes que não partem do transporte padrão, já na guarda da vez.
func outboundClients(t *turn) (*webhooks.Sender, *mcpservers.Client, error) {
	sender, hooksErr := webhooks.NewSender(os.Getenv("CP_WEBHOOK_ALLOWED_CIDRS"), os.Getenv("CP_WEBHOOK_PROXY"))
	mcp, mcpErr := mcpservers.NewClient(os.Getenv("CP_MCP_ALLOWED_CIDRS"), os.Getenv("CP_MCP_PROXY"))
	if err := errors.Join(hooksErr, mcpErr); err != nil {
		return nil, nil, err
	}
	if t != nil {
		sender.WrapDial(t.guard.Dial)
		mcp.WrapDial(t.guard.Dial)
	}
	return sender, mcp, nil
}

// leave entrega a vez. Chame com o banco já fechado: daqui em diante nada mais sai deste
// processo, e a outra réplica pode começar.
func (t *turn) leave() {
	if t == nil {
		return
	}
	t.guard.Cut()
	t.stopKeeping()
	if err := t.lease.Release(context.Background()); err != nil {
		t.log.Warn("a vez não foi entregue; a reserva assume quando o prazo vencer", "erro", err)
	} else {
		t.log.Info("vez entregue", "vez", t.lease.Turn.Epoch)
	}
	t.ledger.Close()
	if t.relayBooks != nil {
		t.relayBooks.Close()
	}
}

// preflight confere o que a partida vai usar, sem mudar nada, para um erro de configuração
// aparecer ao instalar a reserva, e não na hora em que ela precisa assumir.
func preflight(ctx context.Context, log *slog.Logger) (provider.Provider, error) {
	_, catalogErr := blueprints.LoadCatalog(env("CP_BLUEPRINTS_DIR", "deploy/blueprints"))
	for _, key := range []string{"CP_DATABASE_URL", "RELAY_API_TOKEN", "AGENT_KEY"} {
		must(key)
	}
	keys := agenttoken.Keys{Current: []byte(os.Getenv("AGENT_KEY")), Previous: []byte(os.Getenv("AGENT_KEY_PREVIOUS"))}
	_, relayErr := readOptional(os.Getenv("CP_RELAY_CA_FILE"))
	_, limitsErr := readLimits()
	_, _, ttlErr := tokenTTLs()
	_, repeatErr := repeatLimit()
	_, imagesErr := cp.ParseAgentImages(os.Getenv("CP_AGENT_IMAGES"))
	_, _, clientsErr := outboundClients(nil)
	prov, provErr := computeProvider()
	if err := errors.Join(catalogErr, keys.Check(), relayErr, limitsErr, ttlErr, repeatErr, imagesErr, clientsErr, provErr); err != nil {
		return nil, err
	}
	if _, err := authenticator(ctx, log, env("CP_PUBLIC_URL", "http://localhost:5173")); err != nil {
		return nil, err
	}
	if os.Getenv("CP_AUTH_MODE") == "local" {
		must("CP_ADMIN_EMAIL")
		must("ADMIN_PASSWORD")
	}
	return prov, nil
}
