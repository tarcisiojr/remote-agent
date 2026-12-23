package agentd

import (
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
)

// Este arquivo lê a mensagem de um "git commit" antes dele. As linhas do agente
// contam como texto para o git: sem esta conferência, uma mensagem vazia, que
// ele recusa, viraria um commit só com a marca.

// commitCall são as opções de um "git commit" que dizem de onde vem a mensagem.
type commitCall struct {
	args  []string // como a pessoa as escreveu, com os textos já ajustados
	extra []string // opções a mais, que vêm antes
	// editor diz que o git pode abrir o editor.
	editor   bool
	template string

	messages []optionValue // -m
	file     *optionValue  // -F
	reuse    string        // -C
	cleanup  string
	amend    bool
	// other é um texto que vem de outro lugar e nunca é vazio (--fixup, --squash)
	// ou que passa sempre pelo editor (-c).
	other bool
}

// optionValue é o valor de uma opção dentro de args: o argumento e onde começa.
type optionValue struct{ arg, from int }

func (c *commitCall) value(v optionValue) string { return c.args[v.arg][v.from:] }
func (c *commitCall) set(v optionValue, text string) {
	c.args[v.arg] = c.args[v.arg][:v.from] + text
}

// commitValues são as opções do commit com valor obrigatório, que pode vir na
// palavra seguinte. O git aceita o nome abreviado.
var commitValues = map[string]string{
	"message": "m", "file": "F", "reuse-message": "C", "reedit-message": "c", "template": "t",
	"author": "", "date": "", "cleanup": "cleanup", "fixup": "fixup", "squash": "squash", "trailer": "", "pathspec-from-file": "",
}

func parseCommit(args []string) *commitCall {
	c := &commitCall{args: slices.Clone(args)}
	edit, noEdit, reedit, rewords := false, false, false, false
	take := func(option string, v optionValue) {
		if v.arg >= len(c.args) {
			return // falta o valor: o git recusa
		}
		text := c.value(v)
		switch option {
		case "m":
			c.messages = append(c.messages, v)
		case "F":
			c.file = &v
		case "C":
			c.reuse = text
		case "c":
			c.other, reedit = true, true
		case "t":
			c.template = text
		case "cleanup":
			c.cleanup = text
		case "fixup", "squash":
			c.other = true
			rewords = option == "squash" || strings.HasPrefix(text, "amend:") || strings.HasPrefix(text, "reword:")
		}
	}
	for i := 0; i < len(c.args) && c.args[i] != "--"; i++ {
		arg := c.args[i]
		if long, ok := strings.CutPrefix(arg, "--"); ok {
			name, _, inline := strings.Cut(long, "=")
			switch {
			case len(name) > 1 && strings.HasPrefix("edit", name):
				edit, noEdit = true, false
			case len(name) > 4 && strings.HasPrefix("no-edit", name):
				edit, noEdit = false, true
			case len(name) > 1 && strings.HasPrefix("amend", name):
				c.amend = true
			}
			for option, kind := range commitValues {
				if name == "" || !strings.HasPrefix(option, name) {
					continue
				}
				if inline {
					take(kind, optionValue{i, len("--" + name + "=")})
				} else {
					i++
					take(kind, optionValue{i, 0})
				}
				break
			}
			continue
		}
		if len(arg) < 2 || arg[0] != '-' {
			continue
		}
		for at := 1; at < len(arg); at++ {
			letter := arg[at : at+1]
			if letter == "e" {
				edit, noEdit = true, false
			}
			if strings.Contains("Su", letter) { // o valor, opcional, vem colado
				break
			}
			if strings.Contains("mFCct", letter) {
				if at+1 < len(arg) {
					take(letter, optionValue{i, at + 1})
				} else {
					i++
					take(letter, optionValue{i, 0})
				}
				break
			}
		}
	}
	given := len(c.messages) > 0 || c.file != nil || c.reuse != "" || c.other && !reedit && !rewords
	c.editor = edit || !given && !noEdit
	return c
}

// prepare confere a mensagem, quando dá para saber qual é, e tira dela as linhas
// de outra sessão. Devolve false se o commit deve seguir como a pessoa pediu.
func (c *commitCall) prepare(global, trailers []string, git func(args ...string) string) bool {
	if c.template == "" {
		c.template = git("config", "--type=path", "--get", "commit.template")
	}
	if c.template != "" {
		c.template = resolve(global, c.template)
	}
	text, known := "", true
	switch {
	case c.other:
		known = false
	case len(c.messages) > 0:
		for _, v := range c.messages {
			c.set(v, dropMarks(c.value(v), trailers))
			text += c.value(v) + "\n"
		}
	case c.file != nil:
		read, ok := c.readFile(global, trailers)
		if !ok {
			return false
		}
		text = read
	case c.reuse != "":
		text = git("log", "-1", "--no-show-signature", "--format=%B", c.reuse, "--")
	case c.amend:
		text = git("log", "-1", "--no-show-signature", "--format=%B", "HEAD", "--")
		if clean := dropMarks(text, trailers); clean != text {
			path, err := inherited(clean)
			if err != nil {
				return false
			}
			c.extra = append(c.extra, "-F", path)
			if c.editor {
				c.extra = append(c.extra, "-e") // com -F, o git não o abriria
			}
		}
	default: // o fim de um merge ou de um cherry-pick
		for _, name := range []string{"MERGE_MSG", "SQUASH_MSG"} {
			data, _ := os.ReadFile(resolve(global, git("rev-parse", "--git-path", name)))
			text += string(data)
		}
	}
	if !known || c.editor { // com o editor, quem confere é RunEditor
		return true
	}
	if cleanup := c.cleanup; cleanup == "strip" || cleanup == "" && git("config", "--get", "commit.cleanup") == "strip" {
		text = withoutComments(text, commentChar(git))
	}
	return strings.TrimSpace(text) != ""
}

// readFile lê a mensagem de -F. A que só se lê uma vez (a entrada padrão, um
// pipe) segue ao git por um arquivo aberto, sem nome no disco.
func (c *commitCall) readFile(global, trailers []string) (string, bool) {
	path := c.value(*c.file)
	var data []byte
	var err error
	once := path == "-"
	if once {
		data, err = io.ReadAll(os.Stdin)
	} else {
		path = resolve(global, path)
		if info, statErr := os.Stat(path); statErr == nil {
			once = !info.Mode().IsRegular()
		}
		data, err = os.ReadFile(path)
	}
	if err != nil {
		return "", false // o git conta o que houve
	}
	text := string(data)
	clean := dropMarks(text, trailers)
	if once || clean != text {
		if path, err = inherited(clean); err != nil {
			return "", false
		}
		c.set(*c.file, path)
	}
	return clean, true
}

// inherited guarda o texto num arquivo já apagado, que o git recebe aberto.
func inherited(text string) (string, error) {
	f, err := os.CreateTemp("", "commit")
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	_ = os.Remove(f.Name())
	if _, err := f.WriteString(text); err != nil {
		return "", err
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	fd, err := syscall.Dup(int(f.Fd())) // a cópia segue aberta depois do exec
	if err != nil {
		return "", err
	}
	return "/dev/fd/" + strconv.Itoa(fd), nil
}

// resolve acha um caminho como o git o vê, depois das opções -C.
func resolve(global []string, path string) string {
	if path == "" || filepath.IsAbs(path) {
		return path
	}
	dir := ""
	for i := 0; i+1 < len(global); i++ {
		if global[i] == "-C" {
			if filepath.IsAbs(global[i+1]) {
				dir = ""
			}
			dir = filepath.Join(dir, global[i+1])
			i++
		}
	}
	return filepath.Join(dir, path)
}

// markBlock são as linhas que a plataforma escreve, na ordem em que as escreve.
// Um "Authorized-By" sozinho, ou depois de um commit assistido, é da pessoa.
var markBlock = regexp.MustCompile(`(?m)^Agent: .*\nAgent-Mode: (?:assisted|autonomous(?:\nAgent-Trigger: .*)?(?:\nAgent-Task: .*)?(?:\nAuthorized-By: .*)?(?:\nRequested-By: .*)?)(?:\nDriven-By: .*)*$\n?`)

// dropMarks tira do último parágrafo as linhas de outra sessão: quem refez o
// commit foi esta. As que já são dela ficam onde estão.
func dropMarks(text string, trailers []string) string {
	own := strings.Join(trailers, "\n")
	body := strings.TrimRight(text, " \t\r\n")
	start := strings.LastIndex(body, "\n\n") + 1
	last := markBlock.ReplaceAllStringFunc(body[start:], func(block string) string {
		if strings.TrimSuffix(block, "\n") == own {
			return block
		}
		return ""
	})
	if last == body[start:] {
		return text
	}
	return strings.TrimRight(body[:start]+last, "\n") + "\n"
}

func commentChar(git func(args ...string) string) string {
	char := "#"
	for line := range strings.Lines(git("config", "--get-regexp", `^core\.comment(char|string)$`)) {
		name, value, _ := strings.Cut(strings.TrimSpace(line), " ")
		if value == "" || value == "auto" || name == "core.commentstring" && !gitSince(git("version"), 45) {
			continue // o git mais antigo não conhece commentString
		}
		char = value // de várias, vale a última
	}
	return char
}

func withoutComments(text, char string) string {
	lines := strings.Split(text, "\n")
	return strings.Join(slices.DeleteFunc(lines, func(l string) bool { return strings.HasPrefix(l, char) }), "\n")
}
