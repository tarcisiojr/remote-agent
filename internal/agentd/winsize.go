package agentd

import (
	"os"

	"github.com/creack/pty"
	"golang.org/x/sys/unix"
)

// setSize muda o tamanho do terminal. O pty.Setsize usa o número do arquivo sem segurá-lo: se
// o programa acaba no mesmo instante, ele pode já ser de outro arquivo.
func setSize(term *os.File, size *pty.Winsize) error {
	raw, err := term.SyscallConn()
	if err != nil {
		return err
	}
	var failed error
	if err := raw.Control(func(fd uintptr) {
		failed = unix.IoctlSetWinsize(int(fd), unix.TIOCSWINSZ, &unix.Winsize{Row: size.Rows, Col: size.Cols})
	}); err != nil {
		return err
	}
	return failed
}
