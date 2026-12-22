// Package gitpush lê, do começo de um git push, o que ele pede ao servidor.
package gitpush

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

const (
	// maxHeader é quanto do pedido se lê: os branches e as opções vêm antes do
	// pacote de objetos, que não passa pela memória.
	maxHeader = 64 << 10
	maxOption = 60
	// maxBand é quanto cabe num pacote da resposta.
	maxBand = 60_000
)

var (
	// ErrUnknown indica um começo que não se conseguiu ler.
	ErrUnknown = errors.New("começo do push não reconhecido")
	// ErrTooLong indica um push com mais branches e opções do que se lê.
	ErrTooLong = errors.New("push com branches demais")
)

// Update é a mudança pedida num branch ou tag.
type Update struct{ Ref, Old, New string }

// Push é o que o pedido diz antes dos objetos.
type Push struct {
	Updates []Update
	// Options são as de "git push -o".
	Options []string
	caps    []string
}

// command é "antigo novo ref", com as capacidades depois do NUL. O git as manda
// na primeira linha, mas aceita em qualquer uma.
var command = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64}) ([0-9a-f]{40}|[0-9a-f]{64}) (refs/[^\x00-\x20\x7f]+)(?:\x00(.*))?\n?$`)

// Read devolve o que o push pede e o corpo inteiro, para seguir ao servidor. Com
// erro, vem o que deu para ler. Sem erro e sem mudanças, é só o teste que o git
// faz antes de um push grande.
func Read(body io.Reader) (Push, io.Reader, error) {
	r := bufio.NewReaderSize(body, maxHeader)
	var p Push
	at, err := lines(r, 0, p.command)
	if err == nil && p.has("push-options") {
		_, err = lines(r, at, func(line string) bool {
			p.Options = append(p.Options, strings.TrimSuffix(line, "\n"))
			return true
		})
	}
	return p, r, err
}

// lines entrega as linhas a partir de at até o fim da seção, sem consumi-las, e
// devolve onde começa a próxima.
func lines(r *bufio.Reader, at int, each func(line string) bool) (int, error) {
	for {
		head, err := r.Peek(at + 4)
		if err != nil {
			return at, reason(err)
		}
		size, err := strconv.ParseUint(string(head[at:]), 16, 16)
		if err == nil && size == 0 {
			return at + 4, nil
		}
		if err != nil || size < 4 {
			return at, ErrUnknown
		}
		packet, err := r.Peek(at + int(size))
		if err != nil {
			return at, reason(err)
		}
		if !each(string(packet[at+4:])) {
			return at, ErrUnknown
		}
		at += int(size)
	}
}

func reason(err error) error {
	if errors.Is(err, bufio.ErrBufferFull) {
		return ErrTooLong
	}
	return ErrUnknown
}

func (p *Push) command(line string) bool {
	if strings.HasPrefix(line, "shallow ") {
		return true
	}
	m := command.FindStringSubmatch(line)
	if m == nil {
		return false
	}
	caps, _, _ := strings.Cut(m[4], "\x00") // o git não lê além de um segundo NUL
	p.caps = append(p.caps, strings.Fields(caps)...)
	p.Updates = append(p.Updates, Update{Old: m[1], New: m[2], Ref: m[3]})
	return true
}

// has diz se o pedido traz a capacidade, sozinha ou com um valor ("nome=1"), como
// o git a reconhece.
func (p Push) has(name string) bool {
	return slices.ContainsFunc(p.caps, func(c string) bool { return c == name || strings.HasPrefix(c, name+"=") })
}

// safeOptions são as opções que passam onde o push é restrito. ci.skip só faz o que o agente
// já consegue com "[skip ci]" no commit. ci.variable e ci.input ficam de fora:
// mudam um pipeline cuja configuração pode não estar no branch dele.
var safeOptions = []string{"ci.skip"}

// Unsafe são os nomes das opções que não passam numa tarefa nem com a conta de
// um time: podem abrir ou aceitar um MR por fora da plataforma. A comparação é
// com a opção inteira, sem ajeitar nada: cada servidor lê o nome do seu jeito (o
// GitLab ignora pontos e espaços em volta), e uma grafia nova não pode escapar.
func (p Push) Unsafe() []string {
	return names(slices.DeleteFunc(slices.Clone(p.Options), func(o string) bool { return slices.Contains(safeOptions, o) }))
}

// names são os nomes das opções, sem repetir e com o que não se vê escrito por
// extenso. Os valores ficam de fora: são textos livres.
func names(options []string) []string {
	var out []string
	for _, option := range options {
		name, _, _ := strings.Cut(option, "=")
		runes := []rune(name)
		if name = strconv.Quote(string(runes[:min(len(runes), maxOption)])); !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	return out
}

// Describe conta numa linha, para a auditoria, tudo o que Read leu: primeiro os
// branches que já existiam, que são os que um push pode estragar.
func (p Push) Describe(err error) string {
	var known, created []string
	for _, u := range p.Updates {
		line := fmt.Sprintf("%s %s..%s", strings.TrimPrefix(u.Ref, "refs/heads/"), commit(u.Old), commit(u.New))
		if commit(u.Old) == none {
			created = append(created, line)
		} else {
			known = append(known, line)
		}
	}
	out := strings.Join(append(known, created...), ", ")
	switch {
	case errors.Is(err, ErrTooLong):
		out += " (lista cortada: o push tem mais do que se registra)"
	case err != nil:
		out += " (não foi possível ler todo o pedido)"
	}
	if options := names(p.Options); len(options) > 0 {
		out += " opções: " + strings.Join(options, ", ")
	}
	return strings.TrimSpace(out)
}

const none = "nenhum"

// commit é o id; zeros são um branch que não existia ou foi apagado.
func commit(id string) string {
	if strings.Trim(id, "0") == "" {
		return none
	}
	return id
}

// Refuse monta a resposta que recusa o push inteiro, no formato em que o git a
// mostra a quem o fez. Falso se o pedido não aceita esse formato.
func (p Push) Refuse(message string) (string, bool) {
	status := slices.ContainsFunc(p.caps, func(c string) bool { return strings.HasPrefix(c, "report-status") })
	if !status || len(p.Updates) == 0 {
		return "", false
	}
	report := pkt("unpack ok\n")
	for _, u := range p.Updates {
		report += pkt("ng " + u.Ref + " " + message + "\n")
	}
	report += flush
	if !p.has("side-band-64k") {
		return report, true
	}
	var out strings.Builder
	for part := range slices.Chunk([]byte(report), maxBand) {
		out.WriteString(pkt("\x01" + string(part)))
	}
	return out.String() + flush, true
}

const flush = "0000"

func pkt(line string) string { return fmt.Sprintf("%04x%s", len(line)+4, line) }
