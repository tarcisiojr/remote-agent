// Comando controlplane: API da plataforma (usuários, blueprints, ciclo de vida
// das sandboxes, auditoria) e porta de entrada única da interface web.
//
// Variáveis de ambiente principais (ver deploy/compose/docker-compose.yml):
//
//	CP_ADDR, CP_DATABASE_URL, CP_RELAY_URL, RELAY_API_TOKEN, AGENT_KEY,
//	CP_AGENT_RELAY_URL, CP_EGRESS_PROXY, CP_SANDBOX_IMAGE, CP_SANDBOX_NETWORK,
//	CP_AGENT_IMAGES (imagens dos agentes da plataforma: claude=imagem,opencode=imagem),
//	CP_BLUEPRINTS_DIR, CP_PUBLIC_URL, CP_ALLOWED_ORIGINS, CP_AUTH_MODE (dev|oidc),
//	CP_DOCKER_SOCKET, CP_INSTANCE_ID (separa control planes no mesmo Docker; vazio
//	se é o único), CP_OPENBAO_URL, OPENBAO_TOKEN, CP_GITLAB_URL, CP_GITHUB_URL,
//	CP_HOOK_BASE_URL, CP_PREVIEW_DOMAIN (endereços das portas das sandboxes; vazio desliga),
//	CP_OIDC_ISSUER_URL, CP_OIDC_DISCOVERY_URL, CP_OIDC_CLIENT_ID, OIDC_CLIENT_SECRET,
//	CP_ADMIN_EMAIL, ADMIN_PASSWORD (primeira conta, com CP_AUTH_MODE=local),
//	CP_OIDC_REQUIRE_ACR e CP_OIDC_REQUIRE_AMR (o que o ID token precisa provar, por vírgula),
//	CP_OIDC_ADMIN_ROLE, CP_MAX_SANDBOXES_PER_USER, CP_IDLE_TIMEOUT, CP_PROVIDER,
//	CP_AUDIT_MIN_DAYS (menor prazo que a tela aceita para guardar a auditoria, 180),
//	CP_RELAY_CA_FILE (CA do Relay, repassada às sandboxes),
//	CP_KUBE_NAMESPACE, CP_KUBE_RUNTIME_CLASS, CP_KUBE_STORAGE_CLASS, CP_KUBE_SNAPSHOT_CLASS, CP_KUBE_*_SIZE,
//	CP_KUBE_DOCKER_IMAGE (dockerd das sandboxes com Docker; exige CP_KUBE_RUNTIME_CLASS)
//
// Acesso das sandboxes (ver docs/operations/chave-dos-agentes.md):
//
//	AGENT_KEY_PREVIOUS (a chave anterior, durante a troca), CP_AGENT_TOKEN_TTL
//	(validade padrão do token do agentd, 1h), CP_AGENT_BOOT_TOKEN_TTL (validade do
//	token das imagens que não renovam, 720h; 0 deixa de aceitá-las) e
//	CP_AGENT_REPEAT_LIMIT (renovações seguidas com a mesma credencial até avisar, 3)
//
// Ritmo das rotinas, que raramente precisa mudar (o make e2e o encurta):
//
//	CP_IDLE_CHECK_INTERVAL (1m; de quanto em quanto tempo se procuram as sandboxes
//	ociosas) e CP_LOST_AFTER (2m; há quanto tempo sem conexão uma sandbox é
//	procurada no Docker ou no Kubernetes, em conferências a cada quarto disso)
//
// Gravação de sessões (ver docs/operations/gravar-sessoes.md):
//
//	CP_RECORDINGS_MAX_MB (10240; quanto as gravações de todos podem ocupar no banco; 0 não
//	limita)
//
// Verificação das imagens (ver docs/operations/seguranca-blueprints.md):
//
//	CP_SCAN_IMAGE (o verificador, por digest; vazio desliga), CP_SCAN_VOLUME (onde
//	fica a base de falhas), CP_SCAN_DB_REPOSITORY e CP_SCAN_JAVA_DB_REPOSITORY (de
//	onde ela é baixada; a primeira em off não baixa nada), CP_SCAN_NETWORK e
//	CP_SCAN_PROXY (a saída de quem a baixa) e CP_SCAN_CA_DIR (pasta com as CAs a mais
//	em que ele confia, em arquivos .crt)
//
// Conversa pelo chat (ver docs/operations/conversa-pelo-chat.md), só para testes:
//
//	CP_SLACK_URL e CP_GOOGLE_CHAT_URL (um substituto do serviço; vazio, o de verdade)
//
// Webhooks de saída (ver docs/development/webhooks.md), os dois opcionais:
//
//	CP_WEBHOOK_ALLOWED_CIDRS (faixas da rede interna que os webhooks alcançam,
//	separadas por vírgula) e CP_WEBHOOK_PROXY (proxy de saída das entregas)
//	CP_MCP_ALLOWED_CIDRS e CP_MCP_PROXY (o mesmo, para os servidores MCP do cadastro)
//	CP_MCP_CLIENT_METADATA (true se os servidores de login da internet alcançam CP_PUBLIC_URL)
//
// Reserva (ver docs/operations/alta-disponibilidade.md), só no Kubernetes:
//
//	CP_STANDBY (true espera a vez e só então atende), CP_STANDBY_TTL (o prazo da vez
//	sem renovação, 15s), POD_NAME e POD_NAMESPACE (este pod, para levar o tráfego a ele)
//
// Observação da plataforma (ver docs/operations/observabilidade.md):
//
//	LOG_FORMAT (text|json), LOG_LEVEL (debug|info|warn|error),
//	CP_METRICS_ADDR (métricas em outra porta; vazio desliga) e METRICS_TOKEN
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
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"remote-agents/internal/agenttoken"
	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/access"
	"remote-agents/internal/controlplane/api"
	"remote-agents/internal/controlplane/auth"
	"remote-agents/internal/controlplane/automation"
	"remote-agents/internal/controlplane/blueprints"
	conversation "remote-agents/internal/controlplane/chat"
	"remote-agents/internal/controlplane/connections"
	"remote-agents/internal/controlplane/editor"
	"remote-agents/internal/controlplane/github"
	"remote-agents/internal/controlplane/gitlab"
	"remote-agents/internal/controlplane/googlechat"
	"remote-agents/internal/controlplane/health"
	"remote-agents/internal/controlplane/images"
	"remote-agents/internal/controlplane/mcpservers"
	"remote-agents/internal/controlplane/memory"
	"remote-agents/internal/controlplane/network"
	"remote-agents/internal/controlplane/notify"
	"remote-agents/internal/controlplane/preview"
	"remote-agents/internal/controlplane/profiles"
	"remote-agents/internal/controlplane/provider"
	"remote-agents/internal/controlplane/recordings"
	"remote-agents/internal/controlplane/relayclient"
	"remote-agents/internal/controlplane/scim"
	"remote-agents/internal/controlplane/scm"
	"remote-agents/internal/controlplane/secrets"
	"remote-agents/internal/controlplane/sharing"
	"remote-agents/internal/controlplane/slack"
	"remote-agents/internal/controlplane/splits"
	"remote-agents/internal/controlplane/teams"
	"remote-agents/internal/controlplane/telemetry"
	"remote-agents/internal/controlplane/themes"
	"remote-agents/internal/controlplane/tokens"
	"remote-agents/internal/controlplane/variables"
	"remote-agents/internal/controlplane/webeditor"
	"remote-agents/internal/controlplane/webhooks"
	"remote-agents/internal/logging"
	"remote-agents/internal/metrics"
)

// version é definido no build via -ldflags "-X main.version=...".
var version = "dev"

func main() {
	log, err := logging.New(os.Stderr, os.Getenv)
	slog.SetDefault(log)
	if err == nil && len(os.Args) > 1 {
		err = command(log, os.Args[1:])
	} else if err == nil {
		err = run(log)
	}
	if err != nil {
		log.Error("control plane encerrado com erro", "erro", err)
		os.Exit(1)
	}
}

func run(log *slog.Logger) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	catalog, err := blueprints.LoadCatalog(env("CP_BLUEPRINTS_DIR", "deploy/blueprints"))
	if err != nil {
		return err
	}
	reg := metrics.New("controlplane", version)
	// Antes do resto: as métricas também mostram a reserva e uma partida que não termina.
	if _, err := reg.Start(ctx, os.Getenv("CP_METRICS_ADDR"), os.Getenv(metrics.TokenEnv), log); err != nil {
		return err
	}
	turn, err := waitTurn(ctx, log, reg)
	if err != nil {
		if ctx.Err() != nil {
			return nil // parou enquanto esperava a vez
		}
		return err
	}
	defer turn.leave() // depois de fechar o banco
	store, err := turn.open(ctx, must("CP_DATABASE_URL"))
	if err != nil {
		return err
	}
	defer store.Close()
	defer turn.cut()
	publicURL := env("CP_PUBLIC_URL", "http://localhost:5173")
	hookURL := env("CP_HOOK_BASE_URL", publicURL)
	store.PublicURL = publicURL
	if os.Getenv("CP_AUTH_MODE") == "oidc" {
		store.SSOIssuer = os.Getenv("CP_OIDC_ISSUER_URL")
	}
	measures := telemetry.New(reg)

	relayCA, err := readOptional(os.Getenv("CP_RELAY_CA_FILE"))
	if err != nil {
		return fmt.Errorf("lendo a CA do Relay: %w", err)
	}
	relayAPI := env("CP_RELAY_URL", "http://relay:8080")
	relay, err := relayclient.New(relayAPI, must("RELAY_API_TOKEN"), relayCA)
	if err != nil {
		return err
	}
	relayAccess, relayChecks := turn.followRelay(ctx, relay, relayAPI)
	checks := []health.Check{
		{Name: telemetry.Database, Required: true, Probe: store.Ping},
		{Name: telemetry.Relay, Probe: func(ctx context.Context) error { _, err := relay.List(ctx); return err }},
	}
	sources := telemetry.Sources{Stats: store}
	kv := secretsKV(ctx, log, measures)
	if vault, ok := kv.(*secrets.Vault); ok {
		// Um caminho que não existe: basta o cofre responder que não há nada nele.
		checks = append(checks, health.Check{Name: telemetry.Vault, Probe: func(ctx context.Context) error { _, err := vault.Read(ctx, "health"); return err }})
		sources.TokenTTL = vault.TokenTTL
	}
	sources.Health = health.New(log, slices.Concat(checks, turn.checks(), relayChecks)...)
	sources.Health.Role = turn.role()
	measures.Collect(sources, log)
	userSecrets := secrets.NewStore(measures.KV(kv))
	limits, err := readLimits()
	if err != nil {
		return err
	}
	prov, err := computeProvider()
	if err != nil {
		return err
	}
	relayURL, _ := url.Parse(env("CP_AGENT_RELAY_URL", "ws://relay:8080"))
	if _, local := prov.(*provider.Docker); !local {
		if err := requireRelayTLS(relayURL.String(), relayAPI); err != nil {
			return err
		}
	}
	runner, _ := prov.(provider.WebEditorRunner)
	prov = measures.Provider(prov) // depois de saber o tipo dele
	agentImages, err := cp.ParseAgentImages(os.Getenv("CP_AGENT_IMAGES"))
	if err != nil {
		return err
	}
	keys := agenttoken.Keys{Current: []byte(must("AGENT_KEY")), Previous: []byte(os.Getenv("AGENT_KEY_PREVIOUS"))}
	if err := keys.Check(); err != nil {
		return fmt.Errorf("AGENT_KEY e AGENT_KEY_PREVIOUS: %w", err)
	}
	tokenTTL, bootTTL, err := tokenTTLs()
	if err != nil {
		return err
	}
	repeats, err := repeatLimit()
	if err != nil {
		return err
	}
	rotations, references := scm.NewRotations(), scm.NewReferences()
	codeClient := func(provider string) *http.Client {
		client := measures.HTTPClient(provider)
		client.Transport = rotations.Transport(client.Transport)
		return client
	}
	hub := github.NewWithHTTP(codeClient(scm.GitHub))
	cfg := cp.Config{
		// O primeiro vale quando não se sabe de qual servidor é um repositório.
		SCM: scm.Registry{
			gitlab.Provider(env("CP_GITLAB_URL", gitlab.PublicURL), gitlab.NewWithHTTP(codeClient(scm.GitLab))),
			github.WithInstallations(github.Provider(env("CP_GITHUB_URL", github.PublicURL), hub), hub, references),
		},
		AgentKeys:      keys,
		AgentTokenTTL:  tokenTTL,
		BootTokenTTL:   bootTTL,
		RepeatLimit:    repeats,
		AgentRelayURL:  relayURL.String(),
		RelayCA:        relayCA,
		RelayHost:      relayURL.Hostname(),
		Preview:        os.Getenv("CP_PREVIEW_DOMAIN") != "",
		EgressProxy:    os.Getenv("CP_EGRESS_PROXY"),
		Network:        env("CP_SANDBOX_NETWORK", "remote-agents-sandboxes"),
		SandboxImage:   env("CP_SANDBOX_IMAGE", "remote-agents/sandbox:dev"),
		AgentImages:    agentImages,
		BrowserImage:   os.Getenv("CP_BROWSER_IMAGE"),
		WebEditorImage: os.Getenv("CP_WEB_EDITOR_IMAGE"),
		OrgContext:     catalog.OrgContext,
		MaxPerUser:     limits.maxPerUser,
		IdleTimeout:    limits.idleTimeout,
		AuditMinDays:   limits.auditMinDays,
		LostAfter:      limits.lostAfter,
	}
	library := blueprints.NewLibrary(store, catalog.Blueprints, log)
	svc := cp.NewService(cfg, store, prov, relay, userSecrets, library, log)
	accounts := connections.New(store, userSecrets, cfg.SCM, svc, log)
	accounts.UseOAuth(connections.OAuthDeps{
		Callback: strings.TrimRight(publicURL, "/") + api.ConnectionReturnPath, Rotations: rotations, Notify: svc.Notify, Now: time.Now,
	})
	accounts.UseReferences(references)
	svc.UseConnectionTokens(accounts)
	svc.UseMeter(measures)
	svc.UseEnv(relay) // variável salva chega às sandboxes ligadas
	svc.UseWorkspace(relay)
	svc.UseBrowser(relay)
	svc.UseAgentAccess(relayAccess)
	imageService := images.New(images.Deps{
		Store: store, Library: library, Policies: svc, Keys: signingKeys(kv, userSecrets, log), Provider: prov, Audit: svc, Notify: svc.Notify,
		Meter: measures, Log: log, SandboxImage: cfg.SandboxImage, AgentImages: cfg.PlatformImages(),
	})
	svc.UseImages(imageService)
	networks := networkService(store, svc, library, prov, cfg, measures, log)
	shares := sharing.New(store, svc, relay, relay, relay, log)
	recorder := recordings.New(recordings.Deps{
		Store: store, Platform: svc, Live: relay, Tell: shares.TellRecording, Keys: recordingKeys(kv, userSecrets, log), MaxBytes: limits.recordingBytes, Log: log, Now: time.Now,
		Open: func(ctx context.Context, sandboxID, session string) (recordings.Screen, error) {
			return relay.Watch(ctx, sandboxID, session)
		},
	})
	recheckSessions := wireRecordings(svc, shares, recorder)
	if cfg.Preview {
		shares.UsePreview()
	}
	blueprints := blueprints.New(cfg, library, store, prov, svc, userSecrets, log)
	blueprints.UseMeter(measures)
	sessions := access.NewSessions(store, svc, log)
	webEditors := webeditor.New(webeditor.Deps{
		Platform: svc, Runner: runner, Relay: editorRelay{relay, relayAccess}, Keys: cfg.AgentKeys, Login: sessions.Check, Log: log, Now: time.Now, After: time.After,
	})
	svc.UseWebEditors(webEditors)
	sweepWebEditors(ctx, webEditors, log)
	// O uso primeiro: ele precisa ver as sandboxes como a queda as deixou.
	if err := errors.Join(svc.StartUsage(ctx), blueprints.Reconcile(ctx), svc.Reconcile(ctx), shares.Reconcile(ctx)); err != nil {
		log.Warn("reconciliação inicial falhou", "erro", err)
	}

	go shares.Run(ctx)
	go webEditors.Run(ctx)
	go recorder.Run(ctx)
	go imageService.Watch(ctx, time.Minute)
	go imageService.WatchScans(ctx, time.Minute)
	go imageService.WatchCleanup(ctx, time.Minute)
	go blueprints.Watch(ctx, time.Minute)
	go svc.WatchIdle(ctx, limits.idleCheck)
	go svc.WatchReclaim(ctx, time.Minute)
	go svc.WatchLost(ctx, limits.lostAfter/4)
	go svc.WatchUsage(ctx, time.Minute)
	go svc.WatchRetention(ctx, 10*time.Minute)

	sender, mcpClient, err := outboundClients(turn)
	if err != nil {
		return err
	}
	hooks := webhooks.New(store, userSecrets, svc, sender, measures, log)
	go hooks.Watch(ctx, 2*time.Second)

	chat := notify.New(userSecrets)
	svc.UseNotifier(chat, publicURL)
	go svc.WatchAlerts(ctx, 15*time.Second)
	conversations := conversation.New(conversation.Deps{
		Store: store, Vault: userSecrets, Platform: svc, Live: relay, Typist: relay, Replies: relay, HookURL: hookURL, PublicURL: publicURL, Log: log, Now: time.Now,
		Providers: []conversation.Provider{
			slack.New(os.Getenv("CP_SLACK_URL"), conversation.NewClient(nil)),
			googlechat.New(googlechat.At(os.Getenv("CP_GOOGLE_CHAT_URL")), conversation.NewClient(nil)),
		},
	})
	go conversations.Watch(ctx, 5*time.Second)
	go svc.WatchBudgets(ctx, 5*time.Minute)
	go networks.Watch(ctx, time.Minute)
	authn, err := authenticator(ctx, log, publicURL)
	if err != nil {
		return err
	}
	logins := access.New(svc, store, userSecrets)
	logins.Notify = svc.Notify
	directory := scim.New(store, svc, log)
	directory.Meter = measures
	editors := editor.New(svc, relay, sessions.Check, log)
	recheck := func(ctx context.Context) { editors.Recheck(); webEditors.Recheck(); recheckSessions(ctx) }
	previews := wireLogins(sessions, logins, directory, svc, recheck, relay, preview.Config{
		Domain:   os.Getenv("CP_PREVIEW_DOMAIN"),
		Secure:   os.Getenv("CP_SECURE_COOKIES") == "true",
		Keys:     cfg.AgentKeys,
		Platform: publicURL,
	})
	webEditors.Changed = previews.Recheck
	previews.UseEditors(func(ctx context.Context, v preview.Visitor, id string) error {
		return webEditors.Check(ctx, v.User, v.Login, id)
	})
	go sessions.Sweep(ctx, time.Minute)
	if authn == nil {
		logins.LocalRequired = true
		if err := logins.EnsureAdmin(ctx, must("CP_ADMIN_EMAIL"), must("ADMIN_PASSWORD")); err != nil {
			return fmt.Errorf("criando a conta do administrador: %w", err)
		}
	}
	importAccounts(ctx, accounts, log)
	vars := variables.New(store, userSecrets, svc)
	servers := mcpservers.New(store, userSecrets, svc, networks, mcpClient, log)
	servers.UseLogins(mcpLogins(publicURL, os.Getenv("CP_MCP_CLIENT_METADATA") == "true"))
	go servers.WatchLogins(ctx, time.Minute)
	people := teams.New(store, svc, accounts, vars, servers)
	people.WouldBlock = imageService.WouldBlock
	profiles := profiles.New(store, svc, library, relay, log)
	profiles.MCP = servers
	automation := automation.New(automation.Deps{
		Keys: cfg.AgentKeys, Sandboxes: svc, Blueprints: library, Store: measures.AutomationStore(store), Sessions: relay, Typist: relay, Accounts: svc.Accounts(),
		SCM: cfg.SCM, Log: log, PublicURL: publicURL, Profiles: profiles, Playbooks: profiles,
	})
	recheckShares(sessions, recheck, shares, people, automation)
	groups := access.NewGroups(store, svc, people)
	directory.Follow, groups.KeptAdmin, groups.Behind = groups.Sync, directory.KeptAdmin, directory.Behind
	go directory.Watch(ctx, 10*time.Minute)
	if err := automation.AdoptKeys(ctx); err != nil {
		return fmt.Errorf("registrando a chave nova nos webhooks: %w", err)
	}
	if err := automation.Reconcile(ctx); err != nil {
		log.Warn("reconciliação das tarefas falhou", "erro", err)
	}
	go automation.Watch(ctx, 20*time.Second)
	divided := splits.New(splits.Deps{Store: store, Sandboxes: svc, Blueprints: library, Sessions: relay, Meter: measures, Log: log, Now: time.Now, SessionLink: sessionLink(publicURL)})
	go divided.Watch(ctx, 5*time.Second)
	apiTokens := tokens.New(store, svc, log)
	apiTokens.LocalEnabled = logins.LocalEnabled
	srv := api.New(api.Config{
		Observe:        reg.HTTP(),
		PublicURL:      publicURL,
		GitTransport:   rotations.Transport(http.DefaultTransport),
		AllowedOrigins: split(os.Getenv("CP_ALLOWED_ORIGINS")),
		SecureCookies:  os.Getenv("CP_SECURE_COOKIES") == "true",
		Preview:        previews,
	}, api.Services{Sandboxes: svc, Blueprints: blueprints, Memories: memory.New(store, svc), Profiles: profiles, Sessions: sessions, Groups: groups, Directory: directory, Themes: themes.New(store, svc, log), Teams: people, Sharing: shares, Recordings: recorder, Editor: editors, WebEditor: webEditors, Splits: divided, Tokens: apiTokens, Webhooks: hooks}, authn, relay, log,
		api.HealthRoutes{Checker: sources.Health},
		&api.Integrations{Secrets: userSecrets, Connections: accounts},
		&api.VariableRoutes{Variables: vars},
		&api.MCPServerRoutes{Servers: servers, Token: must("RELAY_API_TOKEN")},
		&api.NotificationRoutes{Secrets: userSecrets, Chat: chat},
		api.Themes{},
		&api.LoginRoutes{Logins: logins, Secret: userSecrets.LoginSecret},
		api.AgentTools{Token: must("RELAY_API_TOKEN")},
		&api.NetworkRoutes{Network: networks, Token: must("RELAY_API_TOKEN")},
		&api.ImageRoutes{Images: imageService},
		&api.AutomationRoutes{Automation: automation, HookBaseURL: hookURL},
		&api.ChatRoutes{Chat: conversations},
	)

	httpSrv, errc := serve(ctx, log, turn, srv.Handler())
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	turn.retire()
	drain, wait := turn.drain()
	shutDown(log, httpSrv, drain, wait, together(accounts.Close, servers.Close),
		stops(editors, webEditors.Close,
			conversations.Wait, // antes das tarefas: responde a quem já mandou uma mensagem
			recorder.Wait,
			automation.Wait, // antes do serviço: as tarefas abrem trabalho nele
			hooks.Wait, svc.Wait)...)
	return nil
}

// stops é o que se espera ao parar. Os editores vêm antes: quem está num deles lê o motivo, e a
// auditoria registra o fim enquanto o resto ainda atende.
func stops(editors *editor.Service, waits ...func()) []func() {
	return append([]func(){editors.Close}, waits...)
}

// editorRelay junta o que o editor no navegador usa do Relay: a porta e o corte do acesso.
type editorRelay struct {
	preview.Dialer
	cp.AgentAccess
}

// sweepWebEditors apaga, na partida, os editores que sobraram da vez anterior: ninguém mais
// responde por eles, e eles prenderiam os volumes das sandboxes.
func sweepWebEditors(ctx context.Context, editors *webeditor.Service, log *slog.Logger) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	if err := editors.Sweep(ctx); err != nil {
		log.Warn("os editores de antes do reinício não foram todos apagados; a rotina tenta de novo", "erro", err)
	}
}

// serve começa a atender: na porta que a reserva já tinha aberto, ou numa nova.
func serve(ctx context.Context, log *slog.Logger, turn *turn, handler http.Handler) (*http.Server, <-chan error) {
	if turn != nil {
		return turn.attend(ctx, handler)
	}
	srv := &http.Server{Addr: env("CP_ADDR", ":8090"), Handler: handler, ReadHeaderTimeout: 10 * time.Second, ErrorLog: logging.ServerErrors(log)}
	errc := make(chan error, 1)
	go func() {
		log.Info("control plane ouvindo", "endereco", srv.Addr)
		errc <- srv.ListenAndServe()
	}()
	return srv, errc
}

// sessionLink monta o link de uma sandbox para os MRs.
func sessionLink(publicURL string) func(sandboxID string) string {
	return func(sandboxID string) string { return automation.SessionLink(publicURL, sandboxID) }
}

// mcpLogins são os endereços fixos dos logins nos servidores MCP. O documento que descreve a
// plataforma só é usado se quem instala disse que a internet o alcança.
func mcpLogins(publicURL string, reachable bool) mcpservers.LoginDeps {
	base := strings.TrimRight(publicURL, "/")
	return mcpservers.LoginDeps{Callback: base + api.MCPReturnPath, Documents: reachable && strings.HasPrefix(base, "https://"), Now: time.Now}
}

// together roda tudo ao mesmo tempo e espera o último.
func together(all ...func()) func() {
	return func() {
		var wg sync.WaitGroup
		for _, one := range all {
			wg.Go(one)
		}
		wg.Wait()
	}
}

// A soma cabe no prazo de parada do compose (stop_grace_period) e do chart
// (terminationGracePeriodSeconds), que é de 3 minutos: até 15 s para os pedidos, 30 s
// para as tarefas e, antes e depois delas, 1 minuto para as contas (connections.Close) e, junto,
// 50 s para os logins dos servidores MCP (mcpservers.Close).
const (
	drainLimit = 15 * time.Second
	waitLimit  = 30 * time.Second
)

// shutDown para de atender e termina o que está em andamento. Um clone longo não
// segura a parada: o que não acabou em drain é cortado. saveAccounts vem antes do
// que pode demorar, porque o acesso renovado e não gravado não se recupera, e de
// novo no fim, para o que o trabalho em andamento renovou.
func shutDown(log *slog.Logger, srv *http.Server, drain, limit time.Duration, saveAccounts func(), waits ...func()) {
	ctx, cancel := context.WithTimeout(context.Background(), drain)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Warn("pedidos cortados ao parar", "erro", err)
		_ = srv.Close()
	}
	saveAccounts()
	done := make(chan struct{})
	go func() {
		defer close(done)
		for _, wait := range waits {
			wait()
		}
	}()
	select {
	case <-done:
	case <-time.After(limit):
		log.Warn("a plataforma parou com trabalho em andamento")
	}
	saveAccounts()
}

// importAccounts traz as contas de código do formato antigo antes de a
// plataforma atender. Se o cofre não responder, ela sobe assim mesmo e tenta de
// novo em segundo plano.
func importAccounts(ctx context.Context, accounts *connections.Service, log *slog.Logger) {
	first, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := accounts.Import(first); err != nil {
		log.Warn("as contas de código antigas não foram importadas; vou tentar de novo em segundo plano", "erro", err)
		go accounts.KeepImporting(ctx, 30*time.Second)
	}
}

// requireRelayTLS recusa endereços do Relay que exporiam tokens e terminais na rede.
func requireRelayTLS(agentURL, apiURL string) error {
	if !strings.HasPrefix(agentURL, "wss://") || !strings.HasPrefix(apiURL, "https://") {
		return errors.New("fora do ambiente local, CP_AGENT_RELAY_URL precisa ser wss:// e CP_RELAY_URL https://")
	}
	return nil
}

// platformLimits são os limites e ritmos da instalação.
type platformLimits struct {
	maxPerUser, auditMinDays          int
	idleTimeout, idleCheck, lostAfter time.Duration
	// recordingBytes é quanto as gravações de todos podem ocupar; 0 não limita.
	recordingBytes int64
}

func readLimits() (platformLimits, error) {
	var out platformLimits
	var err error
	out.maxPerUser, err = strconv.Atoi(env("CP_MAX_SANDBOXES_PER_USER", "5"))
	if err != nil || out.maxPerUser < 1 {
		return out, fmt.Errorf("CP_MAX_SANDBOXES_PER_USER precisa ser um número maior que zero")
	}
	out.auditMinDays, err = strconv.Atoi(env("CP_AUDIT_MIN_DAYS", strconv.Itoa(cp.DefaultAuditMinDays)))
	if err != nil || out.auditMinDays < 1 {
		return out, fmt.Errorf("CP_AUDIT_MIN_DAYS precisa ser um número de dias maior que zero")
	}
	recordingMB, err := strconv.ParseInt(env("CP_RECORDINGS_MAX_MB", "10240"), 10, 32)
	if err != nil || recordingMB < 0 {
		return out, fmt.Errorf("CP_RECORDINGS_MAX_MB precisa ser um tamanho em MB, ou 0 para não limitar")
	}
	out.recordingBytes = recordingMB << 20
	out.idleTimeout, err = time.ParseDuration(env("CP_IDLE_TIMEOUT", "0"))
	if err != nil || out.idleTimeout < 0 {
		return out, fmt.Errorf("CP_IDLE_TIMEOUT precisa ser uma duração (ex.: 4h) ou 0 para desligar")
	}
	out.idleCheck, err = interval("CP_IDLE_CHECK_INTERVAL", time.Minute)
	if err != nil {
		return out, err
	}
	out.lostAfter, err = interval("CP_LOST_AFTER", cp.DefaultLostAfter)
	if err != nil {
		return out, err
	}
	return out, nil
}

// tokenTTLs lê a validade dos tokens das sandboxes: a do que se renova e a do que
// vai no ambiente do container, para as imagens que não renovam (0 não o emite).
func tokenTTLs() (access, boot time.Duration, err error) {
	access, err = time.ParseDuration(env("CP_AGENT_TOKEN_TTL", "1h"))
	if err != nil || access < time.Minute || access > agenttoken.MaxAccessTTL {
		return 0, 0, errors.New("CP_AGENT_TOKEN_TTL precisa ser uma duração de 1m a 24h")
	}
	boot, err = time.ParseDuration(env("CP_AGENT_BOOT_TOKEN_TTL", cp.DefaultBootTokenTTL.String()))
	if err != nil || boot < 0 || boot > cp.DefaultBootTokenTTL {
		return 0, 0, errors.New("CP_AGENT_BOOT_TOKEN_TTL precisa ser uma duração de até 720h, ou 0 para desligar")
	}
	if boot == 0 {
		boot = -1
	}
	return access, boot, nil
}

// repeatLimit lê depois de quantas renovações seguidas com a mesma credencial a
// plataforma avisa. Não há como desligar o aviso.
func repeatLimit() (int, error) {
	n, err := strconv.Atoi(env("CP_AGENT_REPEAT_LIMIT", strconv.Itoa(cp.DefaultRepeatLimit)))
	if err != nil || n < 1 || n > 100 {
		return 0, errors.New("CP_AGENT_REPEAT_LIMIT precisa ser um número de 1 a 100")
	}
	return n, nil
}

// readOptional lê o arquivo, ou devolve vazio se nenhum foi informado.
func readOptional(path string) (string, error) {
	if path == "" {
		return "", nil
	}
	data, err := os.ReadFile(path)
	return string(data), err
}

// instancePattern é o formato de CP_INSTANCE_ID, que vira o valor de um rótulo.
var instancePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)

// computeProvider escolhe onde as sandboxes rodam: "docker" (só local) ou "kubernetes".
func computeProvider() (provider.Provider, error) {
	switch name := env("CP_PROVIDER", "docker"); name {
	case "docker":
		docker := provider.NewDockerSocket(env("CP_DOCKER_SOCKET", "/var/run/docker.sock"))
		docker.Instance = os.Getenv("CP_INSTANCE_ID")
		if docker.Instance != "" && !instancePattern.MatchString(docker.Instance) {
			return nil, fmt.Errorf("CP_INSTANCE_ID aceita letras minúsculas, números e hífens (até 63), veio %q", docker.Instance)
		}
		var err error
		docker.Scan, err = scanConfig(docker.Instance)
		return docker, err
	case "kubernetes":
		scan, err := scanConfig("")
		if err != nil {
			return nil, err
		}
		hosts := []string{}
		for _, raw := range []string{os.Getenv("CP_AGENT_RELAY_URL"), os.Getenv("CP_EGRESS_PROXY")} {
			if u, err := url.Parse(raw); err == nil && u.Hostname() != "" {
				hosts = append(hosts, u.Hostname())
			}
		}
		return provider.NewKubernetesInCluster(provider.KubernetesConfig{
			Hosts:           hosts,
			URL:             os.Getenv("CP_KUBE_URL"),
			Namespace:       env("CP_KUBE_NAMESPACE", "ra-exec"),
			RuntimeClass:    os.Getenv("CP_KUBE_RUNTIME_CLASS"),
			StorageClass:    os.Getenv("CP_KUBE_STORAGE_CLASS"),
			SnapshotClass:   os.Getenv("CP_KUBE_SNAPSHOT_CLASS"),
			WorkspaceSize:   os.Getenv("CP_KUBE_WORKSPACE_SIZE"),
			HomeSize:        os.Getenv("CP_KUBE_HOME_SIZE"),
			LoginAccessMode: os.Getenv("CP_KUBE_LOGIN_ACCESS_MODE"),
			DockerImage:     os.Getenv("CP_KUBE_DOCKER_IMAGE"),
			DockerSize:      os.Getenv("CP_KUBE_DOCKER_SIZE"),
			Registry:        os.Getenv("CP_KUBE_REGISTRY"),
			RegistryIP:      os.Getenv("CP_KUBE_REGISTRY_IP"),
			// Só com a permissão do chart (registry.compact.enabled).
			RegistryNamespace: os.Getenv("CP_KUBE_REGISTRY_NAMESPACE"),
			ImagePullSecret:   os.Getenv("CP_KUBE_IMAGE_PULL_SECRET"),
			Scan:              scan,
		})
	default:
		return nil, fmt.Errorf("CP_PROVIDER precisa ser \"docker\" ou \"kubernetes\", veio %q", name)
	}
}

// digestPattern é o fim de uma imagem fixada pelo conteúdo.
var digestPattern = regexp.MustCompile(`@sha256:[0-9a-f]{64}$`)

// scanConfig diz como as imagens são verificadas. Cada instância tem a própria base:
// quem a baixa escreve no volume.
func scanConfig(instance string) (provider.ScanConfig, error) {
	volume := "ra-vulndb"
	if instance != "" {
		volume += "-" + instance
	}
	scan := provider.ScanConfig{
		Image:            os.Getenv("CP_SCAN_IMAGE"),
		Volume:           env("CP_SCAN_VOLUME", volume),
		DBRepository:     env("CP_SCAN_DB_REPOSITORY", "ghcr.io/aquasecurity/trivy-db:2"),
		JavaDBRepository: env("CP_SCAN_JAVA_DB_REPOSITORY", "ghcr.io/aquasecurity/trivy-java-db:1"),
		Network:          os.Getenv("CP_SCAN_NETWORK"),
		Proxy:            os.Getenv("CP_SCAN_PROXY"),
	}
	if scan.Image != "" && !digestPattern.MatchString(scan.Image) {
		return scan, fmt.Errorf("CP_SCAN_IMAGE precisa terminar em @sha256: e o digest, veio %q", scan.Image)
	}
	if scan.DBRepository == "off" {
		scan.DBRepository, scan.JavaDBRepository = "", ""
	}
	if dir := os.Getenv("CP_SCAN_CA_DIR"); dir != "" {
		files, err := filepath.Glob(filepath.Join(dir, "*.crt"))
		if err != nil {
			return scan, fmt.Errorf("CP_SCAN_CA_DIR: %w", err)
		}
		for _, file := range files {
			pem, err := os.ReadFile(file)
			if err != nil {
				return scan, fmt.Errorf("CP_SCAN_CA_DIR: %w", err)
			}
			scan.CA += strings.TrimSpace(string(pem)) + "\n"
		}
	}
	return scan, nil
}

// signingKeys é onde fica a chave que assina as imagens. Sem cofre ela sumiria a
// cada partida, e nenhuma imagem de antes conferiria: não se assina.
func signingKeys(kv secrets.KV, store *secrets.Store, log *slog.Logger) images.KeyStore {
	if _, volatile := kv.(*secrets.Memory); volatile {
		log.Warn("sem cofre, as imagens dos blueprints não são assinadas; só o digest é conferido")
		return nil
	}
	return store
}

// recordingKeys é onde fica a chave das gravações. Sem cofre ela sumiria a cada partida, e
// nenhuma gravação de antes abriria: não se grava.
func recordingKeys(kv secrets.KV, store *secrets.Store, log *slog.Logger) recordings.KeyStore {
	if _, volatile := kv.(*secrets.Memory); volatile {
		log.Warn("sem cofre, as sessões não podem ser gravadas")
		return nil
	}
	return store
}

// secretsKV usa o OpenBao quando configurado; sem ele, guarda em memória
// (só para desenvolvimento: os segredos somem ao reiniciar).
func secretsKV(ctx context.Context, log *slog.Logger, measures *telemetry.Telemetry) secrets.KV {
	if addr := os.Getenv("CP_OPENBAO_URL"); addr != "" {
		vault := secrets.NewVault(addr, must("OPENBAO_TOKEN"))
		vault.WatchRenewals(measures.VaultRenewed)
		go vault.KeepRenewed(ctx, 24*time.Hour, func(err error) {
			log.Error("o token do cofre não foi renovado; ao expirar, os segredos ficam inacessíveis", "erro", err)
		})
		return vault
	}
	log.Warn("CP_OPENBAO_URL não definido: segredos em memória, apenas para desenvolvimento")
	return secrets.NewMemory()
}

// authenticator escolhe o login da instalação: "oidc" (SSO), "local" (contas da
// própria plataforma; devolve nil) ou "dev" (usuário fixo, só local).
// O modo precisa ser explícito: esquecer a variável nunca abre a plataforma.
func authenticator(ctx context.Context, log *slog.Logger, publicURL string) (auth.Authenticator, error) {
	const callback = "/api/auth/callback"
	switch mode := os.Getenv("CP_AUTH_MODE"); mode {
	case "dev":
		log.Warn("CP_AUTH_MODE=dev: qualquer pessoa entra como administrador; use apenas localmente")
		return auth.NewDev(callback), nil
	case "local":
		return nil, nil
	case "oidc":
		acr, err := cp.CleanFactorValues(split(os.Getenv("CP_OIDC_REQUIRE_ACR")))
		if err != nil {
			return nil, fmt.Errorf("CP_OIDC_REQUIRE_ACR: %w", err)
		}
		amr, err := cp.CleanFactorValues(split(os.Getenv("CP_OIDC_REQUIRE_AMR")))
		if err != nil {
			return nil, fmt.Errorf("CP_OIDC_REQUIRE_AMR: %w", err)
		}
		return waitOIDC(ctx, log, auth.OIDCConfig{
			IssuerURL:    must("CP_OIDC_ISSUER_URL"),
			DiscoveryURL: os.Getenv("CP_OIDC_DISCOVERY_URL"),
			ClientID:     env("CP_OIDC_CLIENT_ID", "remote-agents"),
			ClientSecret: must("OIDC_CLIENT_SECRET"),
			RedirectURL:  strings.TrimRight(publicURL, "/") + callback,
			AdminRole:    env("CP_OIDC_ADMIN_ROLE", "admin"),
			RequireACR:   acr,
			RequireAMR:   amr,
		})
	default:
		return nil, fmt.Errorf("CP_AUTH_MODE precisa ser \"oidc\", \"local\" ou \"dev\", veio %q", mode)
	}
}

// waitOIDC espera o provedor de identidade subir (o Keycloak leva alguns segundos).
func waitOIDC(ctx context.Context, log *slog.Logger, cfg auth.OIDCConfig) (auth.Authenticator, error) {
	const attempts, pause = 60, 3 * time.Second
	for i := 1; ; i++ {
		authn, err := auth.NewOIDC(ctx, cfg)
		if err == nil {
			return authn, nil
		}
		if i == attempts {
			return nil, err
		}
		log.Info("aguardando o provedor de identidade", "tentativa", i, "erro", err)
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(pause):
		}
	}
}

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// interval lê o ritmo de uma rotina. Menos de um segundo só gastaria o banco e o
// provider.
func interval(key string, def time.Duration) (time.Duration, error) {
	d, err := time.ParseDuration(env(key, def.String()))
	if err != nil || d < time.Second {
		return 0, fmt.Errorf("%s precisa ser uma duração de pelo menos 1s (ex.: %s)", key, def)
	}
	return d, nil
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

// networkService liga a rede das sandboxes: soma à allowlist os destinos dos agentes, sabe
// de quem é cada endereço e diz até onde vai cada blueprint.
func networkService(store cp.Store, svc *cp.Service, library *blueprints.Library, prov provider.Provider, cfg cp.Config, meter cp.Meter, log *slog.Logger) *network.Service {
	n := network.New(store, svc, log)
	n.Agents, n.Blueprints, n.AllBlueprints = svc.AgentHosts, library.UserBlueprint, library.All
	n.Notify, n.Meter = svc.Notify, meter
	for _, server := range cfg.SCM {
		n.GitHosts = append(n.GitHosts, network.GitHostsOf(server.BaseURL)...)
	}
	if finder, ok := prov.(provider.CallerFinder); ok {
		n.Identify(func(ctx context.Context) ([]provider.Endpoint, error) { return finder.Endpoints(ctx, cfg.Network) })
	}
	svc.UseNetwork(n)
	svc.UseEgressSync(n.WaitSync) // a instalação de um agente espera o proxy conhecer os destinos dela
	return n
}

// wireLogins faz o que fica aberto acabar com o login: os previews, que ela cria, e o que
// recheck confere: os editores, as sessões de outras pessoas e as gravações. Faz também quem perde o acesso perder as sandboxes.
func wireLogins(sessions *access.Sessions, logins *access.Service, directory *scim.Service, svc *cp.Service, recheck func(context.Context), relay preview.Dialer, cfg preview.Config) *preview.Proxy {
	cutOff := func(ctx context.Context, userID string) {
		recheck(ctx) // antes, para quem acompanhava saber o motivo certo
		svc.CutOffPerson(ctx, userID)
	}
	logins.CutOff, sessions.CutOff, directory.CutOff = cutOff, cutOff, cutOff
	logins.LoginsEnded, directory.LoginsEnded = sessions.Recheck, sessions.Recheck
	previews := preview.New(cfg, relay, func(ctx context.Context, v preview.Visitor, sandboxID string) error {
		if err := sessions.Check(ctx, v.User, v.Login); err != nil {
			return err
		}
		return svc.CheckPreview(ctx, v.User, sandboxID)
	})
	sessions.Ended = func(ctx context.Context) { previews.Recheck(); recheck(ctx) }
	return previews
}

// wireRecordings liga o gravador: quem está ou entra na sessão é avisado, o valor entregue a uma
// sandbox é conhecido antes de aparecer na tela, e a sessão que acaba leva a gravação. Devolve
// como conferir, na hora, os convites e as gravações.
func wireRecordings(svc *cp.Service, shares *sharing.Service, recorder *recordings.Service) (recheck func(context.Context)) {
	shares.UseRecordings(recorder.Active)
	svc.UseRecordings(recorder.Learn)
	svc.UseSharing(func(ctx context.Context, sandboxID, session string) error {
		return errors.Join(recorder.EndSession(ctx, sandboxID, session), shares.EndSession(ctx, sandboxID, session))
	})
	return func(ctx context.Context) { shares.Recheck(ctx); recorder.Recheck(ctx) }
}

// recheckShares faz quem muda pessoas, times e regras, ou leva sandboxes para outro time,
// conferir na hora o que recheck cobre: os editores, o que as sessões mostram a outras pessoas e
// o que se grava. As regras valem também para os logins, que avisam as sessões e os previews.
func recheckShares(sessions *access.Sessions, recheck func(context.Context), shares *sharing.Service, people *teams.Service, auto *automation.Service) {
	people.AccessChanged, people.Leaving = sessions.Recheck, shares.Leaving
	auto.TeamChanged = recheck
}
