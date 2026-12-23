package automation

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/authorship"
	"remote-agents/internal/controlplane/scm"
)

const (
	maxIssueComment = 20000
	// maxIssueActions contém um agente que mexa na issue sem parar.
	maxIssueActions = 30
)

// client é a API do servidor do gatilho.
func (a *Service) client(t cp.Trigger) scm.Client {
	p, _ := a.scm.ByID(t.Provider)
	return p.Client
}

// IssueTask devolve a tarefa de issue que abriu a sandbox.
func (a *Service) IssueTask(ctx context.Context, sandboxID string) (cp.Task, error) {
	sb, err := a.store.GetSandbox(ctx, sandboxID)
	if err != nil {
		return cp.Task{}, err
	}
	tasks, err := a.store.ListTasks(ctx, sb.OwnerID)
	if err != nil {
		return cp.Task{}, err
	}
	for _, t := range tasks {
		if t.SandboxID == sandboxID && t.IssueIID > 0 {
			return t, nil
		}
	}
	return cp.Task{}, fmt.Errorf("%w: esta sandbox não foi aberta por uma issue", cp.ErrNotFound)
}

// CommentIssue publica um comentário do agente na issue que abriu a sandbox, com
// a conta do gatilho. O agente não escolhe a issue: só a da própria tarefa.
func (a *Service) CommentIssue(ctx context.Context, sandboxID, session, text string) (cp.Task, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return cp.Task{}, fmt.Errorf("%w: escreva o comentário", cp.ErrInvalidInput)
	}
	if utf8.RuneCountInString(text) > maxIssueComment {
		return cp.Task{}, commentTooLong(maxIssueComment)
	}
	return a.onIssue(ctx, sandboxID, session, "task.comment", "", needIssues, func(c issueCall) error {
		full := a.signed(ctx, c.trigger, c.account, c.mark, text, "")
		if over := utf8.RuneCountInString(full) - maxIssueComment; over > 0 {
			return commentTooLong(utf8.RuneCountInString(text) - over)
		}
		return c.client.CommentIssue(ctx, c.account.BaseURL, c.account.Token, c.task.Project, c.task.IssueIID, full)
	})
}

// commentTooLong diz quanto cabe, já descontado o rodapé.
func commentTooLong(limit int) error {
	return fmt.Errorf("%w: o comentário deve ter até %d caracteres", cp.ErrInvalidInput, limit)
}

// UpdateIssue muda o estado e as labels da issue que abriu a sandbox.
func (a *Service) UpdateIssue(ctx context.Context, sandboxID, session string, change scm.IssueChange) (cp.Task, error) {
	if change.State == "" && len(change.AddLabels)+len(change.RemoveLabels) == 0 {
		return cp.Task{}, fmt.Errorf("%w: informe o estado ou as labels", cp.ErrInvalidInput)
	}
	if change.State != "" && change.State != scm.IssueOpen && change.State != scm.IssueClosed {
		return cp.Task{}, fmt.Errorf("%w: o estado deve ser open ou closed", cp.ErrInvalidInput)
	}
	for _, label := range slices.Concat(change.AddLabels, change.RemoveLabels) {
		if !labelPattern.MatchString(label) {
			return cp.Task{}, fmt.Errorf("%w: label inválida: %q", cp.ErrInvalidInput, label)
		}
	}
	detail := fmt.Sprintf(" estado=%s +%v -%v", change.State, change.AddLabels, change.RemoveLabels)
	return a.onIssue(ctx, sandboxID, session, "task.issue", detail, needIssues, func(c issueCall) error {
		return a.ownMove(ctx, c, func() error {
			return c.client.UpdateIssue(ctx, c.account.BaseURL, c.account.Token, c.task.Project, c.task.IssueIID, change)
		})
	})
}

// maxColumn limita o nome de uma coluna de quadro.
const maxColumn = 100

// MoveIssue põe o cartão da issue que abriu a sandbox na coluna dos quadros do
// projeto e devolve os quadros onde ele mudou.
func (a *Service) MoveIssue(ctx context.Context, sandboxID, session, column string) (cp.Task, []string, error) {
	column = strings.TrimSpace(column)
	if column == "" || utf8.RuneCountInString(column) > maxColumn || strings.ContainsFunc(column, unicode.IsControl) {
		return cp.Task{}, nil, fmt.Errorf("%w: informe a coluna, com até %d caracteres", cp.ErrInvalidInput, maxColumn)
	}
	var moved []string
	task, err := a.onIssue(ctx, sandboxID, session, "task.move", " coluna="+column, needBoards, func(c issueCall) error {
		return a.ownMove(ctx, c, func() (err error) {
			moved, err = c.client.MoveIssue(ctx, c.account.BaseURL, c.account.Token, c.task.Project, c.task.IssueIID, column)
			return err
		})
	})
	return task, moved, err
}

// O que falta ao token, dito ao agente quando o servidor recusa a ação.
const (
	needIssues = "a permissão Issues (leitura e escrita)"
	needBoards = "acesso aos quadros (no GitHub, o escopo project de um token clássico ou a permissão Projects da organização; no GitLab, o escopo api)"
)

// tokenRefused explica ao agente que o token da conta não permite a ação, e
// quem pode resolver.
func tokenRefused(account cp.GitAccount, what, need string) error {
	if account.Auth == cp.AuthInstallation {
		return fmt.Errorf("%w: a conta do time, por um GitHub App, não permite %s; quem administra o App pode dar a ele %s, e quem administra a organização aceita a mudança na instalação", cp.ErrConflict, what, need)
	}
	if account.TeamID != "" {
		return fmt.Errorf("%w: o token da conta do time não permite %s; peça a quem cuida do time para incluir %s e trocar o token em Times", cp.ErrConflict, what, need)
	}
	if account.Auth == cp.AuthOAuth {
		return fmt.Errorf("%w: a conta da pessoa não permite %s; no GitHub, peça a quem administra para dar ao App %s e instalá-lo no repositório; no GitLab, a pessoa precisa desse acesso no projeto", cp.ErrConflict, what, need)
	}
	return fmt.Errorf("%w: o token da pessoa não permite %s; peça a ela para incluir %s e conectar de novo em Configurações", cp.ErrConflict, what, need)
}

// accountStopped é o motivo de uma conta que parou durante o pedido, porque o
// servidor recusou o acesso dela; nil se foi outra coisa.
func accountStopped(err error) error {
	var missing *cp.AccountMissingError
	if errors.As(err, &missing) {
		return missing
	}
	return nil
}

// issueCall é uma ação do agente na issue da tarefa.
type issueCall struct {
	client  scm.Client
	account cp.GitAccount
	task    cp.Task
	trigger cp.Trigger
	mark    authorship.Mark // da sessão que pediu
}

// onIssue age na issue da tarefa com a conta do gatilho e registra na auditoria,
// com a autoria da sessão que pediu.
func (a *Service) onIssue(ctx context.Context, sandboxID, session, action, detail, need string, do func(issueCall) error) (cp.Task, error) {
	task, t, account, err := a.issueAccess(ctx, sandboxID)
	if err != nil {
		return cp.Task{}, err
	}
	allowed, err := a.store.CountIssueAction(ctx, task.ID, maxIssueActions)
	if err != nil {
		return cp.Task{}, err
	}
	if !allowed {
		return cp.Task{}, fmt.Errorf("%w: limite de %d ações na issue por tarefa", cp.ErrConflict, maxIssueActions)
	}
	sb, err := a.store.GetSandbox(ctx, sandboxID)
	if err != nil {
		return cp.Task{}, err
	}
	mark := a.svc.SessionMark(ctx, sb, session)
	err = do(issueCall{a.client(t), account, task, t, mark})
	if errors.Is(err, cp.ErrInvalidInput) || accountStopped(err) != nil {
		return cp.Task{}, err
	}
	if errors.Is(err, scm.ErrUnauthorized) {
		return cp.Task{}, tokenRefused(account, "esta ação", need)
	}
	if err != nil {
		return cp.Task{}, fmt.Errorf("%w: %s", cp.ErrConflict, err)
	}
	if owner, err := a.store.GetUser(ctx, task.OwnerID); err == nil {
		a.svc.Audit(ctx, owner, action, task.ID, fmt.Sprintf("%s#%d%s %s", task.Project, task.IssueIID, detail, a.svc.AuthorDetail(ctx, sandboxID, session)+cp.TeamAccountNote(account.Connection)))
	}
	return task, nil
}

// issueAccess acha a tarefa de issue da sandbox, o gatilho dela e a conta
// com que ele age.
func (a *Service) issueAccess(ctx context.Context, sandboxID string) (task cp.Task, t cp.Trigger, account cp.GitAccount, err error) {
	if task, err = a.IssueTask(ctx, sandboxID); err != nil {
		return
	}
	if t, err = a.store.GetTrigger(ctx, task.TriggerID); err != nil {
		return
	}
	if _, err = a.owner(ctx, t); err != nil {
		return
	}
	account, err = a.accounts.TriggerAccount(ctx, t)
	return
}
