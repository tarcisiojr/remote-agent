// Comando relay: gateway que liga os terminais do navegador aos agentd das sandboxes.
//
// Variáveis de ambiente:
//
//	RELAY_ADDR             endereço de escuta (padrão ":8080")
//	RELAY_AGENT_KEY        chave HMAC dos tokens de agente, 32+ bytes (obrigatório)
//	RELAY_AGENT_KEY_PREVIOUS  chave anterior, aceita enquanto dura a troca dela
//	RELAY_API_TOKEN        token interno exigido nas rotas do navegador (control plane)
//	RELAY_PLATFORM_URL     URL interna do control plane, que atende as ferramentas (MCP)
//	                       dos agentes; vazia desliga as ferramentas
//	RELAY_ALLOWED_ORIGINS  padrões de Origin aceitos, separados por vírgula
//	                       (ex.: "localhost:5173")
//	RELAY_TLS_CERT_FILE    certificado TLS (PEM); relido quando o arquivo muda
//	RELAY_TLS_KEY_FILE     chave do certificado; sem os dois, o relay fala HTTP puro
//	RELAY_STANDBY          true espera a vez e só então atende (só no Kubernetes; ver
//	                       docs/operations/alta-disponibilidade.md)
//	RELAY_STANDBY_TTL      prazo da vez sem renovação (padrão 15s)
//	RELAY_TURN_URL         endereço que resolve para todas as réplicas do control plane
//	POD_NAME, RELAY_POD_IP este pod, para o tráfego chegar a ele
//	LOG_FORMAT, LOG_LEVEL  registros: text (padrão) ou json; debug, info (padrão), warn ou error
//	RELAY_METRICS_ADDR     métricas do Prometheus em outra porta; vazio (padrão) desliga
//	METRICS_TOKEN          token exigido na porta das métricas; obrigatório se ela
//	                       escutar em todas as interfaces
package main

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"remote-agents/internal/agenttoken"
	"remote-agents/internal/logging"
	"remote-agents/internal/metrics"
	"remote-agents/internal/relay"
	"remote-agents/internal/tlsconf"
)

// version é definido no build via -ldflags "-X main.version=...".
var version = "dev"

func main() {
	log, err := logging.New(os.Stderr, os.Getenv)
	slog.SetDefault(log)
	if err == nil {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		err = run(ctx, log, func() { os.Exit(1) })
		stop()
	}
	if err != nil {
		log.Error("relay encerrado com erro", "erro", err)
		os.Exit(1)
	}
}

// run atende até ctx acabar. Se a vez se perder, exit termina o processo.
func run(ctx context.Context, log *slog.Logger, exit func()) error {
	reg := metrics.New("relay", version)
	var srv *relay.Server
	turn, err := newTurn(log, func(sandboxID string, before time.Time) { srv.Revoke(sandboxID, before) })
	if err != nil {
		return err
	}
	srv, err = relay.NewServer(relay.Config{
		AgentKeys: agenttoken.Keys{
			Current: []byte(os.Getenv("RELAY_AGENT_KEY")), Previous: []byte(os.Getenv("RELAY_AGENT_KEY_PREVIOUS")),
		},
		APIToken:       os.Getenv("RELAY_API_TOKEN"),
		PlatformURL:    os.Getenv("RELAY_PLATFORM_URL"),
		AllowedOrigins: splitList(os.Getenv("RELAY_ALLOWED_ORIGINS")),
		Observe:        reg.HTTP(),
	}, log)
	if err != nil {
		return err
	}

	httpSrv := &http.Server{
		Addr:              envOr("RELAY_ADDR", ":8080"),
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ErrorLog:          logging.ServerErrors(log),
	}

	certFile, keyFile := os.Getenv("RELAY_TLS_CERT_FILE"), os.Getenv("RELAY_TLS_KEY_FILE")
	useTLS := certFile != "" || keyFile != ""
	if useTLS {
		if httpSrv.TLSConfig, err = tlsconf.Server(certFile, keyFile); err != nil {
			return err
		}
	}

	reg.Gauge("relay_agents", "Sandboxes com o agentd conectado.", func() float64 { return float64(srv.Hub().Count()) })
	reg.Gauge("relay_terminals", "Terminais abertos no navegador.", func() float64 { return float64(srv.Terminals()) })
	turn.measure(reg)
	if _, err := reg.Start(ctx, os.Getenv("RELAY_METRICS_ADDR"), os.Getenv(metrics.TokenEnv), log); err != nil {
		return err
	}

	handler := httpSrv.Handler
	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", httpSrv.Addr)
	if err != nil {
		return err
	}
	ln = turn.open(ln, httpSrv)
	errc := make(chan error, 1)
	go func() {
		log.Info("relay ouvindo", "endereco", httpSrv.Addr, "tls", useTLS)
		if useTLS {
			errc <- httpSrv.ServeTLS(ln, "", "")
			return
		}
		errc <- httpSrv.Serve(ln)
	}()
	if err := turn.assume(ctx, handler, exit); err != nil {
		return nil // parou enquanto esperava a vez
	}
	defer turn.leave()

	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), turn.drain())
	defer cancel()
	if err := httpSrv.Shutdown(shutdownCtx); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func splitList(raw string) []string {
	var out []string
	for _, p := range strings.Split(raw, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
