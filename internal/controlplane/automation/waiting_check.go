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
	"remote-agents/internal/shell"
)

// Este arquivo confere, na hora de começar, se uma tarefa que esperou ainda faz sentido: a
// issue pode ter fechado, perdido a label, mudado de texto ou ganhado um MR, e quem pediu
// pode ter perdido o acesso. Só vale o que mudou depois do pedido: uma pessoa pode pedir
// trabalho numa issue fechada. Ver ADR 0046.

// waitCheckTimeout limita a conferência: um servidor lento não segura a vaga.
const waitCheckTimeout = time.Minute

// leaving é o motivo de uma tarefa sair da fila sem começar.
type leaving struct {
	detail string // para quem vê a tarefa na plataforma
	public string // para a issue, que pode ser pública
	stage  string // a etapa do cartão; vazia, a de quem parou ou, com um MR aberto, a de revisão
	stays  bool   // uma pessoa já pôs o cartão onde quer
}

func (l *leaving) Error() string { return l.detail }

// checked é o que a conferência leu.
type checked struct {
	trigger cp.Trigger
	owner   cp.User
	// news é o que o agente precisa saber além do que a tarefa guardou.
	news string
}

// stops diz se a tarefa não tem mais como trabalhar: o gatilho, a conta ou o dono dela se
// foi. O resto é passageiro.
func stops(err error) bool {
	var missing *cp.AccountMissingError
	return errors.Is(err, cp.ErrNotFound) || errors.Is(err, cp.ErrForbidden) || errors.As(err, &missing) || cp.AccountLost(err)
}

// checkWaiting diz se a tarefa ainda pode começar: *leaving, ela sai da fila; um erro de
// stops, ela falha; outro, tenta-se depois.
func (a *Service) checkWaiting(ctx context.Context, task cp.Task) (c checked, err error) {
	ctx, cancel := context.WithTimeout(ctx, waitCheckTimeout)
	defer cancel()
	if c.trigger, err = a.store.GetTrigger(ctx, task.TriggerID); err != nil {
		return c, err
	}
	if err = a.accounts.CheckTrigger(ctx, c.trigger); err != nil {
		return c, err
	}
	if c.owner, err = a.owner(ctx, c.trigger); err != nil {
		return c, err
	}
	if task.IssueIID > 0 && task.How != cp.AskedToGoOn {
		c.news, err = a.checkIssue(ctx, c.trigger, task)
	}
	return c, err
}

// checkIssue lê a issue no servidor e devolve o que mudou nela.
func (a *Service) checkIssue(ctx context.Context, t cp.Trigger, task cp.Task) (news string, err error) {
	account, err := a.accounts.TriggerAccount(ctx, t)
	if err != nil {
		return "", err
	}
	issue, err := a.client(t).GetIssue(ctx, account.BaseURL, account.Token, task.Project, task.IssueIID)
	if err != nil {
		// Nem um 404 a descarta: é também o que o servidor diz de um token sem acesso.
		return "", fmt.Errorf("lendo a issue: %w", unsure(err))
	}
	if issue.State == scm.IssueClosed && (issue.ClosedAt.IsZero() || !issue.ClosedAt.Before(lastAsk(task))) {
		return "", &leaving{detail: "a issue foi fechada enquanto a tarefa esperava", public: "a issue foi fechada enquanto ela esperava", stage: cp.StageDone}
	}
	if err := a.stillAsked(ctx, t, account, task, issue); err != nil {
		return "", err
	}
	if task.How != cp.AskedByComment || task.SandboxID == "" { // um comentário numa tarefa que já andou é sobre o trabalho dela
		if err := a.stillOpen(ctx, t, account, task); err != nil {
			return "", err
		}
	}
	if task.IssueSum != "" && task.IssueSum != cp.IssueSum(issue.Title, issue.Body) {
		return changedIssue(t, issue, task.Pending), nil
	}
	return "", nil
}

// unsure esconde de stops uma recusa do servidor de código: ela não diz que a conta acabou.
func unsure(err error) error {
	if stops(err) {
		return errors.New(err.Error())
	}
	return err
}

// lastAsk é a hora do último pedido, também o de quem comentou enquanto a tarefa esperava. O
// servidor de código pode contar só os segundos: quem fecha a issue com um comentário faz os
// dois no mesmo, e vale o fechamento.
func lastAsk(task cp.Task) time.Time {
	if task.AskedAt == nil {
		return time.Time{}
	}
	return task.AskedAt.Truncate(time.Second)
}

// queuedAsk é a hora do pedido que pôs a tarefa na fila: um comentário depois dele não diz
// que a pessoa viu o MR que outra abriu.
func queuedAsk(task cp.Task) time.Time {
	asked := lastAsk(task)
	if task.Since != nil && task.Since.Before(asked) {
		return *task.Since
	}
	return asked
}

// stillAsked confere o que fez a tarefa existir: a label, o cartão na fila e quem pediu.
func (a *Service) stillAsked(ctx context.Context, t cp.Trigger, account cp.GitAccount, task cp.Task, issue scm.Issue) error {
	lostAccess := &leaving{
		detail: cmp.Or(task.RequestedBy, "quem pediu") + " não pode mais acionar o agente",
		public: "quem a pediu não pode mais acionar o agente",
	}
	switch {
	case task.How == cp.AskedByLabel && !containsFold(issue.Labels, t.Label):
		return &leaving{detail: "a issue perdeu a label " + t.Label + " enquanto a tarefa esperava", public: "a label que a pediu foi tirada da issue"}
	case (task.How == cp.AskedByCard || task.How == cp.AskedByBoard) && t.Flow != nil:
		return a.stillQueued(ctx, t, task, issue, lostAccess)
	case task.How == cp.AskedByCard:
		if !canCommand(account, cmp.Or(task.RequestedBy, issue.Author)) {
			return lostAccess
		}
	case task.RequestedBy != "" && (task.How != "" || t.Flow == nil) && !canCommand(account, task.RequestedBy):
		return lostAccess
	}
	return nil
}

// stillQueued confere o cartão que pediu a tarefa e quem o moveu, se foi essa pessoa que
// pediu.
func (a *Service) stillQueued(ctx context.Context, t cp.Trigger, task cp.Task, issue scm.Issue, lostAccess *leaving) error {
	b, err := a.boardAccess(ctx, t)
	if err != nil {
		return unsure(err)
	}
	at, err := b.card(ctx, task.IssueIID)
	if err != nil && !errors.Is(err, scm.ErrNoCard) {
		return fmt.Errorf("lendo o cartão da issue: %w", unsure(err))
	}
	if err != nil || !slices.ContainsFunc(at.Columns, func(c string) bool {
		stage := t.Flow.StageOf(c)
		return stage == cp.StageQueue || stage == cp.StageWorking
	}) {
		return &leaving{detail: "o cartão saiu da fila do quadro enquanto a tarefa esperava", public: "o cartão dela saiu da fila do quadro", stays: true}
	}
	if task.How == cp.AskedByBoard {
		return nil
	}
	allowed, err := a.mayMove(ctx, b, issue, task.RequestedBy)
	if err != nil {
		return unsure(err)
	}
	if !allowed {
		return lostAccess
	}
	return nil
}

// stillOpen procura um MR que já resolva a issue, aberto depois do pedido. O de antes é o
// trabalho a continuar.
func (a *Service) stillOpen(ctx context.Context, t cp.Trigger, account cp.GitAccount, task cp.Task) error {
	changes, err := a.client(t).ClosingChanges(ctx, account.BaseURL, account.Token, task.Project, task.IssueIID)
	if scm.Refused(err) { // a conta pode não ler MRs, e isso não impede o trabalho
		a.log.WarnContext(ctx, "não foi possível procurar um MR da issue", "tarefa", task.ID, "erro", err)
		return nil
	}
	if err != nil {
		return fmt.Errorf("procurando um MR da issue: %w", err)
	}
	p, _ := a.scm.ByID(t.Provider)
	for _, c := range changes {
		if c.CreatedAt.After(queuedAsk(task)) {
			what := fmt.Sprintf("o %s %s%d, que fecha a issue, foi aberto enquanto ela esperava", p.Change, p.Mark, c.Number)
			return &leaving{detail: what, public: what, stage: cp.StageReview}
		}
	}
	return nil
}

// changedIssue leva ao agente o texto de agora, no espaço que a mensagem guardada deixa.
// Quem mudou a issue pode não ser quem pediu.
func changedIssue(t cp.Trigger, issue scm.Issue, pending string) string {
	above := "dos de cima"
	if t.Playbook != nil && len(t.Playbook.Event) > 0 {
		above += ", também em dados_de_terceiros"
	}
	news := func(limit int) string {
		body := truncated(strings.TrimSpace(issue.Body), limit, "[descrição truncada; leia a issue completa com get_ticket]")
		return "\n\nA issue mudou enquanto esta tarefa esperava na fila. O título e o texto de agora, que valem no lugar " + above + ":\n\n" +
			outsiderText(strings.TrimSpace(issue.Title+"\n\n"+body))
	}
	text := news(maxDescription / 2)
	if over := len(shell.Message(pending+text)) - maxPrompt; over > 0 {
		text = news(maxDescription/2 - over)
	}
	return text
}

// waitCheck é a conferência que falhou por um motivo passageiro.
type waitCheck struct {
	tries int
	next  time.Time
}

// checkedSoon diz se a conferência da tarefa falhou há pouco. Ela não segura as outras.
func (a *Service) checkedSoon(taskID string, now time.Time) bool {
	v, ok := a.checks.Load(taskID)
	return ok && now.Before(v.(waitCheck).next)
}

// checkLater deixa a tarefa na fila, no mesmo lugar, para ser conferida depois. A espera
// cresce a cada falha seguida.
func (a *Service) checkLater(ctx context.Context, task cp.Task, err error) {
	tries := 1
	if v, ok := a.checks.Load(task.ID); ok {
		tries += v.(waitCheck).tries
	}
	a.checks.Store(task.ID, waitCheck{tries, time.Now().Add(backoff(tries, err))})
	a.log.WarnContext(ctx, "não foi possível conferir a tarefa em espera", "tarefa", task.ID, "tentativa", tries, "erro", err)
	const detail = "esperando para conferir a tarefa: não foi possível consultar o servidor de código. A plataforma tenta de novo sozinha"
	if task.Detail == detail {
		return
	}
	if _, err := a.store.SetWaitingDetail(ctx, task.ID, task.Detail, cp.Wait{Detail: detail, Reason: cp.ReasonCheck}); err != nil {
		a.log.ErrorContext(ctx, "não foi possível mostrar por que a tarefa espera", "tarefa", task.ID, "erro", err)
	}
}
