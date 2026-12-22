// Comando agentd: daemon da sandbox que conecta ao Relay, gerencia as sessões
// (tmux), abre terminais e recebe anexos.
//
// Variáveis de ambiente:
//
//	AGENTD_RELAY_URL        URL do relay (ex.: ws://relay:8080) — obrigatório
//	AGENTD_RELAY_CA         CA do relay em PEM (padrão: CAs do sistema)
//	AGENTD_TOKEN            segredo compartilhado com o relay — obrigatório
//	AGENTD_SANDBOX_ID       id da sandbox (padrão: hostname em minúsculas)
//	AGENTD_WORKDIR          diretório inicial das sessões (padrão: diretório atual)
//	AGENTD_SESSION_INIT     comando digitado ao criar uma sessão (ex.: "claude", "opencode")
//	AGENTD_TMUX_SOCKET      nome do socket tmux (padrão: "remote-agents")
//	AGENTD_ATTACHMENTS_DIR  pasta dos anexos (padrão: ~/.remote-agents/anexos)
//	AGENTD_CONTEXT          instruções da empresa (vão para /etc/claude-code/CLAUDE.md)
//	AGENTD_CONTEXT_ORG      o começo de AGENTD_CONTEXT que é da empresa; os perfis entram depois dele
//	AGENTD_MOVED_CONTINUE   "true": depois de uma troca, o agentd continua a conversa mais recente
//	AGENTD_RESOURCES        recursos da sandbox, em JSON, comparados com o devcontainer.json do repositório
//	AGENTD_SETUP            script do blueprint, executado a cada início (opcional)
//	AGENTD_REPO_URL         repositório a clonar no workspace (opcional)
//	AGENTD_REPO_BRANCH      branch do clone (opcional)
//	AGENTD_GIT_NAME/EMAIL   identidade dos commits
//	AGENTD_GIT_HOST         servidor cujo git passa pela plataforma, que tem a credencial
//	LOG_FORMAT, LOG_LEVEL   registros: text (padrão) ou json; debug, info (padrão), warn ou error
//	AGENTD_SAVE_WIP         "true" envia o trabalho não commitado ao repositório ao parar
//
// "agentd hook <arquivo>" é chamado pelos hooks do Claude Code, para avisar a
// plataforma de que uma sessão precisa da pessoa.
package main

import (
	"context"
	"log/slog"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"remote-agents/internal/adapter"
	"remote-agents/internal/agentd"
	"remote-agents/internal/claudecode"
	"remote-agents/internal/logging"
)

// version é definido no build via -ldflags "-X main.version=...".
var version = "dev"

func main() {
	if len(os.Args) == 3 && os.Args[1] == "hook" {
		// Um aviso perdido não pode atrapalhar o agente: nada de erro para ele.
		_ = agentd.RunHook(os.Args[2], os.Stdin)
		return
	}
	log, err := logging.New(os.Stderr, os.Getenv)
	slog.SetDefault(log)
	if err != nil {
		// A sandbox não deixa de subir por causa dos registros.
		log.Warn("configuração dos registros ignorada", "erro", err)
	}
	if err := run(log); err != nil {
		log.Error("agentd encerrado com erro", "erro", err)
		os.Exit(1)
	}
}

func run(log *slog.Logger) error {
	sandboxID, err := sandboxID()
	if err != nil {
		return err
	}
	attachments, err := attachmentsDir()
	if err != nil {
		return err
	}
	workdir := os.Getenv("AGENTD_WORKDIR")

	sessions := &agentd.TmuxSessions{
		Socket:      envOr("AGENTD_TMUX_SOCKET", "remote-agents"),
		Dir:         workdir,
		InitCommand: os.Getenv("AGENTD_SESSION_INIT"),
		LookPath:    exec.LookPath,
	}
	tools := agentd.PlatformTools{
		Dir: filepath.Dir(attachments), RelayURL: os.Getenv("AGENTD_RELAY_URL"), RelayCA: os.Getenv("AGENTD_RELAY_CA"),
	}
	if sessions.MCPConfig, err = tools.Install(); err != nil {
		// As sessões funcionam sem as ferramentas da plataforma.
		log.Warn("ferramentas da plataforma indisponíveis", "erro", err)
	}
	// O agente é escolhido em cada sessão: os dois ficam configurados.
	if _, err := tools.InstallOpenCode(openCodeConfigDir(), agentd.DefaultContextPath); err != nil {
		log.Warn("configuração do OpenCode incompleta", "erro", err)
	}
	manager, resume, hooks := claudeSessions(sessions, filepath.Dir(attachments), log)
	// Os pedidos feitos pelo Platform MCP viram alerta em qualquer agente.
	notes := &agentd.SessionNotes{SessionManager: manager}
	onInput, waitingFor := notes.Input, notes.WaitingFor
	if hooks != nil {
		onInput, waitingFor = bothInputs(hooks.Input, notes.Input), bothWaiting(hooks.WaitingFor, notes.WaitingFor)
	}
	env := &agentd.EnvFile{Path: filepath.Join(filepath.Dir(attachments), "env")}
	if err := env.Reset(); err != nil {
		log.Warn("arquivo de variáveis da execução anterior", "erro", err)
	}
	instructions := &agentd.ContextFile{Text: os.Getenv("AGENTD_CONTEXT"), Org: os.Getenv("AGENTD_CONTEXT_ORG")}
	profiles := &agentd.Profiles{
		RelayURL: os.Getenv("AGENTD_RELAY_URL"), RelayCA: os.Getenv("AGENTD_RELAY_CA"), Token: os.Getenv("AGENTD_TOKEN"),
		Context: instructions, Dirs: adapter.SkillsDirs(), SavedPath: filepath.Join(filepath.Dir(attachments), "perfil.md"),
		Log: log, Backoff: agentd.Backoff{Min: time.Second, Max: 5 * time.Minute},
	}
	if adapter.Of(sessions.InitCommand).SkillsDir() == "" {
		profiles.Index = adapter.SharedSkillsDir
	}
	agent, err := agentd.New(agentd.Config{
		RelayURL:       os.Getenv("AGENTD_RELAY_URL"),
		RelayCA:        os.Getenv("AGENTD_RELAY_CA"),
		Token:          os.Getenv("AGENTD_TOKEN"),
		SandboxID:      sandboxID,
		Version:        version,
		AttachmentsDir: attachments,
		OnInput:        onInput,
		Env:            env,
		WaitingFor:     waitingFor,
		OnNote:         notes.Note,
		Workspace:      agentd.Workspace{Dir: workdir, Activity: hooks.Activity}.Answer,
		ApplyProfile:   profiles.Apply,
	}, notes, agentd.PTYSpawner{
		Dir: workdir,
		Env: []string{"TERM=xterm-256color"},
	}, log)
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	dockerConfig := ""
	if os.Getenv("DOCKER_HOST") != "" {
		dockerConfig = filepath.Join(os.Getenv("HOME"), ".docker", "config.json")
		if err := agentd.UseProxyByIP(); err != nil {
			log.Warn("espelho de módulos Go indisponível nos builds do Docker", "erro", err)
		}
	}
	boot := agentd.Bootstrap{
		Workdir:         workdir,
		File:            instructions,
		SandboxID:       os.Getenv("AGENTD_SANDBOX_ID"),
		RepoURL:         os.Getenv("AGENTD_REPO_URL"),
		RepoBase:        os.Getenv("AGENTD_REPO_BASE") == "true",
		MovedFrom:       os.Getenv("AGENTD_MOVED_FROM"),
		Resources:       agentd.ParseResources(os.Getenv("AGENTD_RESOURCES")),
		Branch:          os.Getenv("AGENTD_REPO_BRANCH"),
		GitName:         os.Getenv("AGENTD_GIT_NAME"),
		GitEmail:        os.Getenv("AGENTD_GIT_EMAIL"),
		GitHost:         os.Getenv("AGENTD_GIT_HOST"),
		RelayURL:        os.Getenv("AGENTD_RELAY_URL"),
		RelayCAFile:     tools.CAFile(),
		ClaudeConfigDir: os.Getenv("CLAUDE_CONFIG_DIR"),
		ClaudeLoginDir:  os.Getenv("CLAUDE_SECURESTORAGE_CONFIG_DIR"),
		DockerConfig:    dockerConfig,
		DockerProxy:     os.Getenv("HTTPS_PROXY"),
		DockerNoProxy:   os.Getenv("NO_PROXY"),
		Toolchain:       agentd.UseToolchain,
		Setup:           os.Getenv("AGENTD_SETUP"),
		SetupLog:        filepath.Join(filepath.Dir(attachments), "setup.log"),
	}
	applied := make(chan struct{})
	go func() { defer close(applied); profiles.Start(ctx) }()
	if err := boot.Prepare(ctx); err != nil {
		// A sandbox continua útil mesmo sem clone ou contexto: registra e segue.
		log.Warn("preparação da sandbox incompleta", "erro", err)
	}

	<-applied // as primeiras sessões já abrem com ele
	if resume != nil {
		resume.Restore(ctx)
	}
	runErr := agent.Run(ctx)
	if os.Getenv("AGENTD_SAVE_WIP") == "true" {
		saveWIP(log, workdir, sandboxID)
	}
	return runErr
}

// claudeSessions acompanha o que cada sessão do Claude Code espera da pessoa,
// inclui as em segundo plano e retoma as conversas depois de suspender. As
// sessões de outros agentes passam direto: cada camada olha o comando.
func claudeSessions(sessions *agentd.TmuxSessions, dir string, log *slog.Logger) (agentd.SessionManager, *agentd.ClaudeResume, *agentd.ClaudeHooks) {
	self, err := os.Executable()
	if err != nil {
		self = "agentd"
	}
	hooks := &agentd.ClaudeHooks{
		SessionManager: sessions, InitCommand: sessions.InitCommand, Dir: filepath.Join(dir, "avisos"), Agentd: self, Log: log,
	}
	hooks.Reset()
	config := os.Getenv("CLAUDE_CONFIG_DIR")
	if config == "" {
		return &agentd.ClaudeBackground{SessionManager: hooks, Log: log}, nil, hooks
	}
	resume := &agentd.ClaudeResume{
		SessionManager: hooks, InitCommand: claudeCommand(sessions.InitCommand), Default: sessions.InitCommand, ConfigDir: config, Current: hooks.Conversation, Log: log,
		StatePath: filepath.Join(filepath.Dir(config), "sessoes.json"),
	}
	if os.Getenv("AGENTD_MOVED_CONTINUE") == "true" {
		resume.MovedFrom = os.Getenv("AGENTD_MOVED_FROM")
	}
	return &agentd.ClaudeBackground{SessionManager: resume, Log: log}, resume, hooks
}

// claudeCommand é o comando com que as conversas do Claude Code voltam: o do
// blueprint, se for o Claude, com as opções dele; senão, o executável.
func claudeCommand(initCommand string) string {
	if claudecode.Is(initCommand) {
		return initCommand
	}
	return claudecode.Binary
}

// openCodeConfigDir é a pasta global do OpenCode, que segue o XDG.
func openCodeConfigDir() string {
	base := os.Getenv("XDG_CONFIG_HOME")
	if base == "" {
		home, _ := os.UserHomeDir()
		base = filepath.Join(home, ".config")
	}
	return filepath.Join(base, adapter.OpenCodeBinary)
}

// saveWIP salva o trabalho não commitado antes de a sandbox parar. Usa um
// contexto próprio: o da execução já foi cancelado pelo sinal de parada.
func saveWIP(log *slog.Logger, workdir, sandboxID string) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	saved, err := agentd.SaveWIP(ctx, nil, workdir, sandboxID)
	switch {
	case err != nil:
		log.Warn("não foi possível salvar o WIP", "erro", err)
	case saved:
		log.Info("WIP salvo", "branch", agentd.WIPBranch(sandboxID))
	}
}

func sandboxID() (string, error) {
	if id := os.Getenv("AGENTD_SANDBOX_ID"); id != "" {
		return id, nil
	}
	host, err := os.Hostname()
	if err != nil {
		return "", err
	}
	return strings.ToLower(host), nil
}

func attachmentsDir() (string, error) {
	if dir := os.Getenv("AGENTD_ATTACHMENTS_DIR"); dir != "" {
		return dir, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".remote-agents", "anexos"), nil
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// bothInputs entrega o que foi digitado aos hooks e às anotações.
func bothInputs(a, b func(string, []byte)) func(string, []byte) {
	return func(session string, data []byte) { a(session, data); b(session, data) }
}

// bothWaiting junta as sessões que esperam a variável, sem repetir.
func bothWaiting(a, b func(string) []string) func(string) []string {
	return func(name string) []string {
		out := append(a(name), b(name)...)
		slices.Sort(out)
		return slices.Compact(out)
	}
}
