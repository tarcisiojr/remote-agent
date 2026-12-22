package agentd

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
)

// RunGit é o git das sessões do agente: passa tudo ao git de verdade e, num
// commit, acrescenta as linhas que identificam o agente. O processo é trocado
// pelo git, então o terminal, a entrada, os sinais e o código de saída são os dele.
//
// A marca nunca pode mudar o que o git faria: na dúvida, o commit sai sem ela.
//
// Não usa core.hooksPath, que tiraria do ar os ganchos do repositório. O que o
// git faz por dentro (merge, rebase, cherry-pick e os ganchos) não passa por aqui.
func RunGit(args []string) error {
	path, err := realGit()
	if err != nil {
		return err
	}
	env := os.Environ()
	if trailers := sessionTrailers(os.Getenv); len(trailers) > 0 {
		var extra []string
		args, extra = markCommit(args, trailers, func(args ...string) string {
			out, _ := exec.Command(path, args...).Output()
			return strings.TrimSpace(string(out))
		})
		for _, v := range extra { // de duas iguais, valeria a primeira
			name, _, _ := strings.Cut(v, "=")
			env = slices.DeleteFunc(env, func(old string) bool { return strings.HasPrefix(old, name+"=") })
		}
		env = append(env, extra...)
	}
	return syscall.Exec(path, append([]string{GitCommandName}, args...), env)
}

// selfPath é este programa pelo nome dele, e não pelo atalho "git".
func selfPath() (string, error) {
	self, err := os.Executable()
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(self)
}

// realGit acha no PATH o git que não é este programa.
func realGit() (string, error) {
	self, err := selfPath()
	if err != nil {
		return "", fmt.Errorf("localizando o git: %w", err)
	}
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		found, err := exec.LookPath(filepath.Join(dir, GitCommandName))
		if err != nil || !filepath.IsAbs(found) {
			continue
		}
		if target, err := filepath.EvalSymlinks(found); err == nil && target != self {
			return found, nil
		}
	}
	return "", errors.New("git não encontrado")
}

// valueOptions são as opções do git, antes do subcomando, com o valor na
// palavra seguinte.
var valueOptions = []string{"-C", "-c", "--git-dir", "--work-tree", "--namespace", "--super-prefix", "--config-env", "--attr-source"}

// subcommand devolve a posição do subcomando em args, ou -1.
func subcommand(args []string) int {
	for i := 0; i < len(args); i++ {
		switch {
		case slices.Contains(valueOptions, args[i]):
			i++
		case !strings.HasPrefix(args[i], "-"):
			return i
		}
	}
	return -1
}

// maxAliases limita um apelido que aponta para outro.
const maxAliases = 10

// markCommit acrescenta as linhas a um "git commit", também quando ele vem por
// um apelido (alias.ci = commit -v), que é trocado pelo que significa: as opções
// têm de entrar logo depois do "commit", e não depois de um "-m" à espera do
// texto. git consulta o git de verdade; env são variáveis a mais para ele.
func markCommit(args, trailers []string, git func(args ...string) string) (marked, env []string) {
	global, options, ok := expandCommit(args, git)
	// "commit --trailer" chegou no 2.32. Numa imagem com um mais antigo, o commit
	// sai sem a marca, em vez de falhar.
	if !ok || !gitSince(git("version"), 32) {
		return args, nil
	}
	ask := func(args ...string) string { return git(append(slices.Clone(global), args...)...) }
	c := parseCommit(options)
	if !c.prepare(global, trailers, ask) {
		return args, nil
	}
	marked = slices.Clone(global)
	for _, t := range trailers {
		// Só para as nossas: num amend, a linha que já está lá não se repete.
		key, _, _ := strings.Cut(t, ":")
		marked = append(marked, "-c", "trailer."+key+".ifExists=addIfDifferent")
	}
	marked = append(marked, "commit")
	for _, t := range trailers {
		marked = append(marked, "--trailer="+t)
	}
	marked = append(append(marked, c.extra...), c.args...)
	if c.editor {
		env = editorEnv(trailers, c.template, ask)
	}
	return marked, env
}

// expandCommit separa um "git commit" nas opções do git e nas do commit, com os
// apelidos já trocados.
func expandCommit(args []string, git func(args ...string) string) (global, options []string, ok bool) {
	for range maxAliases {
		at := subcommand(args)
		if at < 0 || len(args) > at+1 && args[at+1] == "--help" {
			return nil, nil, false
		}
		global = args[:at:at]
		if args[at] == "commit" {
			return global, args[at+1:], true
		}
		alias := git(append(slices.Clone(global), "config", "--get", "alias."+args[at])...)
		words, valid := splitAlias(alias)
		// Um apelido de shell (com "!") roda pelo git, que não volta a este
		// programa. E um com o nome de um comando do git não vale.
		if !valid || strings.HasPrefix(alias, "!") ||
			slices.Contains(strings.Fields(git("--list-cmds=builtins")), args[at]) {
			return nil, nil, false
		}
		args = slices.Concat(global, words, args[at+1:])
	}
	return nil, nil, false
}

// splitAlias divide um apelido em palavras como o git: aspas juntam, e a barra
// invertida protege o caractere seguinte, menos entre aspas simples.
func splitAlias(alias string) (words []string, ok bool) {
	var word strings.Builder
	var quote rune
	open, escaped := false, false
	for _, r := range alias {
		switch {
		case escaped:
			word.WriteRune(r)
			escaped = false
		case r == '\\' && quote != '\'':
			open, escaped = true, true
		case quote != 0 && r == quote:
			quote = 0
		case quote != 0:
			word.WriteRune(r)
		case r == '"' || r == '\'':
			open, quote = true, r
		case strings.ContainsRune(" \t\n\r", r):
			if open {
				words = append(words, word.String())
				word.Reset()
			}
			open = false
		default:
			open = true
			word.WriteRune(r)
		}
	}
	if open {
		words = append(words, word.String())
	}
	return words, len(words) > 0 && quote == 0 && !escaped
}

// gitSince diz se o git é o 2.minor ou mais novo.
func gitSince(version string, minor int) bool {
	var major, have int
	if _, err := fmt.Sscanf(version, "git version %d.%d", &major, &have); err != nil {
		return false
	}
	return major > 2 || major == 2 && have >= minor
}
