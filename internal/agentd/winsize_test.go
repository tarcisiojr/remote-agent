package agentd

import (
	"os/exec"
	"sync"
	"testing"

	"github.com/creack/pty"
)

// Mudar o tamanho enquanto o terminal fecha: com o -race, reprova se o arquivo não é segurado.
func TestTamanhoEnquantoOTerminalFecha(t *testing.T) {
	for range 20 {
		cmd := exec.Command("true")
		term, err := pty.Start(cmd)
		if err != nil {
			t.Fatal(err)
		}
		var both sync.WaitGroup
		both.Go(func() {
			for setSize(term, &pty.Winsize{Cols: 80, Rows: 24}) == nil {
			}
		})
		_ = cmd.Wait()
		_ = term.Close()
		both.Wait()
	}
}
