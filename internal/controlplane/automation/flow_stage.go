package automation

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/scm"
)

// Este arquivo move o cartão conforme a tarefa anda. Quem muda a etapa é a
// plataforma, e não o agente, que pode esquecer ou falhar.

const (
	// placeDelay é a espera depois da primeira falha; cada uma dobra a seguinte.
	placeDelay    = 20 * time.Second
	maxPlaceDelay = 30 * time.Minute
	// limitedDelay é a espera mínima quando o servidor pede calma.
	limitedDelay = 5 * time.Minute
	// maxPlaceTries dá umas quatro horas a um servidor fora do ar.
	maxPlaceTries = 14
	// givenUp adia a próxima tentativa até alguém salvar o fluxo de novo.
	givenUp = 100 * 365 * 24 * time.Hour
	// maxDisputes é quantas vezes a plataforma confere um cartão que está onde ela
	// não esperava antes de aceitar que alguém o moveu.
	maxDisputes = 3
)

// errMovedByOther indica um cartão fora de onde a plataforma o deixou.
var errMovedByOther = errors.New("alguém moveu o cartão")

// backoff é a espera depois de tries falhas seguidas.
func backoff(tries int, err error) time.Duration {
	delay := min(placeDelay<<min(max(tries, 1)-1, 10), maxPlaceDelay)
	if at := scm.RetryAt(err); !at.IsZero() { // o servidor disse a hora
		return max(delay, time.Until(at)+time.Second)
	}
	if errors.Is(err, scm.ErrRateLimited) {
		delay = max(delay, limitedDelay)
	}
	return delay
}

// lockCard deixa um de cada vez decidir sobre um cartão. Quem já tem a trava da
// tarefa pode pegar esta; o contrário não.
func (a *Service) lockCard(triggerID string, iid int) (unlock func()) {
	return a.lockTask(fmt.Sprintf("%s#%d", triggerID, iid))
}

// flowCard lê o cartão; o que a plataforma não conhece vem vazio.
func (a *Service) flowCard(ctx context.Context, triggerID string, iid int) (cp.FlowCard, error) {
	card, err := a.store.FlowCard(ctx, triggerID, iid)
	if errors.Is(err, cp.ErrNotFound) {
		return cp.FlowCard{TriggerID: triggerID, IssueIID: iid}, nil
	}
	return card, err
}

// flowOf devolve o gatilho da tarefa se ela é acompanhada por um quadro. Ele é
// relido: a tarefa pode ter começado antes de o fluxo mudar.
func (a *Service) flowOf(ctx context.Context, task cp.Task) (cp.Trigger, bool) {
	if task.IssueIID == 0 {
		return cp.Trigger{}, false
	}
	t, err := a.store.GetTrigger(ctx, task.TriggerID)
	if err != nil && !errors.Is(err, cp.ErrNotFound) {
		a.log.WarnContext(ctx, "não foi possível ler o fluxo da tarefa", "tarefa", task.ID, "erro", err)
	}
	return t, err == nil && t.Flow != nil
}

// goTo leva a tarefa à etapa e marca o movimento que falta, se a etapa tem coluna
// e o cartão ainda não está nela.
func goTo(card *cp.FlowCard, f cp.Flow, stage string) {
	card.Stage = stage
	if card.Paused {
		return
	}
	column, ok := f.Stages[stage]
	switch {
	case ok && column.ID == card.Seen && !card.Closed:
		card.Want = ""
	case ok:
		card.Want, card.Tries, card.Disputes, card.NextTry = stage, 0, 0, time.Now()
	case stage == cp.StageDone: // o que faltava mover era de um trabalho que acabou
		card.Want = ""
	}
}

// setStage leva a tarefa à etapa e o cartão à coluna dela. Uma falha não atrapalha
// a tarefa: o que falta mover fica guardado.
func (a *Service) setStage(ctx context.Context, task cp.Task, stage string) {
	a.changeCard(ctx, task, func(*cp.FlowCard) string { return stage })
}

// sendWorking envia uma mensagem ao agente e, se ela foi aceita, leva a tarefa a trabalhando.
// O cartão fica preso enquanto isso: o que o agente fizer em seguida muda a etapa depois.
func (a *Service) sendWorking(ctx context.Context, task cp.Task, send func() error) error {
	tried := false
	var err error
	a.changeCard(ctx, task, func(*cp.FlowCard) string {
		if tried, err = true, send(); err != nil {
			return ""
		}
		return cp.StageWorking
	})
	if !tried { // não há cartão, ou não deu para lê-lo
		err = send()
	}
	return err
}

// changeCard muda o cartão da tarefa e o leva à etapa que change devolver; vazia,
// ele fica onde está.
func (a *Service) changeCard(ctx context.Context, task cp.Task, change func(card *cp.FlowCard) string) {
	t, ok := a.flowOf(ctx, task)
	if !ok {
		return
	}
	defer a.lockCard(t.ID, task.IssueIID)()
	card, err := a.flowCard(ctx, t.ID, task.IssueIID)
	if err == nil {
		before := card
		if stage := change(&card); stage != "" && stage != card.Stage {
			goTo(&card, *t.Flow, stage)
		}
		if card == before {
			return
		}
		err = a.store.PutFlowCard(ctx, card)
	}
	if err != nil {
		a.log.ErrorContext(ctx, "não foi possível guardar a etapa da tarefa", "tarefa", task.ID, "erro", err)
		return
	}
	a.placeSoon(card)
}

// placeSoon move o cartão em segundo plano, se falta mover.
func (a *Service) placeSoon(card cp.FlowCard) {
	if card.Want != "" {
		a.inBackground(func(ctx context.Context) { a.placeCard(ctx, card.TriggerID, card.IssueIID) })
	}
}

// PlaceDue tenta de novo os movimentos que falharam ou que um reinício deixou.
func (a *Service) PlaceDue(ctx context.Context) error {
	cards, err := a.store.DueFlowCards(ctx, time.Now())
	if err != nil || len(cards) == 0 || !a.placing.TryLock() {
		return err
	}
	a.inBackground(func(ctx context.Context) {
		defer a.placing.Unlock()
		for _, c := range cards {
			a.placeCard(ctx, c.TriggerID, c.IssueIID)
		}
	})
	return nil
}

// placeCard faz o movimento que falta ao cartão, se a hora dele chegou.
func (a *Service) placeCard(ctx context.Context, triggerID string, iid int) {
	defer a.lockCard(triggerID, iid)()
	card, err := a.store.FlowCard(ctx, triggerID, iid)
	if err != nil || card.Want == "" || card.NextTry.After(time.Now()) {
		return // outro já moveu, ou o gatilho acabou
	}
	t, err := a.store.GetTrigger(ctx, triggerID)
	if err != nil || t.Flow == nil {
		return
	}
	column, ok := t.Flow.Stages[card.Want]
	if !ok { // a etapa perdeu a coluna depois
		card.Want = ""
		a.keepCard(ctx, card)
		return
	}
	b, err := a.boardAccess(ctx, t)
	if err == nil {
		err = a.tryPlace(ctx, b, &card, column)
	}
	if err == nil {
		card.Want, card.Tries, card.Disputes, card.SeenAt = "", 0, 0, time.Now()
		a.keepCard(ctx, card)
		if t.FlowError != "" && !strings.HasPrefix(t.FlowError, readFailed) {
			a.setFlowError(ctx, t, "")
		}
		return
	}
	switch {
	case errors.Is(err, errOwnerStopped): // não conta como falha: vale se o acesso voltar
		card.NextTry = time.Now().Add(maxPlaceDelay)
		a.keepCard(ctx, card)
		a.setFlowError(ctx, t, stopped+": "+flowProblem(err, column))
		return
	case errors.Is(err, errMovedByOther): // o evento ou a consulta dirá quem foi
		card.NextTry = time.Now().Add(backoff(card.Disputes, nil))
		a.keepCard(ctx, card)
		return
	}
	card.Tries++
	card.NextTry = time.Now().Add(backoff(card.Tries, err))
	a.log.WarnContext(ctx, "não foi possível mover o cartão", "gatilho", t.ID, "issue", iid, "tentativa", card.Tries, "erro", err)
	switch {
	case errors.Is(err, scm.ErrNoCard):
		card.Want = ""
		a.setFlowError(ctx, t, fmt.Sprintf("%s da issue #%d: %s", placeFailed, iid, flowProblem(err, column)))
	default:
		if card.Tries >= maxPlaceTries {
			card.NextTry = time.Now().Add(givenUp)
		}
		a.setFlowError(ctx, t, fmt.Sprintf("%s da issue #%d: %s", placeFailed, iid, flowProblem(err, column)))
	}
	a.keepCard(ctx, card)
}

// tryPlace move o cartão, a menos que alguém o tenha tirado de onde ele estava.
func (a *Service) tryPlace(ctx context.Context, b boardAccess, card *cp.FlowCard, column scm.Column) error {
	reopen := card.Want != cp.StageDone
	at, err := b.card(ctx, card.IssueIID)
	if err != nil {
		return err
	}
	if !at.In(column.ID) || at.Closed && reopen {
		moved := !at.In(card.Seen) || at.Closed != card.Closed
		if card.Seen != "" && moved && (reopen || !at.Closed) {
			if card.Disputes++; card.Disputes < maxDisputes {
				return errMovedByOther
			}
			if b.provider.PollBoards {
				return nil // a consulta ainda não viu o movimento, e vai tratá-lo como ordem
			}
			// Ninguém contou quem foi: vale onde a pessoa deixou.
			card.Seen, card.Closed = columnOf(at, card.Seen), at.Closed
			card.Paused = b.trigger.Flow.StageOf(card.Seen) == ""
			return nil
		}
		if at, err = b.place(ctx, card.IssueIID, column.ID, reopen); err != nil {
			return err
		}
	}
	card.Closed = at.Closed
	if card.Seen = column.ID; !at.In(column.ID) {
		card.Seen = columnOf(at, "")
	}
	return nil
}

// columnOf escolhe a coluna de um cartão que pode estar em várias: uma diferente
// de seen, se houver.
func columnOf(at scm.Card, seen string) string {
	for _, c := range at.Columns {
		if c != seen {
			return c
		}
	}
	return seen
}

func (a *Service) keepCard(ctx context.Context, card cp.FlowCard) {
	if err := a.store.PutFlowCard(ctx, card); err != nil && !errors.Is(err, cp.ErrNotFound) {
		a.log.ErrorContext(ctx, "não foi possível guardar o cartão", "gatilho", card.TriggerID, "issue", card.IssueIID, "erro", err)
	}
}

// Os avisos do fluxo começam por um destes, para que resolver um não apague o outro.
const (
	placeFailed = "Não foi possível mover o cartão"
	readFailed  = "Não foi possível ler o quadro"
	stopped     = "O quadro está parado"
)

// readable limpa o aviso de leitura: o quadro voltou a responder.
func (a *Service) readable(ctx context.Context, t cp.Trigger) {
	if strings.HasPrefix(t.FlowError, readFailed) || strings.HasPrefix(t.FlowError, stopped) {
		a.setFlowError(ctx, t, "")
	}
}

func (a *Service) setFlowError(ctx context.Context, t cp.Trigger, text string) {
	if text == t.FlowError {
		return
	}
	if err := a.store.SetFlowError(ctx, t.ID, text); err != nil && !errors.Is(err, cp.ErrNotFound) {
		a.log.ErrorContext(ctx, "não foi possível guardar o aviso do fluxo", "gatilho", t.ID, "erro", err)
	}
}

// AskIssue publica na issue a pergunta do agente, que passa a esperar a resposta.
func (a *Service) AskIssue(ctx context.Context, sandboxID, session, text string) (cp.Task, error) {
	task, err := a.CommentIssue(ctx, sandboxID, session, text)
	// Sem o comentário, a pergunta ainda chegou pela plataforma.
	if asked, taskErr := a.IssueTask(ctx, sandboxID); taskErr == nil {
		a.setStage(ctx, asked, cp.StageWaiting)
	}
	return task, err
}

// ReplyIssue publica o que o agente tem a dizer. Com o MR já aberto, é o fim de
// uma rodada de ajustes, e a revisão volta a ser da pessoa.
func (a *Service) ReplyIssue(ctx context.Context, sandboxID, session, text string) (cp.Task, error) {
	task, err := a.CommentIssue(ctx, sandboxID, session, text)
	if err == nil {
		a.changeCard(ctx, task, func(card *cp.FlowCard) string {
			if card.Change && (card.Stage == cp.StageWorking || card.Stage == cp.StageWaiting) {
				return cp.StageReview
			}
			return ""
		})
	}
	return task, err
}

// ChangeOpened leva à revisão a tarefa cuja sandbox abriu um MR pela plataforma, a partir de
// branch, e passa a acompanhar o CI dele.
func (a *Service) ChangeOpened(ctx context.Context, sandboxID string, mr scm.CreatedMR, branch string) {
	task, err := a.IssueTask(ctx, sandboxID)
	if err != nil {
		if !errors.Is(err, cp.ErrNotFound) {
			a.log.WarnContext(ctx, "não foi possível achar a tarefa do MR", "sandbox", sandboxID, "erro", err)
		}
		return
	}
	a.followChange(ctx, task, mr, branch)
	a.changeCard(ctx, task, func(card *cp.FlowCard) string {
		card.Change = true
		return cp.StageReview
	})
}

// closeChange registra que a tarefa não tem mais um MR aberto.
func (a *Service) closeChange(ctx context.Context, task cp.Task, merged bool) {
	a.changeCard(ctx, task, func(card *cp.FlowCard) string {
		card.Change = false
		if merged {
			return cp.StageDone
		}
		return ""
	})
}

// stageFailed mostra a falha no quadro e conta na issue como tentar de novo. O
// motivo fica na plataforma: ele pode ter dados do ambiente, e a issue pode ser
// pública.
func (a *Service) stageFailed(ctx context.Context, task cp.Task) {
	t, ok := a.flowOf(ctx, task)
	if !ok {
		return
	}
	a.setStage(ctx, task, cp.StageFailed)
	b, err := a.boardAccess(ctx, t) // confere também se o repositório ainda está liberado
	if err != nil {
		a.log.WarnContext(ctx, "não foi possível contar a falha na issue", "tarefa", task.ID, "erro", err)
		return
	}
	text := "O trabalho parou por uma falha. O motivo está no Remote Agents, em Configurações > Automação. "
	if a.needsPerson(ctx, task) {
		text += "Comentar aqui ou mover o cartão não basta desta vez: quem é dono da sandbox precisa abri-la no Remote Agents e decidir se a retoma."
	} else {
		text += fmt.Sprintf("Para tentar de novo, comente aqui ou leve o cartão de novo para “%s”.", t.Flow.Stages[cp.StageQueue].Name)
	}
	text = a.signed(ctx, t, b.account, a.noticeMark(ctx, t, task), text, "")
	a.commentFailed(ctx, t, b.account, b.provider.Client.CommentIssue(ctx, b.account.BaseURL, b.account.Token, task.Project, task.IssueIID, text))
}

// needsPerson diz se só uma pessoa pode retomar a sandbox da tarefa.
func (a *Service) needsPerson(ctx context.Context, task cp.Task) bool {
	if task.SandboxID == "" {
		return false
	}
	sb, err := a.store.GetSandbox(ctx, task.SandboxID)
	if err != nil && !errors.Is(err, cp.ErrNotFound) {
		a.log.WarnContext(ctx, "não foi possível ler a sandbox da tarefa", "tarefa", task.ID, "erro", err)
	}
	return err == nil && cp.VolumeInDoubt(sb)
}

// ownMove executa uma ação do agente que pode mover o cartão. Ele é relido em
// seguida: o movimento sai com a conta do dono, e pareceria uma ordem dele.
func (a *Service) ownMove(ctx context.Context, c issueCall, act func() error) error {
	if c.trigger.Flow == nil {
		return act()
	}
	defer a.lockCard(c.trigger.ID, c.task.IssueIID)()
	if err := act(); err != nil {
		return err
	}
	b, err := a.boardAccess(ctx, c.trigger)
	if err != nil {
		return nil
	}
	at, err := b.card(ctx, c.task.IssueIID)
	if err != nil {
		if !errors.Is(err, scm.ErrNoCard) {
			a.log.WarnContext(ctx, "não foi possível reler o cartão que o agente moveu", "tarefa", c.task.ID, "erro", err)
		}
		return nil
	}
	card, err := a.flowCard(ctx, c.trigger.ID, c.task.IssueIID)
	if err != nil {
		a.log.WarnContext(ctx, "não foi possível ler o cartão que o agente moveu", "tarefa", c.task.ID, "erro", err)
		return nil
	}
	card.Seen, card.Closed, card.SeenAt = columnOf(at, card.Seen), at.Closed, time.Now()
	a.keepCard(ctx, card)
	return nil
}
