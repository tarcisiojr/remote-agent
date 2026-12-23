package agentd

import (
	"context"
	"fmt"
	"os"
	"os/exec"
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
	out, err := createLog(b.SetupLog)
	if err != nil {
		return fmt.Errorf("guardando a saída da preparação: %w", err)
	}
	defer out.Close()

	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	err = runScript(ctx, b.Workdir, b.Setup, out)
	if ctx.Err() != nil {
		return fmt.Errorf("a preparação foi interrompida (limite de %s): %w", timeout, ctx.Err())
	}
	if err != nil {
		return fmt.Errorf("o script de preparação falhou: %w", err)
	}
	return nil
}

// runScript roda o texto no bash, com a saída no arquivo. Sem um pipe no meio, um
// processo que o script deixa em segundo plano não o impede de terminar.
func runScript(ctx context.Context, dir, script string, out *os.File) error {
	cmd := exec.CommandContext(ctx, "bash", "-euo", "pipefail", "-c", script)
	cmd.Dir, cmd.Stdout, cmd.Stderr = dir, out, out
	// Grupo próprio: ao estourar o tempo, os filhos do script também morrem.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	return cmd.Run()
}

// setupFailureNote avisa o agente, que pode ler o log e explicar ou corrigir.
func (b Bootstrap) setupFailureNote(err error) string {
	return fmt.Sprintf("# Preparação incompleta\n\nO script de preparação deste ambiente não terminou (%v). "+
		"Ferramentas podem estar faltando. O log está em %s: avise a pessoa antes de depender delas.", err, b.SetupLog)
}
