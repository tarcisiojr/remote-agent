package agentd

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"

	"remote-agents/internal/shell"
)

const (
	// EditorCommandName é o comando do agentd que abre o editor de um commit.
	EditorCommandName = "commit-editor"
	// editorStateEnv leva a RunEditor o que ele precisa, em JSON.
	editorStateEnv = "AGENTD_GIT_EDITOR"
)

// editorState é o que RunEditor sabe do commit.
type editorState struct {
	Editor   string `json:"editor"` // o da pessoa, como o git o chamaria
	Trailers string `json:"trailers"`
	Template string `json:"template,omitempty"` // commit.template, se há um
	Comment  string `json:"comment"`
}

// editorEnv põe RunEditor no lugar do editor da pessoa. Vazio se não há como
// saber qual é: o git conta o motivo a ela.
func editorEnv(trailers []string, template string, git func(args ...string) string) []string {
	self, err := selfPath()
	state := editorState{Editor: git("var", "GIT_EDITOR"), Trailers: strings.Join(trailers, "\n"), Template: template, Comment: commentChar(git)}
	if err != nil || state.Editor == "" {
		return nil
	}
	mine := shell.Quote(self) + " " + EditorCommandName
	if state.Editor == mine { // um commit feito por um gancho de outro
		var outer editorState
		if json.Unmarshal([]byte(os.Getenv(editorStateEnv)), &outer) != nil || outer.Editor == "" {
			return nil
		}
		state.Editor = outer.Editor
	}
	data, _ := json.Marshal(state) // só textos: não falha
	return []string{"GIT_EDITOR=" + mine, editorStateEnv + "=" + string(data)}
}

// RunEditor abre o editor da pessoa e, se ela saiu sem escrever nada, tira as
// linhas do agente, para o git desistir do commit como sempre fez. Devolve o
// código de saída.
func RunEditor(file string) int {
	var state editorState
	if json.Unmarshal([]byte(os.Getenv(editorStateEnv)), &state) != nil || state.Editor == "" {
		return 1
	}
	// O Ctrl+C é do editor, como quando é o git que o abre.
	signal.Notify(make(chan os.Signal, 1), syscall.SIGINT, syscall.SIGQUIT)
	cmd := exec.Command("sh", "-c", state.Editor+` "$@"`, state.Editor, file)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() > 0 {
			return exit.ExitCode()
		}
		return 1
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return 1
	}
	text := strings.Replace(string(data), state.Trailers, "", 1)
	written := state.written(text)
	template := ""
	if state.Template != "" {
		data, _ := os.ReadFile(state.Template)
		template = state.written(string(data))
	}
	if written != "" && written != template {
		return 0
	}
	if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
		return 1
	}
	return 0
}

// scissors é a linha depois da qual o git ignora tudo ("commit -v").
const scissors = " ------------------------ >8 ------------------------"

// written é o que a pessoa escreveu: sem os comentários nem o diff.
func (s editorState) written(text string) string {
	text, _, _ = strings.Cut(text, s.Comment+scissors)
	return strings.TrimSpace(withoutComments(text, s.Comment))
}
