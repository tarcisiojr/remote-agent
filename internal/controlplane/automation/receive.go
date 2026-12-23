package automation

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/scm"
	"remote-agents/internal/controlplane/toolhook"
)

// Recusas de um webhook, antes de o evento ser tratado.
var (
	// ErrUnauthorizedHook indica um segredo ou assinatura que não confere.
	ErrUnauthorizedHook = errors.New("segredo, assinatura ou token do webhook inválido")
	// ErrMalformedHook indica um corpo que não dá para interpretar.
	ErrMalformedHook = errors.New("corpo do webhook inválido")
	// ErrDelivery indica uma instrução que não chegou ao agente.
	ErrDelivery = errors.New("não foi possível entregar a instrução")
)

// Outcome é o que aconteceu com um evento recebido.
type Outcome struct {
	// Result é contado a quem chamou; vazio não diz nada.
	Result string
	// TaskID é a tarefa que o evento abriu, se abriu.
	TaskID string
	// quiet não mostra o resultado ao dono, para não esconder o anterior.
	quiet bool
	// unhandled indica que o movimento do cartão não pede nada, e o evento ainda
	// pode ser de outro interesse.
	unhandled bool
	// next é o que o evento começou, e só roda depois de registrado: o resultado dele
	// também aparece no gatilho, e não pode ficar por baixo do aviso de que começou.
	next func(ctx context.Context)
}

func done(format string, args ...any) (Outcome, error) {
	return Outcome{Result: fmt.Sprintf(format, args...)}, nil
}

func started(task cp.Task) (Outcome, error) {
	return Outcome{Result: "tarefa iniciada", TaskID: task.ID}, nil
}

// ReceiveRepo trata o webhook de um servidor de código: confere quem chamou,
// interpreta o evento e aciona o agente. O dono do gatilho vê o resultado.
func (a *Service) ReceiveRepo(ctx context.Context, providerID, triggerID string, header http.Header, body []byte) (Outcome, error) {
	t, p, err := a.verifyRepoHook(ctx, providerID, triggerID, header, body)
	if err != nil {
		return Outcome{}, a.refused(ctx, triggerID, err)
	}
	event, err := p.ParseHook(header, body)
	if err != nil {
		return Outcome{}, a.refused(ctx, t.ID, fmt.Errorf("%w: %w", ErrMalformedHook, err))
	}
	return a.record(ctx, t, func() (Outcome, error) {
		switch ev := event.(type) {
		case *scm.IssueEvent:
			return a.receiveIssue(ctx, t, *ev)
		case *scm.NoteEvent:
			return a.receiveNote(ctx, t, *ev)
		case *scm.CloseEvent:
			return a.receiveClose(ctx, t, *ev)
		case *scm.ChangeEvent:
			return a.receiveChange(ctx, t, *ev)
		case *scm.CheckEvent:
			return a.receiveChecks(ctx, t, *ev)
		}
		return unrelated(t), nil
	})
}

// ReceiveTool trata o evento de uma ferramenta (Grafana, Datadog e outras).
func (a *Service) ReceiveTool(ctx context.Context, triggerID string, body []byte, token, signature string) (Outcome, error) {
	t, err := a.VerifyTool(ctx, triggerID, body, token, signature)
	if err != nil {
		return Outcome{}, a.refused(ctx, triggerID, fmt.Errorf("%w: %w", ErrUnauthorizedHook, err))
	}
	ev, err := toolhook.Parse(t.Provider, body)
	if err != nil {
		return Outcome{}, a.refused(ctx, t.ID, fmt.Errorf("%w: %w", ErrMalformedHook, err))
	}
	return a.record(ctx, t, func() (Outcome, error) {
		if ev.Resolved {
			return done("ignorado: aviso de que o problema foi resolvido")
		}
		task, err := a.StartEventTask(ctx, t, ev)
		var budget *cp.TeamBudgetError
		switch {
		case errors.As(err, &budget):
			a.svc.BudgetBlocked()
			return done("ignorado: o time atingiu o orçamento de %s", budget.MonthText())
		case errors.Is(err, cp.ErrConflict):
			return done("ignorado: este evento já abriu uma tarefa")
		case errors.Is(err, ErrTooManyEvents):
			return done("ignorado: o gatilho chegou ao limite de tarefas por hora")
		case err != nil:
			return Outcome{}, err
		}
		return started(task)
	})
}

// verifyRepoHook confere o webhook. O provedor é o do gatilho: um segredo do
// GitLab não serve na rota do GitHub.
func (a *Service) verifyRepoHook(ctx context.Context, providerID, triggerID string, header http.Header, body []byte) (cp.Trigger, scm.Provider, error) {
	t, err := a.store.GetTrigger(ctx, triggerID)
	p, ok := a.scm.ByID(providerID)
	if err != nil || !ok || t.Provider != providerID {
		return cp.Trigger{}, scm.Provider{}, fmt.Errorf("%w: %w", ErrUnauthorizedHook, cp.ErrNotFound)
	}
	secrets := a.hookSecrets(t.ID)
	for i, secret := range secrets {
		if p.VerifyHook(scm.HookSecret{Value: secret, Hash: hashSecret(secret)}, header, body) {
			a.noteOldSecret(ctx, &t, i > 0)
			return t, p, nil
		}
	}
	if drawnSecret(t) && p.VerifyHook(scm.HookSecret{Value: secrets[0], Hash: t.SecretHash}, header, body) {
		return t, p, nil
	}
	return cp.Trigger{}, scm.Provider{}, ErrUnauthorizedHook
}

// refused mostra a recusa ao dono: quase sempre é o segredo colado errado.
func (a *Service) refused(ctx context.Context, triggerID string, err error) error {
	a.log.Warn("webhook recusado", "gatilho", triggerID, "erro", err)
	if errors.Is(err, ErrUnauthorizedHook) {
		err = ErrUnauthorizedHook // o detalhe só interessa ao registro
	}
	a.RecordEvent(ctx, triggerID, "recusado: "+err.Error())
	return err
}

// record executa handle, se o gatilho ainda pode trabalhar no repositório dele, e
// guarda o resultado para o dono ver.
func (a *Service) record(ctx context.Context, t cp.Trigger, handle func() (Outcome, error)) (Outcome, error) {
	var out Outcome
	err := a.accounts.CheckRepo(ctx, t.RepoUse())
	if err == nil {
		out, err = handle()
	}
	var missing *cp.AccountMissingError
	var denied *cp.RepoDeniedError
	switch {
	case errors.As(err, &missing): // quem resolve é o dono, escolhendo ou conectando uma conta
		a.stopped(t, missing)
		out, err = done("não tratado: %s", missing)
	case errors.As(err, &denied):
		a.stopped(t, denied)
		out, err = done("não tratado: %s", denied)
	}
	if err != nil {
		a.log.Error("evento não tratado", "gatilho", t.ID, "erro", err)
		return out, err
	}
	if !out.quiet {
		note := ""
		if t.OldSecret {
			note = oldSecretNote
		}
		a.RecordEvent(ctx, t.ID, out.Result+note)
	}
	if out.next != nil {
		a.inBackground(out.next)
	}
	return out, nil
}

// noticeGap é de quanto em quanto tempo o dono é avisado de novo da mesma parada.
const noticeGap = 24 * time.Hour

// notice é uma parada já avisada.
type notice struct {
	reason string
	at     time.Time
}

// stopped avisa o dono de que o gatilho ou agendamento perdeu a conta com que
// trabalhava. Os eventos continuam chegando: a mesma parada avisa uma vez por dia.
func (a *Service) stopped(t cp.Trigger, err error) {
	if !cp.AccountLost(err) {
		return
	}
	now := notice{err.Error(), time.Now()}
	if last, ok := a.warned.Swap(t.ID, now); ok && last.(notice).reason == now.reason && now.at.Sub(last.(notice).at) < noticeGap {
		a.warned.Store(t.ID, last)
		return
	}
	a.svc.NotifyTriggerStopped(t, now.reason)
}

// unrelated responde aos eventos que o gatilho não usa, como pushes. Eles só
// aparecem para o dono enquanto nada mais chegou: mostram que o webhook funciona.
func unrelated(t cp.Trigger) Outcome {
	return Outcome{Result: "ignorado: só issues com a label e comentários acionam o agente", quiet: t.LastEventAt != nil}
}

// sameProject confere se o evento é do repositório do gatilho.
func sameProject(t cp.Trigger, project string) bool {
	own, err := scm.ProjectPath(t.RepoURL, t.RepoURL)
	return err == nil && strings.EqualFold(own, project)
}

const (
	otherRepo  = "ignorado: o evento é de outro repositório"
	notAllowed = "ignorado: %s não pode acionar, autor não autorizado"
)

func (a *Service) receiveIssue(ctx context.Context, t cp.Trigger, ev scm.IssueEvent) (Outcome, error) {
	if sameProject(t, ev.Project) {
		if out, handled, err := a.receiveCard(ctx, t, ev); handled {
			return out, err
		}
	}
	if !(ev.Opened && t.Listen == cp.ListenAll) && !ev.HasLabel(t.Label) {
		return done("ignorado: a issue não recebeu a label %s", t.Label)
	}
	if !sameProject(t, ev.Project) {
		return done(otherRepo)
	}
	how := cp.AskedByIssue
	if t.Listen != cp.ListenAll { // quem escuta tudo não precisa da label, e tirá-la não desfaz nada
		how = cp.AskedByLabel
	}
	task, err := a.StartIssueTask(ctx, t, IssueInput{
		Project: ev.Project, IID: ev.IID, Title: ev.Title, Description: ev.Description, URL: ev.URL, Author: ev.Author, Opener: ev.Opener, How: how,
	})
	switch {
	case errors.Is(err, cp.ErrConflict):
		return done("ignorado: a issue já tem uma tarefa; comente nela para falar com o agente")
	case errors.Is(err, ErrAgentNote):
		return Outcome{quiet: true}, nil
	case errors.Is(err, cp.ErrForbidden):
		return done(notAllowed, ev.Author)
	case err != nil:
		return Outcome{}, err
	}
	return started(task)
}

func (a *Service) receiveNote(ctx context.Context, t cp.Trigger, ev scm.NoteEvent) (Outcome, error) {
	if t.Review != nil && ev.MRIID > 0 && sameProject(t, ev.Project) && asksReview(t, ev.Body) {
		return a.receiveReviewRequest(ctx, t, ev)
	}
	if ev.Fork {
		return done("ignorado: o pedido de revisão vem de um fork")
	}
	if !sameProject(t, ev.Project) {
		return done(otherRepo)
	}
	err := a.HandleNote(ctx, t, NoteInput{
		Project: ev.Project, MRIID: ev.MRIID, IssueIID: ev.IssueIID, Title: ev.Title, Description: ev.Description, URL: ev.URL,
		SourceBranch: ev.Branch, Author: ev.Author, Opener: ev.Opener, Body: ev.Body, Location: ev.Location, At: ev.At,
	})
	switch {
	case errors.Is(err, ErrAgentNote):
		return Outcome{quiet: true}, nil
	case errors.Is(err, ErrNoteIgnored):
		return done("%s", err)
	case errors.Is(err, cp.ErrForbidden):
		return done(notAllowed, ev.Author)
	case err != nil:
		return Outcome{}, fmt.Errorf("%w: %w", ErrDelivery, err)
	}
	return done("ok: comentário entregue ao agente")
}

func (a *Service) receiveClose(ctx context.Context, t cp.Trigger, ev scm.CloseEvent) (Outcome, error) {
	if !sameProject(t, ev.Project) {
		return unrelated(t), nil
	}
	if ev.Branch != "" { // o acompanhamento do CI acaba quando ele vê a mudança fechada
		if _, err := a.store.WakeFixes(ctx, t.ID, ev.Branch, time.Now()); err != nil {
			return Outcome{}, err
		}
	}
	stopped, err := a.interruptReview(ctx, t, ev.MRIID)
	if err != nil {
		return Outcome{}, err
	}
	err = a.HandleClose(ctx, t, CloseInput{
		Project: ev.Project, MRIID: ev.MRIID, URL: ev.URL, Branch: ev.Branch, Merged: ev.Merged, Author: ev.Author,
	})
	switch {
	case errors.Is(err, cp.ErrNotFound) && stopped:
		return done("ok: a mudança fechou, e a revisão dela parou")
	case errors.Is(err, cp.ErrNotFound): // não é de uma tarefa
		return unrelated(t), nil
	case errors.Is(err, ErrAgentNote):
		return Outcome{quiet: true}, nil
	case errors.Is(err, cp.ErrForbidden):
		return done("ignorado: %s fechou o MR, mas não pode acionar o agente", ev.Author)
	case errors.Is(err, ErrNoteIgnored):
		return done("%s", err)
	case err != nil:
		return Outcome{}, err
	case ev.Merged:
		return done("ok: merge feito, tarefa concluída")
	}
	return done("ok: agente avisado de que o MR foi recusado")
}
