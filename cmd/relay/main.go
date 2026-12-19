// Comando relay: gateway que liga os terminais do navegador aos agentd das sandboxes.
//
// Variáveis de ambiente:
//
//	RELAY_ADDR             endereço de escuta (padrão ":8080")
//	RELAY_AGENT_KEY        chave HMAC dos tokens de agente, 32+ bytes (obrigatório)
//	RELAY_API_TOKEN        token interno exigido nas rotas do navegador (control plane)
//	RELAY_PLATFORM_URL     URL interna do control plane, que atende as ferramentas (MCP)
//	                       dos agentes; vazia desliga as ferramentas
//	RELAY_ALLOWED_ORIGINS  padrões de Origin aceitos, separados por vírgula
//	                       (ex.: "localhost:5173")
//	RELAY_TLS_CERT_FILE    certificado TLS (PEM); relido quando o arquivo muda
//	RELAY_TLS_KEY_FILE     chave do certificado; sem os dois, o relay fala HTTP puro
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"remote-agents/internal/relay"
	"remote-agents/internal/tlsconf"
)

func main() {
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	if err := run(log); err != nil {
		log.Error("relay encerrado com erro", "erro", err)
		os.Exit(1)
	}
}

func run(log *slog.Logger) error {
	srv, err := relay.NewServer(relay.Config{
		AgentKey:       []byte(os.Getenv("RELAY_AGENT_KEY")),
		APIToken:       os.Getenv("RELAY_API_TOKEN"),
		PlatformURL:    os.Getenv("RELAY_PLATFORM_URL"),
		AllowedOrigins: splitList(os.Getenv("RELAY_ALLOWED_ORIGINS")),
	}, log)
	if err != nil {
		return err
	}

	httpSrv := &http.Server{
		Addr:              envOr("RELAY_ADDR", ":8080"),
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	certFile, keyFile := os.Getenv("RELAY_TLS_CERT_FILE"), os.Getenv("RELAY_TLS_KEY_FILE")
	useTLS := certFile != "" || keyFile != ""
	if useTLS {
		if httpSrv.TLSConfig, err = tlsconf.Server(certFile, keyFile); err != nil {
			return err
		}
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	errc := make(chan error, 1)
	go func() {
		log.Info("relay ouvindo", "endereco", httpSrv.Addr, "tls", useTLS)
		if useTLS {
			errc <- httpSrv.ListenAndServeTLS("", "")
			return
		}
		errc <- httpSrv.ListenAndServe()
	}()

	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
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
