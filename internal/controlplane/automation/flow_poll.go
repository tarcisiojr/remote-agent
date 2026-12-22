package automation

import (
	"context"
	"errors"
	"fmt"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/scm"
)

// Este arquivo consulta os quadros do GitHub, que só avisa dos movimentos em
// projetos de organização, e por outro webhook.

const (
	pollEvery = time.Minute
	// pollSlack cobre a leitura que ainda não mostra o que a plataforma acabou de
	// mover: o cartão visto depois do início da consulta fica para a próxima.
	pollSlack = 15 * time.Second
)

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
				text := readFailed + ": " + flowProblem(err, scm.Column{})
				var one *cardError
				switch {
				case errors.As(err, &one): // o resto do quadro foi lido
					text = fmt.Sprintf("%s por inteiro: na issue #%d, %s", readFailed, one.iid, flowProblem(one.err, scm.Column{}))
				case errors.Is(err, errOwnerStopped): // nada foi pedido ao servidor
					text = stopped + ": " + flowProblem(err, scm.Column{})
				default:
					next.fails = turn.fails + 1
					next.at = now.Add(max(pollEvery, backoff(next.fails, err)))
				}
				if text != t.FlowError {
					a.log.WarnContext(ctx, "não foi possível ler o quadro", "gatilho", t.ID, "erro", err)
				}
				a.setFlowError(ctx, t, text)
				a.stopped(t, err)
			} else {
				a.readable(ctx, t)
			}
			// Se alguém salvou o fluxo no meio, a próxima consulta é já.
			a.boardTurns.CompareAndSwap(t.ID, running, next)
		})
	}
	return nil
}

// cardError é a falha de um cartão, que não impede os outros.
type cardError struct {
	iid int
	err error
}

func (e *cardError) Error() string { return fmt.Sprintf("issue #%d: %s", e.iid, e.err) }

// pollBoard compara o quadro com o que a plataforma viu por último. Um cartão que
// falha fica para a próxima consulta, e a primeira falha é devolvida no fim.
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
	var failed error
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
			if ctx.Err() != nil || errors.Is(err, scm.ErrRateLimited) || errors.Is(err, scm.ErrUnauthorized) {
				return err // os outros falhariam igual
			}
			a.log.DebugContext(ctx, "não foi possível tratar o cartão", "gatilho", t.ID, "issue", at.IID, "erro", err)
			if failed == nil {
				failed = &cardError{at.IID, err}
			}
		}
	}
	for _, c := range index { // saíram do quadro
		if c.Stage == "" && c.SeenAt.Before(started.Add(-pollSlack)) {
			if err := a.store.DeleteFlowCard(ctx, t.ID, c.IssueIID); err != nil {
				return err
			}
		}
	}
	return failed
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
	// Numa issue que já estava fechada, a ordem é o movimento, e não o fechamento.
	// Se ela fechou e o cartão chegou à coluna de concluir, um dos dois pode ter sido
	// a automação do projeto: vale quem o moveu ou, se foi ela, quem fechou.
	closed := at.Closed && !card.Closed
	arrived := column != card.Seen && b.trigger.Flow.Stages[cp.StageDone].ID == column
	who, err := b.mover(ctx, at.IID, name, closed && !arrived)
	if err == nil && who.Login == "" && closed && arrived {
		who, err = b.mover(ctx, at.IID, name, true)
	}
	if err != nil {
		return err
	}
	out, err := a.moved(ctx, b, card, movement{at, column, who.Login})
	if err == nil && !out.quiet {
		a.RecordEvent(ctx, b.trigger.ID, out.Result)
	}
	return err
}
