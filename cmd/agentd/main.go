// Comando agentd: daemon da sandbox que conecta ao Relay, gerencia as sessões
// (tmux), abre terminais e recebe anexos.
//
// Variáveis de ambiente:
//
//	AGENTD_RELAY_URL        URL do relay (ex.: ws://relay:8080) — obrigatório
//	AGENTD_RELAY_CA         CA do relay em PEM (padrão: CAs do sistema)
//	AGENTD_CREDENTIAL       credencial que renova o acesso à plataforma
//	AGENTD_TOKEN            token inicial, para uma plataforma que não renova; é
//	                        obrigatório ter um dos dois, e as sessões não os herdam
//	AGENTD_STATE_DIR        pasta num volume, para o que precisa voltar depois de suspender
//	AGENTD_SANDBOX_ID       id da sandbox (padrão: hostname em minúsculas)
//	AGENTD_WORKDIR          diretório inicial das sessões (padrão: diretório atual)
//	AGENTD_SESSION_INIT     comando digitado ao criar uma sessão (ex.: "claude", "opencode")
//	AGENTD_TMUX_SOCKET      nome do socket tmux (padrão: "remote-agents")
//	AGENTD_ATTACHMENTS_DIR  pasta dos anexos (padrão: ~/.remote-agents/anexos)
//	AGENTD_CONTEXT          instruções da empresa (vão para /etc/claude-code/CLAUDE.md)
//	AGENTD_CONTEXT_ORG      o começo de AGENTD_CONTEXT que é da empresa; os perfis entram depois dele
//	AGENTD_MOVED_CONTINUE   "true": depois de uma troca, o agentd continua a conversa mais recente
//	AGENTD_RESOURCES        recursos da sandbox, em JSON, comparados com o devcontainer.json do repositório
//	AGENTD_AGENTS           agentes cadastrados da sandbox, em JSON, para as conversas voltarem com o agente certo
//	AGENTD_SETUP            script do blueprint, executado a cada início (opcional)
//	AGENTD_TRIAL            "true" numa sandbox de teste: confere, conta o resultado e nada mais
//	AGENTD_TRIAL_SAVED      "true" quando o workspace salvo no blueprint será salvo de novo: traz o código atual sem descartar nada
//	AGENTD_CHECKS           comandos que a sandbox de teste roda depois da preparação, em JSON
//	AGENTD_REPO_URL         repositório a clonar no workspace (opcional)
//	AGENTD_REPO_BRANCH      branch do clone (opcional)
//	AGENTD_GIT_NAME/EMAIL   identidade dos commits
//	AGENTD_GIT_HOST         servidor cujo git passa pela plataforma, que tem a credencial
//	AGENTD_GIT_TRAILERS     marca dos commits das sessões que o agentd abre sozinho, em JSON
//	AGENTD_STATE_DIR        pasta num volume, para o que precisa voltar depois de suspender
//	LOG_FORMAT, LOG_LEVEL   registros: text (padrão) ou json; debug, info (padrão), warn ou error
//	AGENTD_USER_ENV         nomes das variáveis da pessoa que vieram neste ambiente, separados por vírgula
//	AGENTD_SAVE_WIP         "true" envia o trabalho não commitado ao repositório ao parar
//
// "agentd credential <socket> <operação>" é o git pedindo o token de agora.
// "agentd editor-push <git> push …" é o push do editor no navegador, com o motivo da recusa à vista.
// "agentd logins <pasta>" diz de que conta é cada login guardado; só a plataforma o usa.
// "agentd erase-login <pasta> <agente> <conta>" apaga um deles, se ainda é daquela conta.
// "agentd web-editor" roda o editor no navegador, no ambiente à parte dele (ver runWebEditor).
// "agentd hook <arquivo>" é chamado pelos hooks do Claude Code, para avisar a
// plataforma de que uma sessão precisa da pessoa. Chamado de "git", ele é o git
// das sessões do agente (agentd.RunGit), que usa "agentd commit-editor <arquivo>"
// para abrir o editor da pessoa.
package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"remote-agents/internal/adapter"
	"remote-agents/internal/agentd"
	"remote-agents/internal/agentd/browser"
	"remote-agents/internal/claudecode"
	"remote-agents/internal/logging"
	"remote-agents/internal/protocol"
)

// version é definido no build via -ldflags "-X main.version=...".
var version = "dev"

func main() {
	if filepath.Base(os.Args[0]) == agentd.GitCommandName {
		// Só volta em caso de erro: o processo vira o git.
		fmt.Fprintln(os.Stderr, "git:", agentd.RunGit(os.Args[1:]))
		os.Exit(127)
	}
	if len(os.Args) == 3 && os.Args[1] == agentd.EditorCommandName {
		os.Exit(agentd.RunEditor(os.Args[2]))
	}
	if len(os.Args) == 3 && os.Args[1] == "hook" {
		// Um aviso perdido não pode atrapalhar o agente: nada de erro para ele.
		_ = agentd.RunHook(os.Args[2], os.Stdin)
		return
	}
	if len(os.Args) == 4 && os.Args[1] == agentd.CredentialCommand {
		if err := agentd.RunCredential(os.Args[2], os.Args[3], os.Getenv(protocol.SessionEnv), os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, "agentd:", err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) > 2 && os.Args[1] == agentd.EditorPushCommand {
		os.Exit(agentd.RunEditorPush(os.Args[2:], os.Stdin, os.Stdout, os.Stderr))
	}
	if len(os.Args) == 3 && os.Args[1] == protocol.LoginsCommand {
		if err := agentd.RunLogins(os.Args[2], os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, "agentd:", err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) == 5 && os.Args[1] == protocol.EraseLoginCommand {
		if err := agentd.EraseLogin(os.Args[2], os.Args[3], os.Args[4]); err != nil {
			fmt.Fprintln(os.Stderr, "agentd:", err)
			if errors.Is(err, agentd.ErrOtherLogin) {
				os.Exit(protocol.OtherLoginExit)
			}
			if errors.Is(err, agentd.ErrLoginNotOwned) {
				os.Exit(protocol.LoginNotOwnedExit)
			}
			os.Exit(1)
		}
		return
	}
	log, err := logging.New(os.Stderr, os.Getenv)
	slog.SetDefault(log)
	if err != nil {
		// A sandbox não deixa de subir por causa dos registros.
		log.Warn("configuração dos registros ignorada", "erro", err)
	}
	serve := run
	if len(os.Args) == 2 && os.Args[1] == protocol.WebEditorCommand {
		serve = runWebEditor
	}
	if err := serve(log); err != nil {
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
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	identity := &agentd.Identity{
		RelayURL: os.Getenv("AGENTD_RELAY_URL"), RelayCA: os.Getenv("AGENTD_RELAY_CA"), SandboxID: sandboxID,
		BootToken: os.Getenv("AGENTD_TOKEN"), Credential: os.Getenv("AGENTD_CREDENTIAL"),
		Path: filepath.Join(cmp.Or(os.Getenv("AGENTD_STATE_DIR"), filepath.Dir(attachments)), "agentd", "credencial"),
		Log:  log, Backoff: agentd.Backoff{Min: time.Second, Max: 30 * time.Second},
	}
	// As sessões herdam este ambiente e não precisam dos dois.
	for _, name := range []string{"AGENTD_TOKEN", "AGENTD_CREDENTIAL"} {
		if err := os.Unsetenv(name); err != nil {
			return err
		}
	}
	identity.Start(ctx)
	local := &agentd.LocalAccess{
		RelayURL: identity.RelayURL, RelayCA: identity.RelayCA, Identity: identity, Log: log,
		Socket: filepath.Join(filepath.Dir(attachments), "agentd.sock"),
	}
	if err := local.Start(); err != nil {
		// Os terminais funcionam sem ele.
		log.Warn("acesso às ferramentas e ao git incompleto", "erro", err)
	}
	defer local.Close()

	sessions := &agentd.TmuxSessions{
		Socket:      envOr("AGENTD_TMUX_SOCKET", "remote-agents"),
		Dir:         workdir,
		InitCommand: os.Getenv("AGENTD_SESSION_INIT"),
		LookPath:    exec.LookPath,
	}
	tools := agentd.PlatformTools{
		Dir: filepath.Dir(attachments), RelayCA: os.Getenv("AGENTD_RELAY_CA"), MCP: local.MCP,
	}
	if sessions.MCPConfig, err = tools.Install(); err != nil {
		// As sessões funcionam sem as ferramentas da plataforma.
		log.Warn("ferramentas da plataforma indisponíveis", "erro", err)
	}
	// O agente é escolhido em cada sessão: os dois ficam configurados.
	if _, err := tools.InstallOpenCode(openCodeConfigDir(), agentd.DefaultContextPath); err != nil {
		log.Warn("configuração do OpenCode incompleta", "erro", err)
	}
	marks := &agentd.GitMarks{
		Bin: filepath.Join(filepath.Dir(attachments), "bin"),
		Dir: filepath.Join(cmp.Or(os.Getenv("AGENTD_STATE_DIR"), filepath.Dir(attachments)), "autoria"),
		Log: log,
	}
	if self, err := os.Executable(); err != nil {
		log.Warn("os commits do agente sairão sem a marca dele", "erro", err)
	} else if err := marks.Install(self); err != nil {
		log.Warn("os commits do agente sairão sem a marca dele", "erro", err)
	} else {
		sessions.Prepare = marks.Prepare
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
	sessions.Env = env
	if tools.CAFile() != "" {
		env.Keep = []string{"NODE_EXTRA_CA_CERTS"} // a do Relay já soma a da pessoa
	}
	variables := &agentd.Variables{
		RelayURL: identity.RelayURL, RelayCA: identity.RelayCA, Identity: identity, File: env, Log: log,
		Initial: strings.FieldsFunc(os.Getenv("AGENTD_USER_ENV"), func(r rune) bool { return r == ',' }),
		Backoff: agentd.Backoff{Min: time.Second, Max: 5 * time.Minute},
	}
	instructions := &agentd.ContextFile{Text: os.Getenv("AGENTD_CONTEXT"), Org: os.Getenv("AGENTD_CONTEXT_ORG")}
	profiles := &agentd.Profiles{
		RelayURL: os.Getenv("AGENTD_RELAY_URL"), RelayCA: os.Getenv("AGENTD_RELAY_CA"), Identity: identity,
		Context: instructions, Dirs: adapter.SkillsDirs(), SavedPath: filepath.Join(filepath.Dir(attachments), "perfil.md"),
		Log: log, Backoff: agentd.Backoff{Min: time.Second, Max: 5 * time.Minute},
	}
	profiles.Servers = func(servers []protocol.MCPServer) error {
		// As sessões abertas seguem com a configuração que leram; as novas leem esta.
		tools.Servers = servers
		_, err := tools.InstallMCP()
		_, openCodeErr := tools.InstallOpenCode(openCodeConfigDir(), agentd.DefaultContextPath)
		return errors.Join(err, openCodeErr)
	}
	if adapter.Of(sessions.InitCommand).SkillsDir() == "" {
		profiles.Index = adapter.SharedSkillsDir
	}
	setupLog := filepath.Join(filepath.Dir(attachments), "setup.log")
	workspace := agentd.Workspace{Dir: workdir, Activity: hooks.Activity}
	answer := hooks.WithReplies(workspace.Answer)
	trial, err := trialOf(workspace, setupLog)
	if err != nil {
		return err
	}
	if trial != nil {
		answer = trial.Answer
	}
	web := &browser.Browser{Dir: protocol.BrowserDir, Proxy: os.Getenv("HTTPS_PROXY"), Log: log}
	defer web.Close()
	config := agentd.Config{
		RelayURL:       os.Getenv("AGENTD_RELAY_URL"),
		RelayCA:        os.Getenv("AGENTD_RELAY_CA"),
		Identity:       identity,
		LocalPort:      local.Port(),
		SandboxID:      sandboxID,
		Version:        version,
		AttachmentsDir: attachments,
		OnInput:        onInput,
		OnDriver:       marks.AddDriver,
		Env:            env,
		WaitingFor:     waitingFor,
		OnNote:         notes.Note,
		Workspace:      answer,
		ApplyProfile:   profiles.Apply,
	}
	if trial == nil { // o teste não leva nada de pessoal
		config.RefreshEnv = variables.Refresh
		variables.Start(ctx)
		sessions.Variables = variables.BeforeSession
		config.Editor = &agentd.EditorServer{Env: env, Variables: variables.BeforeSession, Log: log}
	}
	if web.Installed() {
		config.Browser = web.Answer
	}
	agent, err := agentd.New(config, notes, agentd.PTYSpawner{
		Dir: workdir,
		Env: []string{"TERM=xterm-256color"},
	}, log)
	if err != nil {
		return err
	}

	dockerConfig := ""
	if os.Getenv("DOCKER_HOST") != "" {
		dockerConfig = filepath.Join(os.Getenv("HOME"), ".docker", "config.json")
		if err := agentd.UseProxyByIP(); err != nil {
			log.Warn("espelho de módulos Go indisponível nos builds do Docker", "erro", err)
		}
	}
	boot := agentd.Bootstrap{
		Workdir:          workdir,
		File:             instructions,
		SandboxID:        os.Getenv("AGENTD_SANDBOX_ID"),
		RepoURL:          os.Getenv("AGENTD_REPO_URL"),
		RepoBase:         os.Getenv("AGENTD_REPO_BASE") == "true",
		MovedFrom:        os.Getenv("AGENTD_MOVED_FROM"),
		Resources:        agentd.ParseResources(os.Getenv("AGENTD_RESOURCES")),
		Branch:           os.Getenv("AGENTD_REPO_BRANCH"),
		GitName:          os.Getenv("AGENTD_GIT_NAME"),
		GitEmail:         os.Getenv("AGENTD_GIT_EMAIL"),
		GitHost:          os.Getenv("AGENTD_GIT_HOST"),
		RelayURL:         os.Getenv("AGENTD_RELAY_URL"),
		RelayCAFile:      tools.CAFile(),
		CredentialHelper: agentd.CredentialHelper(self(), local.Socket),
		ClaudeConfigDir:  os.Getenv("CLAUDE_CONFIG_DIR"),
		ClaudeLoginDir:   os.Getenv("CLAUDE_SECURESTORAGE_CONFIG_DIR"),
		DockerConfig:     dockerConfig,
		DockerProxy:      os.Getenv("HTTPS_PROXY"),
		DockerNoProxy:    os.Getenv("NO_PROXY"),
		Toolchain:        agentd.UseToolchain,
		Setup:            os.Getenv("AGENTD_SETUP"),
		SetupLog:         setupLog,
		Trial:            trial != nil,
	}
	if trial != nil {
		boot.Saved = trial.Saved
	}
	applied := make(chan struct{})
	go func() {
		defer close(applied)
		if trial == nil { // o teste não leva nada de pessoal
			profiles.Start(ctx)
		}
	}()
	prepared := boot.Prepare(ctx)
	if prepared != nil {
		// A sandbox continua útil mesmo sem clone ou contexto: registra e segue.
		log.Warn("preparação da sandbox incompleta", "erro", prepared)
	}
	if trial != nil {
		go trial.Run(ctx, prepared) // em segundo plano: a plataforma já vê a sandbox conectada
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

// runWebEditor roda o editor no navegador até o prazo dele. Das variáveis acima, usa só as do
// Relay, AGENTD_TOKEN, AGENTD_SANDBOX_ID (o id do editor), AGENTD_WORKDIR, AGENTD_REPO_URL, AGENTD_GIT_* e:
//
//	AGENTD_EDITOR_SECONDS  por quanto tempo o editor vale
func runWebEditor(log *slog.Logger) error {
	seconds, err := strconv.Atoi(os.Getenv("AGENTD_EDITOR_SECONDS"))
	if err != nil || seconds <= 0 {
		return fmt.Errorf("prazo do editor inválido: %q", os.Getenv("AGENTD_EDITOR_SECONDS"))
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	// A plataforma o encerra antes; isto é para quando ela não estiver lá.
	ctx, cancel := context.WithTimeout(ctx, time.Duration(seconds)*time.Second)
	defer cancel()
	home, err := os.MkdirTemp("", "editor-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(home) }()
	id := os.Getenv("AGENTD_SANDBOX_ID")
	identity := &agentd.Identity{SandboxID: id, BootToken: os.Getenv("AGENTD_TOKEN"), Log: log}
	if err := os.Unsetenv("AGENTD_TOKEN"); err != nil { // nada do que sai daqui o herda
		return err
	}
	return agentd.ServeWebEditor(ctx, agentd.WebEditor{
		Dir: protocol.WebEditorDir, Workdir: os.Getenv("AGENTD_WORKDIR"), Home: home, Port: protocol.WebEditorPort,
		GitName: os.Getenv("AGENTD_GIT_NAME"), GitEmail: os.Getenv("AGENTD_GIT_EMAIL"),
		GitHost: os.Getenv("AGENTD_GIT_HOST"), RepoURL: os.Getenv("AGENTD_REPO_URL"), Log: log,
	}, agentd.Config{
		RelayURL: os.Getenv("AGENTD_RELAY_URL"), RelayCA: os.Getenv("AGENTD_RELAY_CA"), SandboxID: id, Version: version, Identity: identity,
	})
}

// claudeSessions acompanha o que cada sessão do Claude Code espera da pessoa,
// inclui as em segundo plano e retoma as conversas depois de suspender. As
// sessões de outros agentes passam direto: cada camada olha o comando.
func claudeSessions(sessions *agentd.TmuxSessions, dir string, log *slog.Logger) (agentd.SessionManager, *agentd.ClaudeResume, *agentd.ClaudeHooks) {
	hooks := &agentd.ClaudeHooks{
		SessionManager: sessions, InitCommand: sessions.InitCommand, Dir: filepath.Join(dir, "avisos"), Agentd: self(), Log: log,
	}
	hooks.Reset()
	config := os.Getenv("CLAUDE_CONFIG_DIR")
	if config == "" {
		return &agentd.ClaudeBackground{SessionManager: hooks, Log: log}, nil, hooks
	}
	resume := &agentd.ClaudeResume{
		SessionManager: hooks, InitCommand: claudeCommand(sessions.InitCommand), Default: sessions.InitCommand, ConfigDir: config, Current: hooks.Conversation, Log: log,
		Agents:    agentd.ParseAgents(os.Getenv("AGENTD_AGENTS")),
		StatePath: filepath.Join(filepath.Dir(config), "sessoes.json"),
	}
	if os.Getenv("AGENTD_MOVED_CONTINUE") == "true" {
		resume.MovedFrom = os.Getenv("AGENTD_MOVED_FROM")
	}
	return &agentd.ClaudeBackground{SessionManager: resume, Log: log}, resume, hooks
}

// trialOf é o teste a rodar, numa sandbox de teste; nil nas outras.
func trialOf(workspace agentd.Workspace, setupLog string) (*agentd.Trial, error) {
	if os.Getenv("AGENTD_TRIAL") != "true" {
		return nil, nil
	}
	checks, err := agentd.ParseChecks(os.Getenv("AGENTD_CHECKS"))
	if err != nil {
		return nil, err
	}
	trial := &agentd.Trial{Workspace: workspace, Checks: checks, SetupLog: setupLog, Log: filepath.Join(filepath.Dir(setupLog), "teste.log")}
	if os.Getenv("AGENTD_TRIAL_SAVED") == "true" {
		trial.Saved = &agentd.SavedUpdate{}
	}
	return trial, nil
}

// self é o caminho deste executável.
func self() string {
	path, err := os.Executable()
	if err != nil {
		return "agentd"
	}
	return path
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
