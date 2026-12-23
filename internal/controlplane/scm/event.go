package scm

import (
	"slices"
	"strings"
	"time"
)

// IssueEvent é uma issue aberta ou que mudou de labels.
type IssueEvent struct {
	Project     string
	IID         int
	Title       string
	Description string
	URL         string
	// Opened indica que a issue acabou de ser aberta ou reaberta.
	Opened bool
	// Labels são as que este evento trouxe: todas, se a issue foi aberta, ou só
	// as que entraram agora.
	Labels []string
	Author string // quem abriu a issue ou pôs a label
	Opener string // quem escreveu a issue; vazio se o evento não diz
	// Entered são os IDs das colunas em que o cartão pode ter entrado com este
	// evento, nos servidores em que ele diz isso.
	Entered []string
}

// HasLabel informa se o evento trouxe a label (sem diferenciar maiúsculas).
func (e IssueEvent) HasLabel(label string) bool {
	return slices.ContainsFunc(e.Labels, func(l string) bool { return strings.EqualFold(l, label) })
}

// NoteEvent é um comentário num pedido de revisão ou, com IssueIID, numa issue.
type NoteEvent struct {
	Project  string
	MRIID    int
	IssueIID int
	// Os quatro seguintes são da issue.
	Title, Description, URL, Opener string
	// Branch é a origem do pedido; vazio se o evento não traz.
	Branch string
	// Fork indica que a origem é outro repositório.
	Fork     bool
	Author   string
	Body     string
	Location string    // "arquivo:linha" nos comentários de revisão
	At       time.Time // quando foi escrito; zero se o evento não diz
}

// CloseEvent é um pedido de revisão fechado, com ou sem merge.
type CloseEvent struct {
	Project string
	MRIID   int
	URL     string
	Branch  string // vazio quando a origem é outro repositório
	Merged  bool
	Author  string // quem fechou
}
