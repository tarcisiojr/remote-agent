package agentd

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"syscall"
	"time"

	"github.com/creack/pty"
)

// processExitGrace é quanto se espera o processo sair sozinho após o SIGHUP.
const processExitGrace = 2 * time.Second

// Terminal é um pseudo-terminal com um processo associado.
type Terminal interface {
	io.ReadWriteCloser
	Resize(cols, rows uint16) error
}

// Spawner cria terminais. Existe como interface para permitir testes sem PTY real.
type Spawner interface {
	Spawn(command []string, cols, rows uint16) (Terminal, error)
}

// PTYSpawner inicia comandos num pseudo-terminal real.
//
// O agentd usa o comando de anexar do tmux: fechar o terminal só desanexa o
// cliente, e a sessão (com o agente dentro) continua viva.
type PTYSpawner struct {
	Dir string
	Env []string
}

// Spawn inicia o comando com o tamanho pedido.
func (s PTYSpawner) Spawn(command []string, cols, rows uint16) (Terminal, error) {
	if len(command) == 0 {
		return nil, errors.New("agentd: comando do terminal não configurado")
	}
	cmd := exec.Command(command[0], command[1:]...)
	cmd.Dir = s.Dir
	cmd.Env = append(os.Environ(), s.Env...)

	f, err := pty.StartWithSize(cmd, &pty.Winsize{Cols: cols, Rows: rows})
	if err != nil {
		return nil, fmt.Errorf("agentd: iniciando terminal: %w", err)
	}
	t := &ptyTerminal{file: f, cmd: cmd, exited: make(chan struct{})}
	go t.wait()
	return t, nil
}

type ptyTerminal struct {
	file   *os.File
	cmd    *exec.Cmd
	exited chan struct{}
}

func (t *ptyTerminal) wait() {
	_ = t.cmd.Wait() // o código de saída não importa: o fim do processo encerra o fluxo
	close(t.exited)
}

func (t *ptyTerminal) Read(p []byte) (int, error)  { return t.file.Read(p) }
func (t *ptyTerminal) Write(p []byte) (int, error) { return t.file.Write(p) }

func (t *ptyTerminal) Resize(cols, rows uint16) error {
	return pty.Setsize(t.file, &pty.Winsize{Cols: cols, Rows: rows})
}

// Close fecha o PTY, pede ao processo que termine (SIGHUP) e o mata se ele não sair.
func (t *ptyTerminal) Close() error {
	err := t.file.Close()
	_ = t.cmd.Process.Signal(syscall.SIGHUP)
	select {
	case <-t.exited:
	case <-time.After(processExitGrace):
		_ = t.cmd.Process.Kill()
		<-t.exited
	}
	return err
}
