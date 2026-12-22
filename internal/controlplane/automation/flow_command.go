package automation

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/scm"
	"remote-agents/internal/protocol"
)

// Este arquivo trata os cartões que as pessoas movem. No GitLab, o webhook conta
// cada movimento; no GitHub, que só avisa os quadros de organização, e por outro
// caminho, a plataforma consulta o quadro.

const (
	pollEvery = time.Minute
	// pollSlack cobre a leitura que ainda não mostra o que a plataforma acabou de
	// mover: o cartão visto depois do início da consulta fica para a próxima.
	pollSlack = 15 * time.Second
	// queueDetail é o que a tarefa mostra enquanto espera na fila do quadro.
	queueDetail = "na fila do quadro: começa sozinha, na ordem dos cartões"
)

// movement é um cartão que alguém moveu, ou a issue dele que alguém fechou.
type movement struct {
	at     scm.Card
	column string
	by     string // vazio, o servidor não disse quem foi
}

// receiveCard trata o evento de uma issue que mudou de coluna. false indica que o
// evento não moveu nada no quadro, e pode ser outra coisa.
func (a *Service) receiveCard(ctx context.Context, t cp.Trigger, ev scm.IssueEvent) (Outcome, bool, error) {
	if t.Flow == nil || len(ev.Entered) == 0 {
		return Outcome{}, false, nil
	}
	b, err := a.boardAccess(ctx, t)
	if err != nil {
		return Outcome{}, true, err
	}
	defer a.lockCard(t.ID, ev.IID)()
	card, err := a.flowCard(ctx, t.ID, ev.IID)
	if err != nil {
		return Outcome{}, true, err
	}
	// O evento pode ter demorado: vale onde o cartão está agora.
	at, err := b.card(ctx, ev.IID)
	if errors.Is(err, scm.ErrNoCard) {
		return Outcome{}, false, nil
	}
	if err != nil {
		a.log.WarnContext(ctx, "não foi possível ler o cartão do evento", "gatilho", t.ID, "erro", err)
		problem := flowProblem(err, scm.Column{})
		a.setFlowError(ctx, t, fmt.Sprintf("%s da issue #%d: %s. Mova o cartão de novo", readFailed, ev.IID, problem))
		out, _ := done("não tratado: %s", problem)
		return out, true, nil
	}
	if strings.HasPrefix(t.FlowError, readFailed) {
		a.setFlowError(ctx, t, "")
	}
	i := slices.IndexFunc(at.Columns, func(c string) bool {
		return slices.Contains(ev.Entered, c) && (c != card.Seen || at.Closed != card.Closed)
	})
	if i < 0 {
		return Outcome{}, false, nil
	}
	out, err := a.moved(ctx, b, card, movement{at, at.Columns[i], ev.Author})
	return out, err != nil || !out.unhandled, err
}

// moved decide o que o movimento de um cartão pede. Quem chama tem a trava dele.
func (a *Service) moved(ctx context.Context, b boardAccess, card cp.FlowCard, m movement) (Outcome, error) {
	flow, was := *b.trigger.Flow, card
	stage := flow.StageOf(m.column)
	if m.at.Closed {
		stage = cp.StageDone
	}
	card.Seen, card.Closed, card.SeenAt = m.column, m.at.Closed, time.Now()
	if was.Want != "" && flow.Stages[was.Want].ID == m.column && !m.at.Closed {
		// A plataforma o pôs ali, e reiniciou antes de registrar.
		card.Want = ""
		return Outcome{quiet: true}, a.store.PutFlowCard(ctx, card)
	}
	if was.Stage == cp.StageDone && stage == cp.StageDone {
		return Outcome{quiet: true}, a.store.PutFlowCard(ctx, card)
	}
	card.Want = "" // a pessoa decidiu onde ele fica
	task, err := a.store.FindTaskByIssue(ctx, card.TriggerID, card.IssueIID)
	if errors.Is(err, cp.ErrNotFound) {
		if stage == cp.StageQueue {
			return a.enter(ctx, b, card, m.by, false)
		}
		return Outcome{quiet: true, unhandled: true}, a.store.DeleteFlowCard(ctx, card.TriggerID, card.IssueIID)
	}
	if err != nil {
		return Outcome{}, err
	}
	switch stage {
	case "":
		card.Paused = true
		if err := a.store.PutFlowCard(ctx, card); err != nil {
			return Outcome{}, err
		}
		return done("ok: o cartão da issue #%d saiu do fluxo; a plataforma não o move até ele voltar", card.IssueIID)
	case cp.StageWaiting, cp.StageReview, cp.StageFailed:
		card.Stage, card.Paused = stage, false
		if err := a.store.PutFlowCard(ctx, card); err != nil {
			return Outcome{}, err
		}
		return done("ok: a issue #%d foi levada para %s", card.IssueIID, flow.Stages[stage].Name)
	}
	issue, err := b.issue(ctx, card.IssueIID)
	if err != nil {
		return Outcome{}, fmt.Errorf("lendo a issue do cartão: %w", err)
	}
	allowed, err := a.mayMove(ctx, b, issue, m.by)
	if err != nil {
		return Outcome{}, err
	}
	if !allowed {
		if err := a.store.PutFlowCard(ctx, card); err != nil {
			return Outcome{}, err
		}
		return done(notAllowed, moverName(m.by, issue))
	}
	owner, err := a.owner(ctx, b.trigger)
	if err != nil {
		return Outcome{}, err
	}
	if stage == cp.StageDone {
		return a.conclude(ctx, b, owner, card, task, m.by)
	}
	return a.resume(ctx, b, owner, card, task, issue, m)
}

// mayMove diz se quem moveu o cartão comanda o agente. Se o servidor não diz quem
// foi, vale quem escreveu a issue: assim o cartão que um estranho abriu, e que uma
// automação do quadro pôs na fila, não vira uma ordem.
func (a *Service) mayMove(ctx context.Context, b boardAccess, issue scm.Issue, by string) (bool, error) {
	if canCommand(b.trigger, b.account.Username, cmp.Or(by, issue.Author)) {
		return true, nil
	}
	if !b.trigger.Flow.AnyMover {
		return false, nil
	}
	return a.svc.BoardMovers(ctx, b.trigger.TeamID)
}

func moverName(by string, issue scm.Issue) string {
	if by == "" {
		return "quem moveu o cartão não é conhecido, e " + issue.Author + ", que escreveu a issue,"
	}
	return by
}

// enter abre a tarefa de um cartão que chegou à fila. asked indica que o dono
// pediu, e não importa quem o moveu.
func (a *Service) enter(ctx context.Context, b boardAccess, card cp.FlowCard, by string, asked bool) (Outcome, error) {
	issue, err := b.issue(ctx, card.IssueIID)
	if err != nil {
		return Outcome{}, fmt.Errorf("lendo a issue do cartão: %w", err)
	}
	allowed := asked
	if !asked {
		if allowed, err = a.mayMove(ctx, b, issue, by); err != nil {
			return Outcome{}, err
		}
	}
	if !allowed { // guardado, para não ser conferido de novo a cada consulta
		if err := a.store.PutFlowCard(ctx, card); err != nil {
			return Outcome{}, err
		}
		return done(notAllowed, moverName(by, issue))
	}
	owner, err := a.owner(ctx, b.trigger)
	if err != nil {
		return Outcome{}, err
	}
	task, err := a.queueIssue(ctx, owner, b.trigger, IssueInput{
		Project: b.project, IID: card.IssueIID, Title: issue.Title, Description: issue.Body, URL: issue.URL,
		Author: cmp.Or(by, issue.Author), Outsider: !canCommand(b.trigger, b.account.Username, issue.Author),
	})
	if err != nil && !errors.Is(err, cp.ErrConflict) {
		return Outcome{}, err
	}
	card.Stage, card.Paused = cp.StageQueue, false
	if putErr := a.store.PutFlowCard(ctx, card); putErr != nil {
		return Outcome{}, putErr
	}
	if err != nil { // a label ou um comentário abriu a tarefa neste instante
		return done("ignorado: a issue já tem uma tarefa")
	}
	return started(task)
}

// queueIssue abre a tarefa de uma issue da fila. Só a primeira começa na hora: as
// outras esperam na ordem dos cartões, e StartWaiting começa cada uma quando há
// vaga. Assim, muitos cartões de uma vez não disputam as sandboxes.
func (a *Service) queueIssue(ctx context.Context, owner cp.User, t cp.Trigger, in IssueInput) (cp.Task, error) {
	defer a.lockTask("fila:" + owner.ID)()
	free, err := a.queueFree(ctx, owner.ID)
	if err != nil {
		return cp.Task{}, err
	}
	if free {
		return a.startIssue(ctx, owner, t, in, "")
	}
	task, err := a.createIssueTask(ctx, owner, t, in)
	if err != nil {
		return cp.Task{}, err
	}
	if err := a.store.WaitTask(ctx, task.ID, startPrompt(t, task, in, ""), queueDetail); err != nil {
		_ = a.store.UpdateTask(ctx, task.ID, "", "", cp.TaskFailed, "não foi possível pôr a tarefa na fila; acione de novo")
		return cp.Task{}, err
	}
	return task, nil
}

// queueFree diz se a pessoa tem vaga e nenhuma outra tarefa dela a disputa.
func (a *Service) queueFree(ctx context.Context, ownerID string) (bool, error) {
	starting, err := a.store.StartingTasks(ctx)
	if err != nil {
		return false, err
	}
	waiting, err := a.store.WaitingTasks(ctx)
	if err != nil {
		return false, err
	}
	if slices.ContainsFunc(slices.Concat(starting, waiting), func(t cp.Task) bool { return t.OwnerID == ownerID }) {
		return false, nil
	}
	return a.svc.HasSlot(ctx, ownerID)
}

// tellQueue avisa o dono, uma vez até a fila andar, que as tarefas do quadro
// esperam uma vaga.
func (a *Service) tellQueue(task cp.Task, reason string) {
	if _, told := a.queueTold.LoadOrStore(task.OwnerID, true); !told {
		a.svc.NotifyQueueWaiting(task.OwnerID, task.Title, reason)
	}
}

// startQueued começa os cartões que já estavam na fila quando o fluxo foi ligado.
func (a *Service) startQueued(ctx context.Context, b boardAccess, cards []scm.Card) {
	for _, c := range cards {
		if err := a.startQueuedCard(ctx, b, c); err != nil {
			a.log.ErrorContext(ctx, "não foi possível começar um cartão da fila", "gatilho", b.trigger.ID, "issue", c.IID, "erro", err)
			a.setFlowError(ctx, b.trigger, fmt.Sprintf("A issue #%d, que já estava na fila, não começou: %s. Tire o cartão da fila e ponha de novo", c.IID, flowProblem(err, scm.Column{})))
		}
	}
}

func (a *Service) startQueuedCard(ctx context.Context, b boardAccess, c scm.Card) error {
	defer a.lockCard(b.trigger.ID, c.IID)()
	card, err := a.flowCard(ctx, b.trigger.ID, c.IID)
	if err != nil || card.Stage != "" {
		return err
	}
	_, err = a.enter(ctx, b, card, "", true)
	return err
}

// resume retoma a tarefa cujo cartão voltou à fila ou a Trabalhando. A que já está
// andando continua como está.
func (a *Service) resume(ctx context.Context, b boardAccess, owner cp.User, card cp.FlowCard, task cp.Task, issue scm.Issue, m movement) (Outcome, error) {
	t := b.trigger
	card.Paused = false
	if task.State == cp.TaskWaiting || task.State == cp.TaskStarting {
		card.Stage = cp.StageQueue
		return a.alreadyOn(ctx, card)
	}
	if !a.idle(ctx, task, card) {
		return a.alreadyOn(ctx, card)
	}
	if err := a.countNote(ctx, task.ID); err != nil {
		if errors.Is(err, ErrNoteIgnored) {
			out, _ := done("%s", err)
			return out, a.store.PutFlowCard(ctx, card)
		}
		return Outcome{}, err
	}
	by := cmp.Or(m.by, "alguém")
	a.svc.Audit(ctx, owner, "task.instruction", task.ID, by+" moveu o cartão para "+t.Flow.Stages[t.Flow.StageOf(m.column)].Name)
	goTo(&card, *t.Flow, cp.StageWorking)
	if err := a.store.PutFlowCard(ctx, card); err != nil {
		return Outcome{}, err
	}
	note := NoteInput{
		Project: b.project, IssueIID: card.IssueIID, Description: issue.Body, Author: m.by,
		Outsider: !canCommand(t, b.account.Username, issue.Author),
	}
	a.inBackground(func(ctx context.Context) {
		if err := a.deliver(ctx, owner, t, task, note, resumedPrompt(*t.Flow, card.IssueIID, by)); err != nil {
			a.log.Error("não foi possível retomar a tarefa pelo quadro", "tarefa", task.ID, "erro", err)
		}
	})
	a.placeSoon(card)
	return done("ok: a tarefa da issue #%d foi retomada pelo quadro", card.IssueIID)
}

func (a *Service) alreadyOn(ctx context.Context, card cp.FlowCard) (Outcome, error) {
	if err := a.store.PutFlowCard(ctx, card); err != nil {
		return Outcome{}, err
	}
	return done("ok: o agente já cuida da issue #%d", card.IssueIID)
}

// idle diz se a tarefa está parada: já terminou, espera a pessoa, ou a sessão
// dela não está trabalhando.
func (a *Service) idle(ctx context.Context, task cp.Task, card cp.FlowCard) bool {
	if task.State != cp.TaskRunning || card.Stage != cp.StageWorking {
		return true
	}
	live, on, err := a.svc.Live(ctx, task.SandboxID)
	if err != nil {
		a.log.WarnContext(ctx, "não foi possível ver a sessão da tarefa", "tarefa", task.ID, "erro", err)
		return false
	}
	i := slices.IndexFunc(live.Sessions, func(s protocol.SessionInfo) bool { return s.Name == task.Session })
	return !on || i < 0 || live.Sessions[i].Alert != nil && !live.Sessions[i].Busy
}

// conclude encerra a tarefa que a pessoa deu por concluída. A sandbox segue a
// regra das concluídas, que não apaga trabalho não enviado.
func (a *Service) conclude(ctx context.Context, b boardAccess, owner cp.User, card cp.FlowCard, task cp.Task, by string) (Outcome, error) {
	detail := fmt.Sprintf("%s#%d, pelo quadro, por %s", task.Project, task.IssueIID, cmp.Or(by, "alguém"))
	card.Paused, card.Change = false, false
	if task.State == cp.TaskStarting {
		// Quem a abre ainda vai dizer que ela começou: a conclusão vem depois, e até
		// lá o cartão não sai do lugar.
		card.Stage, card.Paused = cp.StageDone, true
		if err := a.store.PutFlowCard(ctx, card); err != nil {
			return Outcome{}, err
		}
		a.inBackground(func(ctx context.Context) {
			defer a.lockTask(task.ID)()
			if err := a.store.UpdateTask(ctx, task.ID, "", "", cp.TaskDone, ""); err != nil {
				a.log.Error("não foi possível concluir a tarefa", "tarefa", task.ID, "erro", err)
				return
			}
			a.svc.Audit(ctx, owner, "task.done", task.ID, detail)
			a.changeCard(ctx, task, func(card *cp.FlowCard) string {
				card.Stage, card.Paused = cp.StageDone, false
				return ""
			})
		})
		return done("ok: a tarefa da issue #%d termina assim que a sandbox abrir", card.IssueIID)
	}
	if err := a.store.UpdateTask(ctx, task.ID, "", "", cp.TaskDone, ""); err != nil {
		return Outcome{}, err
	}
	a.svc.Audit(ctx, owner, "task.done", task.ID, detail)
	goTo(&card, *b.trigger.Flow, cp.StageDone)
	if err := a.store.PutFlowCard(ctx, card); err != nil {
		return Outcome{}, err
	}
	a.placeSoon(card)
	return done("ok: a tarefa da issue #%d foi concluída pelo quadro", card.IssueIID)
}

// boardTurn é quando consultar um quadro de novo.
type boardTurn struct {
	at    time.Time
	fails int
}

// PollBoards consulta os quadros dos servidores que não avisam dos movimentos.
func (a *Service) PollBoards(ctx context.Context, now time.Time) error {
	triggers, err := a.store.FlowTriggers(ctx)
	if err != nil {
		return err
	}
	for _, t := range triggers {
		if p, _ := a.scm.ByID(t.Provider); !p.PollBoards {
			continue
		}
		v, _ := a.boardTurns.LoadOrStore(t.ID, boardTurn{})
		turn := v.(boardTurn)
		if now.Before(turn.at) {
			continue
		}
		running := boardTurn{now.Add(a.ReadyTimeout + 2*time.Minute), turn.fails}
		if !a.boardTurns.CompareAndSwap(t.ID, turn, running) {
			continue
		}
		a.inBackground(func(ctx context.Context) {
			next := boardTurn{at: now.Add(pollEvery)}
			if err := a.pollBoard(ctx, t); err != nil {
				next.fails = turn.fails + 1
				next.at = now.Add(max(pollEvery, backoff(next.fails, err)))
				a.log.WarnContext(ctx, "não foi possível ler o quadro", "gatilho", t.ID, "erro", err)
				a.setFlowError(ctx, t, readFailed+": "+flowProblem(err, scm.Column{}))
			} else if strings.HasPrefix(t.FlowError, readFailed) {
				a.setFlowError(ctx, t, "")
			}
			// Se alguém salvou o fluxo no meio, a próxima consulta é já.
			a.boardTurns.CompareAndSwap(t.ID, running, next)
		})
	}
	return nil
}

// pollBoard compara o quadro com o que a plataforma viu por último.
func (a *Service) pollBoard(ctx context.Context, t cp.Trigger) error {
	started := time.Now()
	b, err := a.boardAccess(ctx, t)
	if err != nil {
		return err
	}
	cards, err := b.cards(ctx, t.Flow.BoardID, "")
	if err != nil {
		return err
	}
	known, err := a.store.FlowCards(ctx, t.ID)
	if err != nil {
		return err
	}
	index := map[int]cp.FlowCard{}
	for _, c := range known {
		index[c.IssueIID] = c
	}
	queue := t.Flow.Stages[cp.StageQueue].ID
	for _, at := range cards {
		card, ok := index[at.IID]
		delete(index, at.IID)
		if ok && at.In(card.Seen) && at.Closed == card.Closed {
			continue
		}
		if !ok && (at.Closed || !at.In(queue)) {
			continue // não é um cartão que a plataforma acompanha
		}
		if err := a.pollCard(ctx, b, at, started); err != nil {
			return err
		}
	}
	for _, c := range index { // saíram do quadro
		if c.Stage == "" && c.SeenAt.Before(started.Add(-pollSlack)) {
			if err := a.store.DeleteFlowCard(ctx, t.ID, c.IssueIID); err != nil {
				return err
			}
		}
	}
	return nil
}

func (a *Service) pollCard(ctx context.Context, b boardAccess, at scm.Card, started time.Time) error {
	defer a.lockCard(b.trigger.ID, at.IID)()
	card, err := a.flowCard(ctx, b.trigger.ID, at.IID)
	if err != nil {
		return err
	}
	if card.SeenAt.After(started.Add(-pollSlack)) {
		return nil // mudou durante a consulta
	}
	column := columnOf(at, card.Seen)
	if card.Stage != "" && card.Seen == "" || column == card.Seen && !at.Closed {
		// A primeira vez que o cartão é visto, ou a issue que alguém reabriu.
		card.Seen, card.Closed, card.SeenAt = column, at.Closed, time.Now()
		return a.store.PutFlowCard(ctx, card)
	}
	// O nome de agora: a coluna pode ter sido renomeada depois de o fluxo ser salvo.
	board, err := b.board(ctx, b.trigger.Flow.BoardID)
	if err != nil {
		return err
	}
	name, _ := board.Column(column)
	who, err := b.mover(ctx, at.IID, name, at.Closed)
	if err != nil {
		return err
	}
	out, err := a.moved(ctx, b, card, movement{at, column, who.Login})
	if err == nil && !out.quiet {
		a.RecordEvent(ctx, b.trigger.ID, out.Result)
	}
	return err
}
