package agentd

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// DefaultSetupTimeout limita o script de preparação. Fica abaixo da espera das
// tarefas autônomas pela sandbox (controlplane.Automation.ReadyTimeout).
const DefaultSetupTimeout = 10 * time.Minute

// runSetup executa o script do blueprint no workspace, com a saída em SetupLog.
// Roda a cada início: fora do workspace, nada garante que os arquivos persistam.
func (b Bootstrap) runSetup(ctx context.Context) error {
	if strings.TrimSpace(b.Setup) == "" {
		return nil
	}
	timeout := b.SetupTimeout
	if timeout == 0 {
		timeout = DefaultSetupTimeout
	}
	if err := os.MkdirAll(filepath.Dir(b.SetupLog), 0o700); err != nil {
		return fmt.Errorf("criando a pasta do log da preparação: %w", err)
	}
	out, err := os.OpenFile(b.SetupLog, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return fmt.Errorf("criando o log da preparação: %w", err)
	}
	defer out.Close()

	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "bash", "-euo", "pipefail", "-c", b.Setup)
	cmd.Dir, cmd.Stdout, cmd.Stderr = b.Workdir, out, out
	// Grupo próprio: ao estourar o tempo, os filhos do script também morrem.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	err = cmd.Run()
	if ctx.Err() != nil {
		return fmt.Errorf("a preparação foi interrompida (limite de %s): %w", timeout, ctx.Err())
	}
	if err != nil {
		return fmt.Errorf("o script de preparação falhou: %w", err)
	}
	return nil
}

// setupFailureNote avisa o agente, que pode ler o log e explicar ou corrigir.
func (b Bootstrap) setupFailureNote(err error) string {
	return fmt.Sprintf("# Preparação incompleta\n\nO script de preparação deste ambiente não terminou (%v). "+
		"Ferramentas podem estar faltando. O log está em %s: avise a pessoa antes de depender delas.", err, b.SetupLog)
}
