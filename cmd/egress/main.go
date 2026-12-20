// Comando egress: proxy de saída das sandboxes, com allowlist de domínios.
//
// Variáveis de ambiente:
//
//	EGRESS_ADDR        endereço de escuta (padrão ":3128")
//	EGRESS_ALLOW       domínios da instalação, separados por vírgula;
//	                   ".dominio.com" aceita também subdomínios (obrigatório)
//	EGRESS_POLICY_URL  control plane (ex.: http://controlplane:8090). Com ela,
//	                   vale a lista de Configurações > Rede, que parte de
//	                   EGRESS_ALLOW; sem ela, só EGRESS_ALLOW
//	RELAY_API_TOKEN    segredo para consultar o control plane
package main

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"remote-agents/internal/egress"
)

func main() {
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	raw := os.Getenv("EGRESS_ALLOW")
	if raw == "" {
		log.Error("egress não iniciado", "erro", egress.ErrNoAllowlist)
		os.Exit(1)
	}
	addr := os.Getenv("EGRESS_ADDR")
	if addr == "" {
		addr = ":3128"
	}
	proxy := egress.New(egress.ParseAllowlist(raw), log)
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if url := os.Getenv("EGRESS_POLICY_URL"); url != "" {
		token := os.Getenv("RELAY_API_TOKEN")
		if token == "" {
			log.Error("egress não iniciado: EGRESS_POLICY_URL exige RELAY_API_TOKEN")
			os.Exit(1)
		}
		base := strings.FieldsFunc(raw, func(r rune) bool { return r == ',' || r == ' ' || r == '\n' })
		go proxy.FollowPolicy(ctx, egress.PolicySource{URL: url, Token: token, Base: base, Interval: 15 * time.Second,
			Client: &http.Client{Timeout: 10 * time.Second}})
	}
	srv := &http.Server{Addr: addr, Handler: proxy, ReadHeaderTimeout: 10 * time.Second}
	go func() {
		<-ctx.Done()
		_ = srv.Close()
	}()
	log.Info("egress ouvindo", "endereco", addr)
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Error("egress encerrado", "erro", err)
		os.Exit(1)
	}
}
