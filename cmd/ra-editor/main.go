// Comando ra-editor: liga o editor da máquina da pessoa a uma sandbox dela, por SSH
// (docs/operations/editor.md).
//
//	ra-editor connect https://plataforma   troca o código da página por um acesso
//	ra-editor list                         mostra os acessos desta máquina
//	ra-editor disconnect ra-sbx-a5vl       encerra um acesso
//	ra-editor proxy ra-sbx-a5vl            leva o SSH até a sandbox; quem chama é o ssh
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"remote-agents/internal/editorcli"
)

var version = "dev"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	home, homeErr := os.UserHomeDir()
	exe, err := os.Executable()
	if err = errors.Join(homeErr, err); err == nil {
		err = editorcli.New(home, exe, version).Run(ctx, os.Args[1:])
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "ra-editor:", err)
		os.Exit(1)
	}
}
