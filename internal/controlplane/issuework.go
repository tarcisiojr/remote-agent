package controlplane

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"remote-agents/internal/controlplane/scm"
)

const (
	maxIssueComment = 20000
	// maxIssueActions contém um agente que mexa na issue sem parar.
	maxIssueActions = 30
)

// IssueTask devolve a tarefa de issue que abriu a sandbox.
func (a *Automation) IssueTask(ctx context.Context, sandboxID string) (Task, error) {
	sb, err := a.store.GetSandbox(ctx, sandboxID)
	if err != nil {
		return Task{}, err
	}
	tasks, err := a.store.ListTasks(ctx, sb.OwnerID)
	if err != nil {
		return Task{}, err
	}
	for _, t := range tasks {
		if t.SandboxID == sandboxID && t.IssueIID > 0 {
			return t, nil
		}
	}
	return Task{}, fmt.Errorf("%w: esta sandbox não foi aberta por uma issue", ErrNotFound)
}

// CommentIssue publica um comentário do agente na issue que abriu a sandbox, com
// a conta do dono. O agente não escolhe a issue: só a da própria tarefa.
func (a *Automation) CommentIssue(ctx context.Context, sandboxID, text string) (Task, error) {
	text = strings.TrimSpace(text)
	if text == "" || utf8.RuneCountInString(text) > maxIssueComment {
		return Task{}, fmt.Errorf("%w: o comentário deve ter até %d caracteres", ErrInvalidInput, maxIssueComment)
	}
	// O comentário sai com a conta do dono: com o prefixo, o agente comandaria a si mesmo.
	if strings.HasPrefix(text, AgentCommandPrefix) {
		return Task{}, fmt.Errorf("%w: o comentário não pode começar com %s", ErrInvalidInput, AgentCommandPrefix)
	}
	return a.onIssue(ctx, sandboxID, "task.comment", "", func(c MRClient, cred GitCredential, task Task) error {
		return c.CommentIssue(ctx, cred.BaseURL, cred.Token, task.Project, task.IssueIID, text)
	})
}

// UpdateIssue muda o estado e as labels da issue que abriu a sandbox.
func (a *Automation) UpdateIssue(ctx context.Context, sandboxID string, change scm.IssueChange) (Task, error) {
	if change.State == "" && len(change.AddLabels)+len(change.RemoveLabels) == 0 {
		return Task{}, fmt.Errorf("%w: informe o estado ou as labels", ErrInvalidInput)
	}
	if change.State != "" && change.State != scm.IssueOpen && change.State != scm.IssueClosed {
		return Task{}, fmt.Errorf("%w: o estado deve ser open ou closed", ErrInvalidInput)
	}
	for _, label := range slices.Concat(change.AddLabels, change.RemoveLabels) {
		if !labelPattern.MatchString(label) {
			return Task{}, fmt.Errorf("%w: label inválida: %q", ErrInvalidInput, label)
		}
	}
	detail := fmt.Sprintf(" estado=%s +%v -%v", change.State, change.AddLabels, change.RemoveLabels)
	return a.onIssue(ctx, sandboxID, "task.issue", detail, func(c MRClient, cred GitCredential, task Task) error {
		return c.UpdateIssue(ctx, cred.BaseURL, cred.Token, task.Project, task.IssueIID, change)
	})
}

// onIssue age na issue da tarefa com a conta do dono e registra na auditoria.
func (a *Automation) onIssue(ctx context.Context, sandboxID, action, detail string, do func(MRClient, GitCredential, Task) error) (Task, error) {
	task, err := a.IssueTask(ctx, sandboxID)
	if err != nil {
		return Task{}, err
	}
	t, err := a.store.GetTrigger(ctx, task.TriggerID)
	if err != nil {
		return Task{}, err
	}
	cred, _, ok, err := a.accounts.Account(ctx, t.Provider, task.OwnerID)
	if err != nil {
		return Task{}, err
	}
	if !ok {
		return Task{}, fmt.Errorf("%w: a conta da pessoa não está mais conectada", ErrConflict)
	}
	if !a.countIssueAction(task.ID) {
		return Task{}, fmt.Errorf("%w: limite de %d ações na issue por tarefa", ErrConflict, maxIssueActions)
	}
	err = do(a.clients[t.Provider], cred, task)
	if errors.Is(err, scm.ErrUnauthorized) {
		return Task{}, fmt.Errorf("%w: o token da pessoa não permite mexer em issues; peça a ela para incluir a permissão Issues (leitura e escrita) e conectar de novo em Configurações", ErrConflict)
	}
	if err != nil {
		return Task{}, fmt.Errorf("%w: %s", ErrConflict, err)
	}
	if owner, err := a.store.GetUser(ctx, task.OwnerID); err == nil {
		a.svc.Audit(ctx, owner, action, task.ID, fmt.Sprintf("%s#%d%s", task.Project, task.IssueIID, detail))
	}
	return task, nil
}

func (a *Automation) countIssueAction(taskID string) bool {
	a.events.Lock()
	defer a.events.Unlock()
	if a.issueActions == nil {
		a.issueActions = map[string]int{}
	}
	a.issueActions[taskID]++
	return a.issueActions[taskID] <= maxIssueActions
}
