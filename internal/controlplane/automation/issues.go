package automation

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	cp "remote-agents/internal/controlplane"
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
// a conta do dono. O agente não escolhe a issue: só a da própria tarefa.
func (a *Service) CommentIssue(ctx context.Context, sandboxID, text string) (cp.Task, error) {
	text = strings.TrimSpace(text)
	if text == "" || utf8.RuneCountInString(text) > maxIssueComment {
		return cp.Task{}, fmt.Errorf("%w: o comentário deve ter até %d caracteres", cp.ErrInvalidInput, maxIssueComment)
	}
	return a.onIssue(ctx, sandboxID, "task.comment", "", func(c scm.Client, cred cp.GitCredential, task cp.Task) error {
		return c.CommentIssue(ctx, cred.BaseURL, cred.Token, task.Project, task.IssueIID, signed(text))
	})
}

// UpdateIssue muda o estado e as labels da issue que abriu a sandbox.
func (a *Service) UpdateIssue(ctx context.Context, sandboxID string, change scm.IssueChange) (cp.Task, error) {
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
	return a.onIssue(ctx, sandboxID, "task.issue", detail, func(c scm.Client, cred cp.GitCredential, task cp.Task) error {
		return c.UpdateIssue(ctx, cred.BaseURL, cred.Token, task.Project, task.IssueIID, change)
	})
}

// onIssue age na issue da tarefa com a conta do dono e registra na auditoria.
func (a *Service) onIssue(ctx context.Context, sandboxID, action, detail string, do func(scm.Client, cp.GitCredential, cp.Task) error) (cp.Task, error) {
	task, err := a.IssueTask(ctx, sandboxID)
	if err != nil {
		return cp.Task{}, err
	}
	t, err := a.store.GetTrigger(ctx, task.TriggerID)
	if err != nil {
		return cp.Task{}, err
	}
	cred, _, ok, err := a.accounts.Account(ctx, t.Provider, task.OwnerID)
	if err != nil {
		return cp.Task{}, err
	}
	if !ok {
		return cp.Task{}, fmt.Errorf("%w: a conta da pessoa não está mais conectada", cp.ErrConflict)
	}
	if !a.countIssueAction(task.ID) {
		return cp.Task{}, fmt.Errorf("%w: limite de %d ações na issue por tarefa", cp.ErrConflict, maxIssueActions)
	}
	err = do(a.client(t), cred, task)
	if errors.Is(err, scm.ErrUnauthorized) {
		return cp.Task{}, fmt.Errorf("%w: o token da pessoa não permite mexer em issues; peça a ela para incluir a permissão Issues (leitura e escrita) e conectar de novo em Configurações", cp.ErrConflict)
	}
	if err != nil {
		return cp.Task{}, fmt.Errorf("%w: %s", cp.ErrConflict, err)
	}
	if owner, err := a.store.GetUser(ctx, task.OwnerID); err == nil {
		a.svc.Audit(ctx, owner, action, task.ID, fmt.Sprintf("%s#%d%s", task.Project, task.IssueIID, detail))
	}
	return task, nil
}

func (a *Service) countIssueAction(taskID string) bool {
	a.events.Lock()
	defer a.events.Unlock()
	if a.issueActions == nil {
		a.issueActions = map[string]int{}
	}
	a.issueActions[taskID]++
	return a.issueActions[taskID] <= maxIssueActions
}
