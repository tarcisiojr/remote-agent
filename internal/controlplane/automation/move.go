package automation

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/protocol"
)

const (
	maxMoveReason = 500
	// movedSession é o nome da sessão que continua o trabalho fora de uma tarefa.
	movedSession = "continua"
)

// MoveSandbox atende o agente que precisa de mais recursos: a plataforma leva o
// workspace e a conversa para uma sandbox do blueprint pedido e, quando ela
// sobe, abre a sessão que continua o trabalho. Uma tarefa passa a apontar para
// a sandbox nova, e a issue fica sabendo. Se a troca falhar, o agente volta à
// sandbox anterior, avisado do motivo. session é a sessão que pediu, como o agente a informa.
func (a *Service) MoveSandbox(ctx context.Context, sandboxID, session, blueprintID, reason string) (cp.Sandbox, error) {
	reason = strings.TrimSpace(reason)
	if reason == "" || utf8.RuneCountInString(reason) > maxMoveReason || strings.ContainsFunc(reason, isControl) {
		return cp.Sandbox{}, fmt.Errorf("%w: diga em até %d caracteres por que a sandbox atual não basta", cp.ErrInvalidInput, maxMoveReason)
	}
	sb, owner, err := a.svc.AgentSandbox(ctx, sandboxID)
	if err != nil {
		return cp.Sandbox{}, err
	}
	if err := a.checkGrowth(ctx, owner, sb, blueprintID); err != nil {
		return cp.Sandbox{}, err
	}
	task, hasTask := a.sandboxTask(ctx, sb)
	// Fora das tarefas, o agentd da sandbox nova retoma a conversa na mesma sessão.
	return a.svc.MoveSandbox(ctx, owner, sb.ID, blueprintID, !hasTask, func(ctx context.Context, moved cp.Sandbox, err error) {
		if _, refused := errors.AsType[*cp.MoveRefusedError](err); refused && sb.State == cp.StateRunning {
			a.stayed(ctx, sb, task, hasTask, session, err)
			return
		}
		target := moved
		if err != nil {
			target, err = a.backToOld(ctx, owner, sb, err)
		}
		a.continueMoved(ctx, owner, sb, target, task, hasTask, reason, err)
	})
}

// checkGrowth só aceita um blueprint que dê mais do que a sandbox já tem.
func (a *Service) checkGrowth(ctx context.Context, owner cp.User, sb cp.Sandbox, blueprintID string) error {
	current, err := a.blueprints.ByID(ctx, sb.Blueprint)
	if err != nil {
		return err
	}
	next, err := a.blueprints.Choose(ctx, owner, blueprintID, sb.RepoURL)
	if err != nil {
		return err
	}
	have, err := a.svc.BlueprintResources(ctx, sb.TeamID, current, sb.Size)
	if err != nil {
		return err
	}
	policy, err := a.svc.PolicyFor(ctx, sb.TeamID)
	if err != nil {
		return err
	}
	would, err := a.svc.BlueprintResources(ctx, sb.TeamID, next, policy.MovedSize(next, sb.Size))
	if err != nil {
		return err
	}
	if !have.Grows(would) {
		return fmt.Errorf("%w: %s não tem mais recursos que o blueprint atual (%s); escolha um maior em list_blueprints", cp.ErrInvalidInput, next.Name, current.Name)
	}
	return nil
}

// sandboxTask acha a tarefa que roda na sandbox, se houver.
func (a *Service) sandboxTask(ctx context.Context, sb cp.Sandbox) (cp.Task, bool) {
	tasks, err := a.store.ListTasks(ctx, sb.OwnerID)
	if err != nil {
		a.log.Warn("não foi possível ler as tarefas da sandbox", "sandbox", sb.ID, "erro", err)
		return cp.Task{}, false
	}
	for _, t := range tasks {
		if t.SandboxID == sb.ID {
			return t, true
		}
	}
	return cp.Task{}, false
}

// backToOld religa a sandbox anterior quando a nova não subiu.
func (a *Service) backToOld(ctx context.Context, owner cp.User, old cp.Sandbox, moveErr error) (cp.Sandbox, error) {
	a.log.Warn("a troca de sandbox falhou; voltando à anterior", "sandbox", old.ID, "erro", moveErr)
	if _, err := a.svc.Resume(ctx, owner, old.ID); err != nil {
		return old, errors.Join(moveErr, err)
	}
	return old, moveErr
}

// stayed avisa o agente de que a troca nem começou. A sandbox não parou, e a sessão dele, a da
// tarefa inclusive, segue aberta: não há o que religar, nem sessão a abrir. O agente parou à
// espera da troca: se o aviso não chega, a tarefa termina, ou o dono fica sabendo.
func (a *Service) stayed(ctx context.Context, sb cp.Sandbox, task cp.Task, hasTask bool, session string, moveErr error) {
	a.log.Warn("a troca de sandbox não começou", "sandbox", sb.ID, "erro", moveErr)
	err := a.tellStayed(ctx, sb, task, hasTask, session, moveErr)
	if err == nil {
		return
	}
	a.log.Error("não foi possível avisar o agente da troca que não começou", "sandbox", sb.ID, "erro", err)
	// Outra sessão da sandbox também pode pedir a troca, e a tarefa não parou por isso.
	if hasTask && (session == "" || session == sessionName(task)) {
		defer a.lockTask(task.ID)()
		now, getErr := a.store.GetTask(ctx, task.ID)
		if getErr != nil {
			now = task
		}
		if now.State == cp.TaskRunning && now.SandboxID == sb.ID {
			_ = a.fail(ctx, now, sb.ID, fmt.Errorf("a troca de sandbox não começou: %w; e não deu para avisar o agente: %w", moveErr, err))
			return
		}
	}
	a.svc.NotifyMoveRefused(ctx, sb, moveErr)
}

// tellStayed acha a sessão que pediu a troca e escreve nela.
func (a *Service) tellStayed(ctx context.Context, sb cp.Sandbox, task cp.Task, hasTask bool, session string, moveErr error) error {
	if err := a.waitReady(ctx, sb.ID); err != nil { // a conexão com ela pode ter caído
		return err
	}
	live, _, err := a.svc.Live(ctx, sb.ID)
	if err != nil {
		return err
	}
	open := func(name string) bool {
		return slices.ContainsFunc(live.Sessions, func(s protocol.SessionInfo) bool { return s.Name == name })
	}
	if !open(session) && hasTask {
		session = sessionName(task)
	}
	if !open(session) && len(live.Sessions) == 1 {
		session = live.Sessions[0].Name
	}
	if !open(session) {
		// Com várias, digitar na errada atrapalharia outro trabalho.
		return errors.New("não dá para saber que sessão pediu a troca")
	}
	a.settle(ctx)
	return a.sessions.SendInput(ctx, sb.ID, session, oneLine(movedPrompt(sb, sb, moveErr)))
}

// oneLine junta as linhas: na sessão, uma quebra enviaria o texto pela metade.
func oneLine(text string) string { return strings.Join(strings.Fields(text), " ") }

// continueMoved abre, na sandbox que ficou, a sessão que segue a conversa.
func (a *Service) continueMoved(ctx context.Context, owner cp.User, old, target cp.Sandbox, task cp.Task, hasTask bool, reason string, moveErr error) {
	prompt := movedPrompt(old, target, moveErr)
	if noRunningRoom(moveErr) { // outra sandbox tomou a vaga da anterior
		task.How = cp.AskedToGoOn
		if !hasTask || !a.waits(ctx, task, prompt, moveErr) {
			a.log.Warn("sem vaga para religar a sandbox anterior", "sandbox", old.ID)
			a.svc.NotifyMoveStuck(ctx, old, moveErr)
		}
		return
	}
	if err := a.waitReady(ctx, target.ID); err != nil {
		a.log.Error("a sandbox da troca não ficou pronta", "sandbox", target.ID, "erro", err)
		if hasTask {
			_ = a.fail(ctx, task, target.ID, err)
		}
		return
	}
	if hasTask {
		a.continueTask(ctx, owner, task, target, reason, prompt, moveErr)
		return
	}
	if moveErr == nil {
		return // o agentd da sandbox nova já continuou a conversa
	}
	if err := a.tellMoveFailed(ctx, target, prompt); err != nil {
		a.log.Error("não foi possível avisar o agente da troca que falhou", "sandbox", target.ID, "erro", err)
	}
}

// tellMoveFailed avisa o agente na sandbox anterior, que voltou. O agentd dela
// reabre as sessões guardadas: com uma só, o aviso vai nela, sem abrir outra
// sessão sobre a mesma conversa. Com várias, não há como saber qual pediu a
// troca, e uma sessão nova continua a conversa mais recente.
func (a *Service) tellMoveFailed(ctx context.Context, sb cp.Sandbox, prompt string) error {
	live, _, err := a.svc.Live(ctx, sb.ID)
	if err != nil {
		return err
	}
	if len(live.Sessions) == 1 {
		a.settle(ctx)
		return a.sessions.SendInput(ctx, sb.ID, live.Sessions[0].Name, oneLine(prompt))
	}
	// O agente que não sabe continuar recebe o aviso da troca numa conversa nova.
	cmd, err := a.svc.ContinueCommand(ctx, sb, prompt)
	if err != nil {
		return err
	}
	_, err = a.svc.OpenSession(ctx, a.sessions, sb, cp.SessionRequest{Name: movedSession, Launch: cmd, Mark: a.svc.SessionMark(ctx, sb, movedSession)})
	return err
}

// continueTask retoma a conversa da tarefa e avisa na issue.
func (a *Service) continueTask(ctx context.Context, owner cp.User, task cp.Task, target cp.Sandbox, reason, prompt string, moveErr error) {
	defer a.lockTask(task.ID)()
	t, err := a.store.GetTrigger(ctx, task.TriggerID)
	if err != nil {
		_ = a.fail(ctx, task, target.ID, err)
		return
	}
	session := sessionName(task)
	cmd, err := a.taskCommand(ctx, t, task, target, true, prompt)
	if err == nil {
		_, err = a.svc.OpenSession(ctx, a.sessions, target, cp.SessionRequest{Name: session, Launch: cmd, Mark: a.svc.TaskMark(ctx, t, task, owner)})
	}
	if err != nil {
		_ = a.fail(ctx, task, target.ID, fmt.Errorf("abrindo a sessão na sandbox nova: %w", err))
		return
	}
	if err := a.store.UpdateTask(ctx, task.ID, target.ID, session, cp.TaskRunning, ""); err != nil {
		a.log.Error("não foi possível apontar a tarefa para a sandbox nova", "tarefa", task.ID, "erro", err)
	}
	if moveErr == nil {
		a.svc.Audit(ctx, owner, "task.move_sandbox", task.ID, "sandbox="+target.ID)
		task.SandboxID, task.Session = target.ID, session
		a.tellMoved(ctx, t, task, reason)
	}
}

// tellMoved conta na issue por que o trabalho mudou de lugar e onde acompanhar.
func (a *Service) tellMoved(ctx context.Context, t cp.Trigger, task cp.Task, reason string) {
	if task.IssueIID == 0 || a.client(t) == nil {
		return
	}
	account, err := a.accounts.TriggerAccount(ctx, t)
	if err != nil {
		return
	}
	text := "Continuei o trabalho numa sandbox com mais recursos. Motivo: " + reason
	text = a.signed(ctx, t, account, a.noticeMark(ctx, t, task), text, SessionLink(a.PublicURL, task.SandboxID))
	err = a.client(t).CommentIssue(ctx, account.BaseURL, account.Token, task.Project, task.IssueIID, text)
	a.commentFailed(ctx, t, account, err)
}

// movedPrompt é a primeira mensagem depois da troca.
func movedPrompt(old, target cp.Sandbox, moveErr error) string {
	if moveErr != nil {
		return "A troca de sandbox falhou (" + moveErr.Error() + "). Você continua na mesma sandbox, com os mesmos recursos. " +
			"Siga de onde parou; se não houver como, explique o que falta."
	}
	return "Você está numa sandbox nova (" + target.ID + "), com o blueprint " + target.Blueprint + ", no lugar de " + old.ID +
		". O workspace e esta conversa vieram junto. Confira o que estava em andamento e siga de onde parou."
}

func isControl(r rune) bool { return r < 0x20 || r == 0x7f }
