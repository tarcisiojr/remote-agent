package scm

import (
	"context"
	"errors"
	"regexp"
	"strconv"
	"strings"
)

// Este arquivo tem o que o revisor de código lê e escreve num MR ou PR.

// ErrChangeTooLarge indica uma mudança maior do que se pediu para ler.
var ErrChangeTooLarge = errors.New("a mudança é grande demais")

// ErrChangeNotReady indica um diff que o servidor ainda calcula. A mudança vem junto.
var ErrChangeNotReady = errors.New("o servidor ainda não calculou o diff da mudança")

// Refused diz se o servidor recusou o pedido de vez. Uma queda ou o limite de uso não é
// uma recusa: vale tentar de novo.
func Refused(err error) bool {
	status := StatusOf(err)
	return !errors.Is(err, ErrRateLimited) && (errors.Is(err, ErrUnauthorized) || status >= 400 && status < 500)
}

// O que aconteceu com um MR ou PR.
const (
	ChangeOpened = "opened"
	ChangeReady  = "ready" // saiu de rascunho
	ChangePushed = "pushed"
)

// ChangeEvent é um MR ou PR que abriu, saiu de rascunho ou recebeu commits.
type ChangeEvent struct {
	Project string
	IID     int
	Kind    string
	// Head é o commit da ponta.
	Head  string
	Draft bool
	// Fork diz que os commits vêm de outro repositório.
	Fork bool
}

// Change é um MR ou PR.
type Change struct {
	IID          int    `json:"iid"`
	Title        string `json:"title"`
	Description  string `json:"description"`
	URL          string `json:"url"`
	Author       string `json:"author"`
	SourceBranch string `json:"sourceBranch"`
	TargetBranch string `json:"targetBranch"`
	// Head é o commit da ponta. Base e Start são os outros dois do diff, que só o GitLab pede.
	Head  string `json:"head"`
	Base  string `json:"base,omitempty"`
	Start string `json:"start,omitempty"`
	Draft bool   `json:"draft"`
	Open  bool   `json:"open"`
	Fork  bool   `json:"fork"`
	// Ref é a referência do servidor com a ponta, que existe também para um fork.
	Ref string `json:"ref"`
}

// FileDiff é um arquivo da mudança.
type FileDiff struct {
	Path    string `json:"path"`
	OldPath string `json:"oldPath,omitempty"`
	// Patch são os trechos do diff unificado; vazio, o servidor não o mostrou (um
	// binário, por exemplo).
	Patch string `json:"patch"`
	// Omitted diz que o servidor cortou o diff por causa do tamanho.
	Omitted bool `json:"omitted,omitempty"`
}

// LineComment é um comentário numa linha que a mudança acrescentou.
type LineComment struct {
	// ID e Thread são do servidor; vazios, o comentário é novo.
	ID, Thread    string
	Path, OldPath string
	Line          int
	Text          string
	// Settled diz que a conversa acabou: o servidor a resolve, se deixar.
	Settled bool
	// Unresolved volta preenchido quando o servidor não resolveu a conversa: o texto foi
	// trocado, e ela continua aberta por este motivo.
	Unresolved error
}

// ReviewClient é o que o revisor usa. Nada aqui aprova, recusa ou mescla.
type ReviewClient interface {
	// GetChange lê a mudança; ErrChangeNotReady se ela está aberta e sem o diff.
	GetChange(ctx context.Context, base, token, project string, iid int) (Change, error)
	// ChangeFiles lê o diff; ErrChangeTooLarge se ele passar de limit bytes.
	ChangeFiles(ctx context.Context, base, token, project string, iid, limit int) ([]FileDiff, error)
	// ThreadsBlockMerge diz se uma conversa aberta impede o merge no branch.
	ThreadsBlockMerge(ctx context.Context, base, token, project, branch string) (bool, error)
	// PutChangeNote publica um comentário no MR ou PR, ou troca o texto do que tem o id.
	PutChangeNote(ctx context.Context, base, token, project string, iid int, id, text string) (string, error)
	// PutLineComment publica um comentário na linha, ou troca o texto do que já existe, e
	// o devolve com os ids.
	PutLineComment(ctx context.Context, base, token, project string, change Change, c LineComment) (LineComment, error)
	// Maintains diz se o usuário administra o repositório.
	Maintains(ctx context.Context, base, token, project, username string) (bool, error)
}

// hunk é o começo de um trecho do diff: só interessa onde ele começa no arquivo novo.
var hunk = regexp.MustCompile(`^@@ -\d+(?:,(\d+))? \+(\d+)(?:,(\d+))? @@`)

// AddedLines são as linhas que o diff acrescenta, pelo número no arquivo novo.
func AddedLines(patch string) map[int]string {
	out := map[int]string{}
	line, before, after := 0, 0, 0
	for text := range strings.Lines(patch) {
		text = strings.TrimRight(text, "\r\n")
		// Dentro do trecho, uma linha que parece cabeçalho é conteúdo: quem diz onde ele
		// acaba são as contagens.
		if before <= 0 && after <= 0 {
			if m := hunk.FindStringSubmatch(text); m != nil {
				before, line, after = count(m[1]), count(m[2]), count(m[3])
			}
			continue
		}
		switch {
		case strings.HasPrefix(text, "+"):
			out[line] = text[1:]
			line++
			after--
		case strings.HasPrefix(text, "-"):
			before--
		case strings.HasPrefix(text, `\`): // "\ No newline at end of file"
		default:
			line++
			before--
			after--
		}
	}
	return out
}

// count lê um número do cabeçalho; ausente, é 1.
func count(text string) int {
	if text == "" {
		return 1
	}
	n, _ := strconv.Atoi(text) // só dígitos; um grande demais fica no maior int
	return n
}
