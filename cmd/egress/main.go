// Comando egress: proxy de saída das sandboxes, com allowlist de domínios.
//
// Variáveis de ambiente:
//
//	EGRESS_ADDR   endereço de escuta (padrão ":3128")
//	EGRESS_ALLOW  domínios permitidos, separados por vírgula; ".dominio.com"
//	              aceita também subdomínios (obrigatório)
package main

import (
	"log/slog"
	"net/http"
	"os"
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
	srv := &http.Server{
		Addr:              addr,
		Handler:           egress.New(egress.ParseAllowlist(raw), log),
		ReadHeaderTimeout: 10 * time.Second,
	}
	log.Info("egress ouvindo", "endereco", addr)
	if err := srv.ListenAndServe(); err != nil {
		log.Error("egress encerrado", "erro", err)
		os.Exit(1)
	}
}
