package automation

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/scm"
)

// Limites do texto de uma issue entregue ao agente.
const (
	maxTicketBody    = 20000
	maxTicketComment = 4000
)

// Ticket é a issue que abriu a sandbox, como o agente a lê. Instructs diz se
// quem escreveu pode dar instruções ao agente: o dono do gatilho ou quem ele
// liberou. Num repositório público, qualquer um comenta.
type Ticket struct {
	Project         string          `json:"project"`
	Number          int             `json:"number"`
	Title           string          `json:"title"`
	Body            string          `json:"body"`
	State           string          `json:"state"`
	Labels          []string        `json:"labels"`
	URL             string          `json:"url"`
	Author          string          `json:"author"`
	AuthorInstructs bool            `json:"authorInstructs"`
	Comments        []TicketComment `json:"comments"`
}

// TicketComment é um comentário da issue.
type TicketComment struct {
	Author    string    `json:"author"`
	Instructs bool      `json:"instructs"`
	Body      string    `json:"body"`
	CreatedAt time.Time `json:"createdAt,omitzero"`
}

// ReadIssue lê a issue que abriu a sandbox, com a conta do dono. Só lê: não
// conta no limite de ações na issue nem vai para a auditoria.
func (a *Service) ReadIssue(ctx context.Context, sandboxID string) (Ticket, error) {
	task, t, account, err := a.issueAccess(ctx, sandboxID)
	if err != nil {
		return Ticket{}, err
	}
	issue, err := a.client(t).GetIssue(ctx, account.BaseURL, account.Token, task.Project, task.IssueIID)
	if errors.Is(err, scm.ErrUnauthorized) {
		return Ticket{}, fmt.Errorf("%w: o token da pessoa não permite ler a issue; peça a ela para incluir %s e conectar de novo em Configurações", cp.ErrConflict, needIssues)
	}
	if err != nil {
		return Ticket{}, fmt.Errorf("%w: %s", cp.ErrConflict, err)
	}
	out := Ticket{
		Project: task.Project, Number: task.IssueIID, Title: issue.Title, Body: clip(issue.Body, maxTicketBody),
		State: issue.State, Labels: issue.Labels, URL: issue.URL, Author: issue.Author,
		AuthorInstructs: canCommand(t, account.Username, issue.Author), Comments: []TicketComment{},
	}
	for _, c := range issue.Comments {
		out.Comments = append(out.Comments, TicketComment{
			Author: c.Author, Instructs: canCommand(t, account.Username, c.Author), Body: clip(c.Body, maxTicketComment), CreatedAt: c.CreatedAt,
		})
	}
	return out, nil
}

// clip corta um texto longo, avisando que há mais.
func clip(text string, limit int) string {
	text = strings.TrimSpace(text)
	if utf8.RuneCountInString(text) <= limit {
		return text
	}
	return string([]rune(text)[:limit]) + "\n[…cortado; o texto completo está na issue]"
}
