// Package authorship diz, no git, o que foi feito por um agente. É o único
// lugar que compõe as linhas dos commits e o rodapé dos MRs e comentários.
package authorship

import (
	"regexp"
	"slices"
	"strings"
	"unicode"

	"remote-agents/internal/protocol"
)

// Mode é quanto a pessoa participou do trabalho do agente.
type Mode string

const (
	// Assisted é o agente numa sessão que a pessoa abriu.
	Assisted Mode = "assisted"
	// Autonomous é o agente numa sessão aberta por uma automação.
	Autonomous Mode = "autonomous"
)

// O que aciona um agente autônomo.
const (
	ByIssue    = "issue"
	BySchedule = "schedule"
	ByEvent    = "event"
)

// Mark é a autoria do que sai de uma sessão. O control plane a decide pelo modo
// como a sessão começou; ela não muda se a pessoa entrar depois na conversa.
type Mark struct {
	// Agent é o nome do agente, como no catálogo.
	Agent string `json:"agent"`
	Mode  Mode   `json:"mode"`
	// TaskID é a tarefa que abriu a sandbox, também numa sessão da pessoa.
	TaskID string `json:"taskId,omitempty"`
	// Trigger e AuthorizedBy são só do modo autônomo.
	Trigger      string `json:"trigger,omitempty"`
	AuthorizedBy string `json:"authorizedBy,omitempty"`

	// requestedBy é a pessoa da sessão, quando a conta usada não é a dela.
	requestedBy string
}

// ForTeamAccount é a marca do que sai com a conta de um time: o rodapé diz a
// pedido de quem, porque no servidor o autor é o robô.
func (m Mark) ForTeamAccount(name string) Mark {
	m.requestedBy = requester(name)
	return m
}

// RequestedFooter é a linha do que a própria pessoa abre com a conta do time.
func RequestedFooter(name string) string {
	return "Aberto a pedido de " + requester(name) + "."
}

func requester(name string) string {
	if name = person(name); name == "" {
		return "uma pessoa do time"
	}
	return escape(name)
}

// Hidden vai na última linha de todo texto publicado pelo agente ou pela
// plataforma e não aparece na página. Os comentários saem com a conta do dono:
// sem ela, o agente responderia a si mesmo.
const Hidden = "<!-- remote-agents -->"

// ByAgent diz se o comentário foi publicado pela plataforma. Só vale a última
// linha inteira: a pessoa que cita o agente ("> ...") não é o agente.
func ByAgent(body string) bool {
	body = strings.TrimSpace(body)
	return body[strings.LastIndexByte(body, '\n')+1:] == Hidden
}

// unnamed é o nome de um agente ou de uma pessoa que não se conseguiu ler.
const unnamed = "agente"

// Trailers são as linhas que identificam o agente no fim da mensagem de commit.
func (m Mark) Trailers() []string {
	lines := []string{"Agent: " + m.agent(), "Agent-Mode: " + string(m.Mode)}
	if m.Mode == Autonomous {
		for _, field := range [][2]string{{"Agent-Trigger", m.Trigger}, {"Agent-Task", m.TaskID}, {"Authorized-By", person(m.AuthorizedBy)}} {
			if field[1] != "" {
				lines = append(lines, field[0]+": "+field[1])
			}
		}
	}
	for i, line := range lines {
		r := []rune(line)
		lines[i] = strings.TrimSpace(string(r[:min(len(r), protocol.MaxTrailer)]))
	}
	return lines
}

func (m Mark) agent() string {
	if name := clean(m.Agent); name != "" {
		return name
	}
	return unnamed
}

// clean deixa um nome numa linha só, sem caracteres invisíveis.
func clean(name string) string {
	return strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return ' '
		}
		return r
	}, name)), " ")
}

// person é o nome sem e-mail: há quem só tenha o e-mail no lugar do nome.
func person(name string) string {
	name, _, _ = strings.Cut(clean(name), "@")
	return name
}

// causes conta, no rodapé, o que acionou o agente.
var causes = map[string]string{
	ByIssue: "acionado por uma issue", BySchedule: "acionado por um agendamento", ByEvent: "acionado por um evento",
}

// signature é o começo do rodapé; Compose não o deixa aparecer no texto do agente.
const signature = "Agente:"

// Footer é a linha visível que diz quem fez.
func (m Mark) Footer() string {
	if m.Mode != Autonomous {
		where := ""
		if m.TaskID != "" { // o modo é a sandbox quem informa; a tarefa, não
			where = ", na sandbox de uma tarefa autônoma"
		}
		session := ", em sessão aberta pela pessoa"
		if m.requestedBy != "" {
			session = ", a pedido de " + m.requestedBy
		}
		return signature + " " + escape(m.agent()) + " (assistido)" + session + where + "."
	}
	parts := []string{signature + " " + escape(m.agent()) + " (autônomo)"}
	if cause := causes[m.Trigger]; cause != "" {
		parts = append(parts, cause)
	}
	if name := person(m.AuthorizedBy); name != "" {
		parts = append(parts, "autorizado por "+escape(name))
	}
	return strings.Join(parts, ", ") + "."
}

// markdown são os caracteres que mudariam a aparência ou citariam alguém.
var markdown = regexp.MustCompile("[\\\\`*_{}\\[\\]()<>#+!|~&$^:-]")

func escape(name string) string { return markdown.ReplaceAllString(name, `\$0`) }

// Compose junta ao texto do agente o rodapé, o link da sessão e a marca
// invisível. footer e link vazios ficam de fora; a marca invisível, nunca.
func Compose(text, footer, link string) string {
	text = guard(strings.TrimSpace(text)) // também sem rodapé: ninguém o imita
	var below []string
	for _, line := range []string{footer, link} {
		if line != "" {
			below = append(below, line)
		}
	}
	blocks := []string{text, Hidden}
	if len(below) > 0 {
		blocks = []string{text, "---\n" + strings.Join(below, "\n\n"), Hidden}
	}
	return strings.Join(slices.DeleteFunc(blocks, func(b string) bool { return b == "" }), "\n\n")
}
