// Comando egress: proxy de saída das sandboxes, com allowlist de domínios.
//
// Variáveis de ambiente:
//
//	EGRESS_ADDR        endereço de escuta (padrão ":3128")
//	EGRESS_ALLOW       domínios da instalação, separados por vírgula;
//	                   ".dominio.com" aceita também subdomínios (obrigatório)
//	EGRESS_ALLOWED_CIDRS  faixas da rede interna a que um destino liberado por
//	                   curinga também pode levar, separadas por vírgula; um
//	                   liberado pelo nome exato não precisa (padrão: nenhuma)
//	EGRESS_POLICY_URL  control plane (ex.: http://controlplane:8090). Com ela,
//	                   vale a lista de Configurações > Rede, que parte de
//	                   EGRESS_ALLOW; sem ela, só EGRESS_ALLOW
//	EGRESS_SCAN_ADDR   segunda porta, só para baixar a base de falhas das imagens;
//	                   vazio (padrão) desliga. Só quem a baixa deve alcançá-la
//	EGRESS_SCAN_ALLOW  domínios dessa porta (padrão: os do ghcr.io). Não entram na
//	                   lista das sandboxes, porque o ghcr.io também aceita envio
//	RELAY_API_TOKEN    segredo para consultar o control plane
//	LOG_FORMAT         registros em text (padrão) ou json
//	LOG_LEVEL          debug, info (padrão), warn ou error
//	EGRESS_METRICS_ADDR  métricas do Prometheus em outra porta; vazio (padrão) desliga
//	METRICS_TOKEN      token exigido na porta das métricas; obrigatório se ela
//	                   escutar em todas as interfaces
package main

import (
	"cmp"
	"context"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"remote-agents/internal/egress"
	"remote-agents/internal/logging"
	"remote-agents/internal/metrics"
)

// version é definido no build via -ldflags "-X main.version=...".
var version = "dev"

func main() {
	log, err := logging.New(os.Stderr, os.Getenv)
	slog.SetDefault(log)
	if err != nil {
		log.Error("egress não iniciado", "erro", err)
		os.Exit(1)
	}
	raw := os.Getenv("EGRESS_ALLOW")
	if raw == "" {
		log.Error("egress não iniciado", "erro", egress.ErrNoAllowlist)
		os.Exit(1)
	}
	addr := os.Getenv("EGRESS_ADDR")
	if addr == "" {
		addr = ":3128"
	}
	declared, err := egress.ParseRanges(os.Getenv(egress.AllowedCIDRsEnv))
	if err != nil {
		log.Error("egress não iniciado", "erro", err)
		os.Exit(1)
	}
	proxy := egress.New(egress.ParseAllowlist(raw), log)
	proxy.Declared = declared
	reg := metrics.New("egress", version)
	decisions := reg.Counter("egress_connections_total", "Pedidos de saída das sandboxes, por decisão.",
		metrics.Label{Name: "decision", Values: egress.Decisions})
	proxy.Decided = func(decision string) { decisions.Inc(decision) }
	lookups := reg.Counter("egress_caller_lookups_total", "Perguntas ao control plane sobre de quem é uma conexão, por resultado.",
		metrics.Label{Name: "result", Values: egress.Lookups})
	proxy.LookedUp = func(result string) { lookups.Inc(result) }
	cuts := reg.Counter("egress_tunnels_closed_total", "Conexões abertas que o proxy cortou, por motivo.",
		metrics.Label{Name: "reason", Values: egress.Cuts})
	proxy.Cut = func(reason string) { cuts.Inc(reason) }
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if url := os.Getenv("EGRESS_POLICY_URL"); url != "" {
		token := os.Getenv("RELAY_API_TOKEN")
		if token == "" {
			log.Error("egress não iniciado: EGRESS_POLICY_URL exige RELAY_API_TOKEN")
			os.Exit(1)
		}
		const routine = "network_policy"
		routines := reg.Routines(routine)
		proxy.Synced = func(err error) { routines.Done(routine, err) }
		base := strings.FieldsFunc(raw, func(r rune) bool { return r == ',' || r == ' ' || r == '\n' })
		go proxy.FollowPolicy(ctx, egress.PolicySource{URL: url, Token: token, Base: base, Interval: 15 * time.Second,
			Client: &http.Client{Timeout: 10 * time.Second}})
	}
	if _, err := reg.Start(ctx, os.Getenv("EGRESS_METRICS_ADDR"), os.Getenv(metrics.TokenEnv), log); err != nil {
		log.Error("egress não iniciado", "erro", err)
		os.Exit(1)
	}
	serve := func(addr string, handler http.Handler) error {
		srv := &http.Server{Addr: addr, Handler: handler, ReadHeaderTimeout: 10 * time.Second, ErrorLog: logging.ServerErrors(log)}
		go func() {
			<-ctx.Done()
			_ = srv.Close()
		}()
		log.Info("egress ouvindo", "endereco", addr)
		return srv.ListenAndServe()
	}
	if scanAddr := os.Getenv("EGRESS_SCAN_ADDR"); scanAddr != "" {
		// Lista fixa: a de Configurações > Rede é das sandboxes.
		scan := egress.New(egress.ParseAllowlist(cmp.Or(os.Getenv("EGRESS_SCAN_ALLOW"), egress.DefaultScanHosts)), log)
		scan.Declared = declared
		go func() {
			// Sem ela, só a base de falhas envelhece: as sandboxes não podem ficar sem rede.
			if err := serve(scanAddr, scan); err != nil && err != http.ErrServerClosed {
				log.Error("a porta da base de falhas não abriu", "endereco", scanAddr, "erro", err)
			}
		}()
	}
	if err := serve(addr, proxy); err != nil && err != http.ErrServerClosed {
		log.Error("egress encerrado", "erro", err)
		os.Exit(1)
	}
}
