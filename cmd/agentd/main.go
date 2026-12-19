// Comando agentd: daemon da sandbox que conecta ao Relay, gerencia as sessões
// (tmux), abre terminais e recebe anexos.
//
// Variáveis de ambiente:
//
//	AGENTD_RELAY_URL        URL do relay (ex.: ws://relay:8080) — obrigatório
//	AGENTD_TOKEN            segredo compartilhado com o relay — obrigatório
//	AGENTD_SANDBOX_ID       id da sandbox (padrão: hostname em minúsculas)
//	AGENTD_WORKDIR          diretório inicial das sessões (padrão: diretório atual)
//	AGENTD_SESSION_INIT     comando digitado ao criar uma sessão (ex.: "claude")
//	AGENTD_TMUX_SOCKET      nome do socket tmux (padrão: "remote-agents")
//	AGENTD_ATTACHMENTS_DIR  pasta dos anexos (padrão: ~/.remote-agents/anexos)
package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"remote-agents/internal/agentd"
)

// version é definido no build via -ldflags "-X main.version=...".
var version = "dev"

func main() {
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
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
	}
	agent, err := agentd.New(agentd.Config{
		RelayURL:       os.Getenv("AGENTD_RELAY_URL"),
		Token:          os.Getenv("AGENTD_TOKEN"),
		SandboxID:      sandboxID,
		Version:        version,
		AttachmentsDir: attachments,
	}, sessions, agentd.PTYSpawner{
		Dir: workdir,
		Env: []string{"TERM=xterm-256color"},
	}, log)
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return agent.Run(ctx)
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
