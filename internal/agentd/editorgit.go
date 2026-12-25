package agentd

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"remote-agents/internal/shell"
)

// A extensão de git do editor responde a todo push recusado com "tente um Pull antes" e só
// mostra o motivo no registro dela. O que ela não reconhece, ela mostra: a primeira linha do
// erro. Por isso o editor chama o git por um atalho, que nos pushes recusados pelo servidor
// põe o motivo nessa linha e tira a que ela reconhece.
//
// O atalho também deixa os submódulos fora do que se busca: o acesso do editor é só ao
// repositório da sandbox, e eles fariam a atualização inteira falhar. É na linha de comando
// porque a configuração do repositório vence a do HOME.

// EditorPushCommand é o subcomando do agentd que faz os pushes do editor no navegador.
const EditorPushCommand = "editor-push"

// maxPushReason limita, em caracteres, o motivo que o editor mostra num aviso.
const maxPushReason = 600

var (
	remoteRejected = regexp.MustCompile(`(?m)^ ! \[remote rejected\] .*? \((.+)\)\s*$`)
	remoteLine     = regexp.MustCompile(`(?m)^remote: (.*\S)`)
	pushFailed     = regexp.MustCompile(`(?m)^error: failed to push some refs to .*\n?`)
)

func (e WebEditor) agentd() string { return filepath.Join(e.Dir, "bin", "agentd") }

// prepareGitCommand cria o atalho e o aponta na configuração. Ela é a da máquina: a da pessoa
// não vale para o caminho do git.
func (e WebEditor) prepareGitCommand() error {
	git, err := exec.LookPath("git")
	if err != nil {
		return err
	}
	bin, machine := filepath.Join(e.Home, "bin", "git"), filepath.Join(e.Home, "editor", "Machine", "settings.json")
	settings, _ := json.Marshal(map[string]string{"git.path": bin}) // só texto: não falha
	script := fmt.Sprintf(`#!/bin/sh
case "$1" in
push) exec %s %s %s "$@" ;;
fetch | pull) command=$1; shift; exec %[3]s "$command" --no-recurse-submodules "$@" ;;
esac
exec %[3]s "$@"
`, shell.Quote(e.agentd()), EditorPushCommand, shell.Quote(git))
	for _, f := range []struct {
		path string
		data []byte
		mode os.FileMode
	}{{bin, []byte(script), 0o700}, {machine, settings, 0o600}} {
		if err := errors.Join(os.MkdirAll(filepath.Dir(f.path), 0o700), os.WriteFile(f.path, f.data, f.mode)); err != nil {
			return err
		}
	}
	return nil
}

// RunEditorPush roda o git de args e devolve o código com que ele saiu. Num push recusado, a
// saída vai toda para o erro: se algo sai por ela (um hook do repositório escreve ali), a
// extensão mostra a última linha do erro, e não a primeira.
func RunEditorPush(args []string, in io.Reader, out, errOut io.Writer) int {
	if len(args) == 0 {
		return 2
	}
	var said, printed bytes.Buffer
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = in, &printed, &said
	err := cmd.Run()
	text := said.String()
	if err != nil {
		text = explainPush(text + printed.String())
		printed.Reset()
	}
	_, _ = io.WriteString(errOut, text)
	_, _ = printed.WriteTo(out)
	var exit *exec.ExitError
	switch {
	case err == nil:
		return 0
	case errors.As(err, &exit) && exit.ExitCode() > 0:
		return exit.ExitCode()
	default:
		_, _ = fmt.Fprintln(errOut, "git:", err)
		return 1
	}
}

// explainPush põe na primeira linha por que o servidor recusou o push. O branch que só está
// atrasado fica como está: ali o conselho do editor, de atualizar antes, serve.
func explainPush(said string) string {
	var why []string
	for _, m := range remoteRejected.FindAllStringSubmatch(said, -1) {
		why = appendNew(why, m[1])
	}
	if len(why) == 0 {
		// Quem recusou foi um hook do repositório, antes do envio: o que ele disse é o motivo.
		if rest := pushFailed.ReplaceAllString(said, ""); !strings.Contains(said, " ! [") && strings.TrimSpace(rest) != "" {
			return rest
		}
		return said
	}
	// O servidor de código explica nestas linhas, e entre parênteses só diz qual regra recusou.
	for _, m := range remoteLine.FindAllStringSubmatch(said, -1) {
		why = appendNew(why, m[1])
	}
	reason := []rune(strings.Join(why, "; "))
	if len(reason) > maxPushReason {
		reason = append(reason[:maxPushReason], '…')
	}
	return "push recusado: " + string(reason) + "\n" + pushFailed.ReplaceAllString(said, "")
}

func appendNew(list []string, s string) []string {
	if slices.Contains(list, s) {
		return list
	}
	return append(list, s)
}
