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
	ByReview   = "review"
	BySplit    = "split"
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

	// requestedBy é quem pediu, quando a conta usada não é a de uma pessoa.
	requestedBy string
	// drivenBy são as outras pessoas que digitaram na sandbox, como vão ao rodapé.
	drivenBy string
}

// Driven é a marca do que sai de uma sandbox que outras pessoas também conduziram: quem
// está nela tem um shell, e não dá para saber de quem foi cada comando.
func (m Mark) Driven(names []string) Mark {
	list := make([]string, len(names))
	for i, name := range names {
		list[i] = escape(DriverName(name))
	}
	m.drivenBy = strings.Join(list, ", ")
	if last := len(list) - 1; last > 0 {
		m.drivenBy = strings.Join(list[:last], ", ") + " e " + list[last]
	}
	return m
}

// maxDriver é o tamanho do nome de quem conduz, que cabe numa linha de commit.
const maxDriver = 60

// DriverName é o nome de quem conduz como ele sai no git: numa linha só e sem e-mail.
func DriverName(name string) string {
	r := []rune(person(name))
	if name = strings.TrimSpace(string(r[:min(len(r), maxDriver)])); name == "" {
		return "outra pessoa"
	}
	return name
}

// driven completa o rodapé com quem mais conduziu.
func (m Mark) driven() string {
	if m.drivenBy == "" {
		return ""
	}
	return ", conduzida também por " + m.drivenBy
}

// ForTeamAccount é a marca do que sai com a conta de um time: ela diz a pedido
// de quem, porque no servidor o autor é o robô. Num trabalho autônomo que
// ninguém pediu na hora (name vazio), basta quem o autorizou.
func (m Mark) ForTeamAccount(name string) Mark {
	if m.requestedBy = person(name); m.requestedBy == "" && (m.Mode != Autonomous || person(m.AuthorizedBy) == "") {
		m.requestedBy = someone
	}
	return m
}

// AskedBy é a marca do que o agente fez sozinho e a pessoa mandou publicar.
func (m Mark) AskedBy(name string) Mark {
	m.requestedBy = person(name)
	return m
}

// RequestedFooter é a linha do que a própria pessoa abre com a conta do time.
func RequestedFooter(name string) string {
	return "Aberto a pedido de " + requester(name) + "."
}

// PublishedFooter é a linha do que a própria pessoa publica com a conta do time.
func PublishedFooter(name string) string {
	return "Publicado a pedido de " + requester(name) + "."
}

// someone é quem pediu, quando não se sabe o nome.
const someone = "uma pessoa do time"

func requester(name string) string {
	if name = person(name); name == "" {
		return someone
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
		for _, field := range [][2]string{{"Agent-Trigger", m.Trigger}, {"Agent-Task", m.TaskID}, {"Authorized-By", person(m.AuthorizedBy)}, {"Requested-By", m.requestedBy}} {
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
	ByReview: "acionado por um pedido de revisão", BySplit: "parte de uma tarefa dividida",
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
			session = ", a pedido de " + escape(m.requestedBy)
		}
		return signature + " " + escape(m.agent()) + " (assistido)" + session + where + m.driven() + "."
	}
	parts := []string{signature + " " + escape(m.agent()) + " (autônomo)"}
	if cause := causes[m.Trigger]; cause != "" {
		parts = append(parts, cause)
	}
	if m.requestedBy != "" {
		parts = append(parts, "a pedido de "+escape(m.requestedBy))
	}
	if name := person(m.AuthorizedBy); name != "" {
		parts = append(parts, "autorizado por "+escape(name))
	}
	return strings.Join(parts, ", ") + m.driven() + "."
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
