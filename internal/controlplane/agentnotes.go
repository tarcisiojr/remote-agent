package controlplane

import (
	"context"
	"fmt"
	"strings"
	"unicode/utf8"
)

// Limites do que o agente conta e pergunta à pessoa.
const (
	MaxProgress        = 200
	MaxQuestion        = 1000
	MaxQuestionOptions = 6
	maxQuestionOption  = 100
	maxAuditDetail     = 200
)

// Ações da auditoria registradas pelas ferramentas do agente.
const (
	AuditProgress = "agent.progress"
	AuditAsk      = "agent.ask"
)

// Question é uma decisão que o agente pede à pessoa.
type Question struct {
	Text    string
	Options []string
}

// Markdown escreve a pergunta para um comentário, com as opções numeradas.
func (q Question) Markdown() string {
	var b strings.Builder
	b.WriteString(q.Text)
	for i, o := range q.Options {
		if i == 0 {
			b.WriteString("\n")
		}
		fmt.Fprintf(&b, "\n%d. %s", i+1, o)
	}
	return b.String()
}

// AgentProgress registra na atividade da sandbox o andamento que o agente conta.
func (s *Service) AgentProgress(ctx context.Context, sandboxID, text string) error {
	_, owner, err := s.AgentSandbox(ctx, sandboxID)
	if err != nil {
		return err
	}
	text = strings.Join(strings.Fields(text), " ")
	if err := checkNote(text, MaxProgress, "o andamento"); err != nil {
		return err
	}
	s.Audit(ctx, owner, AuditProgress, sandboxID, text)
	return nil
}

// AgentAsk confere e registra uma pergunta do agente à pessoa.
func (s *Service) AgentAsk(ctx context.Context, sandboxID string, q Question) (Question, error) {
	_, owner, err := s.AgentSandbox(ctx, sandboxID)
	if err != nil {
		return Question{}, err
	}
	q.Text = strings.TrimSpace(q.Text)
	if err := checkNote(q.Text, MaxQuestion, "a pergunta"); err != nil {
		return Question{}, err
	}
	if len(q.Options) > MaxQuestionOptions {
		return Question{}, fmt.Errorf("%w: até %d opções", ErrInvalidInput, MaxQuestionOptions)
	}
	options := make([]string, 0, len(q.Options))
	for _, o := range q.Options {
		o = strings.Join(strings.Fields(o), " ")
		if err := checkNote(o, maxQuestionOption, "cada opção"); err != nil {
			return Question{}, err
		}
		options = append(options, o)
	}
	q.Options = options
	s.Audit(ctx, owner, AuditAsk, sandboxID, auditLine(q.Text))
	return q, nil
}

// checkNote confere um texto do agente que a pessoa vai ler.
func checkNote(text string, limit int, what string) error {
	if text == "" || utf8.RuneCountInString(text) > limit || strings.ContainsFunc(text, HiddenRune) {
		return fmt.Errorf("%w: %s deve ter de 1 a %d caracteres visíveis", ErrInvalidInput, what, limit)
	}
	return nil
}

// auditLine resume um texto numa linha que cabe na auditoria.
func auditLine(text string) string {
	line := strings.Join(strings.Fields(text), " ")
	if utf8.RuneCountInString(line) <= maxAuditDetail {
		return line
	}
	return string([]rune(line)[:maxAuditDetail-1]) + "…"
}
