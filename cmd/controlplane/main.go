// Comando controlplane: API da plataforma (usuários, blueprints, ciclo de vida
// das sandboxes, auditoria) e porta de entrada única da interface web.
//
// Variáveis de ambiente principais (ver deploy/compose/docker-compose.yml):
//
//	CP_ADDR, CP_DATABASE_URL, CP_RELAY_URL, RELAY_API_TOKEN, AGENT_KEY,
//	CP_AGENT_RELAY_URL, CP_EGRESS_PROXY, CP_SANDBOX_IMAGE, CP_SANDBOX_NETWORK,
//	CP_BLUEPRINTS_FILE, CP_PUBLIC_URL, CP_ALLOWED_ORIGINS, CP_AUTH_MODE (dev|oidc),
//	CP_DOCKER_SOCKET, CP_OPENBAO_URL, OPENBAO_TOKEN, CP_GITLAB_URL, CP_HOOK_BASE_URL
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/api"
	"remote-agents/internal/controlplane/auth"
	"remote-agents/internal/controlplane/gitlab"
	"remote-agents/internal/controlplane/pgstore"
	"remote-agents/internal/controlplane/provider"
	"remote-agents/internal/controlplane/relayclient"
	"remote-agents/internal/controlplane/secrets"
)

func main() {
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	if err := run(log); err != nil {
		log.Error("control plane encerrado com erro", "erro", err)
		os.Exit(1)
	}
}

func run(log *slog.Logger) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	catalog, err := cp.LoadCatalog(env("CP_BLUEPRINTS_FILE", "deploy/blueprints.yaml"))
	if err != nil {
		return err
	}
	store, err := pgstore.Open(ctx, must("CP_DATABASE_URL"))
	if err != nil {
		return err
	}
	defer store.Close()

	relay, err := relayclient.New(env("CP_RELAY_URL", "http://relay:8080"), must("RELAY_API_TOKEN"))
	if err != nil {
		return err
	}
	vault := secretsKV(log)
	userSecrets := secrets.NewStore(vault)
	relayURL, _ := url.Parse(env("CP_AGENT_RELAY_URL", "ws://relay:8080"))
	svc := cp.NewService(cp.Config{
		AgentKey:      []byte(must("AGENT_KEY")),
		AgentRelayURL: relayURL.String(),
		RelayHost:     relayURL.Hostname(),
		EgressProxy:   os.Getenv("CP_EGRESS_PROXY"),
		Network:       env("CP_SANDBOX_NETWORK", "remote-agents-sandboxes"),
		SandboxImage:  env("CP_SANDBOX_IMAGE", "remote-agents/sandbox:dev"),
		OrgContext:    catalog.OrgContext,
	}, store, provider.NewDockerSocket(env("CP_DOCKER_SOCKET", "/var/run/docker.sock")), relay, userSecrets, catalog.Blueprints, log)
	if err := svc.Reconcile(ctx); err != nil {
		log.Warn("reconciliação inicial falhou", "erro", err)
	}

	authn, err := authenticator(ctx)
	if err != nil {
		return err
	}
	gl := gitlab.New()
	automation := cp.NewAutomation(svc, store, relay, userSecrets, gl, log)
	publicURL := env("CP_PUBLIC_URL", "http://localhost:5173")
	srv := api.New(api.Config{
		PublicURL:      publicURL,
		AllowedOrigins: split(os.Getenv("CP_ALLOWED_ORIGINS")),
		SecureCookies:  os.Getenv("CP_SECURE_COOKIES") == "true",
	}, svc, store, authn, relay, log,
		&api.Integrations{Secrets: userSecrets, GitLab: gl, DefaultGitLab: env("CP_GITLAB_URL", "https://gitlab.com")},
		&api.AutomationRoutes{Automation: automation, HookBaseURL: env("CP_HOOK_BASE_URL", publicURL)},
	)

	httpSrv := &http.Server{Addr: env("CP_ADDR", ":8090"), Handler: srv.Handler(), ReadHeaderTimeout: 10 * time.Second}
	errc := make(chan error, 1)
	go func() {
		log.Info("control plane ouvindo", "endereco", httpSrv.Addr)
		errc <- httpSrv.ListenAndServe()
	}()
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := httpSrv.Shutdown(shutdown); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	svc.Wait()
	automation.Wait()
	return nil
}

// secretsKV usa o OpenBao quando configurado; sem ele, guarda em memória
// (só para desenvolvimento: os segredos somem ao reiniciar).
func secretsKV(log *slog.Logger) secrets.KV {
	if addr := os.Getenv("CP_OPENBAO_URL"); addr != "" {
		return secrets.NewVault(addr, must("OPENBAO_TOKEN"))
	}
	log.Warn("CP_OPENBAO_URL não definido: segredos em memória, apenas para desenvolvimento")
	return secrets.NewMemory()
}

func authenticator(_ context.Context) (auth.Authenticator, error) {
	switch mode := env("CP_AUTH_MODE", "dev"); mode {
	case "dev":
		return auth.NewDev("/api/auth/callback"), nil
	default:
		return nil, fmt.Errorf("CP_AUTH_MODE desconhecido: %q", mode)
	}
}

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func must(key string) string {
	v := os.Getenv(key)
	if v == "" {
		fmt.Fprintf(os.Stderr, "variável obrigatória ausente: %s\n", key)
		os.Exit(2)
	}
	return v
}

func split(raw string) []string {
	var out []string
	for _, p := range strings.Split(raw, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
