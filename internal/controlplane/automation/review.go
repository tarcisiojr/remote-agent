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
	"remote-agents/internal/controlplane/authorship"
	"remote-agents/internal/controlplane/scm"
	"remote-agents/internal/ids"
)

// Este arquivo decide quando um MR ou PR é revisado. Quem abre a sandbox é
// review_run.go, e quem comenta, review_publish.go. Ver ADR 0035.

// reviewWords são os pedidos de revisão num comentário, depois da marca do gatilho.
var reviewWords = []string{"revisar", "revise", "review"}

// errReviewOff é a revisão que as regras não deixam mais fazer.
var errReviewOff = errors.New("o revisor está desligado")

// asksReview diz se o comentário pede uma revisão. A marca é sempre necessária, seja o
// que for que o gatilho escuta.
func asksReview(t cp.Trigger, body string) bool {
	text, marked := cutMention(strings.TrimSpace(body), cmp.Or(t.Mention, AgentCommandPrefix))
	return marked && !authorship.ByAgent(body) && slices.Contains(reviewWords, strings.ToLower(strings.TrimRight(text, ".!")))
}

// receiveChange trata um MR ou PR que abriu, saiu de rascunho ou recebeu commits.
func (a *Service) receiveChange(ctx context.Context, t cp.Trigger, ev scm.ChangeEvent) (Outcome, error) {
	switch {
	case t.Review == nil:
		return unrelated(t), nil
	case !sameProject(t, ev.Project):
		return done(otherRepo)
	case ev.Draft:
		return done("ignorado: a mudança é um rascunho; ela é revisada ao sair dele")
	case ev.Fork:
		return done("ignorado: a mudança vem de um fork; quem administra o repositório pode pedir a revisão")
	case ev.Kind == scm.ChangePushed && !t.Review.EveryPush:
		return done("ignorado: a revisão a cada push está desligada")
	case ev.Head == "":
		return done("ignorado: o evento não diz qual é o commit")
	}
	return a.queueReview(ctx, t, ev.IID, ev.Head, "")
}

// receiveReviewRequest trata o pedido de revisão num comentário. Ele vem de quem comanda
// o gatilho e, num fork, de quem também administra o repositório.
func (a *Service) receiveReviewRequest(ctx context.Context, t cp.Trigger, ev scm.NoteEvent) (Outcome, error) {
	account, err := a.authorize(ctx, t, ev.Author)
	switch {
	case errors.Is(err, ErrAgentNote):
		return Outcome{quiet: true}, nil
	case errors.Is(err, cp.ErrForbidden):
		return done(notAllowed, ev.Author)
	case err != nil:
		return Outcome{}, err
	}
	change, err := a.client(t).GetChange(ctx, account.BaseURL, account.Token, ev.Project, ev.MRIID)
	if err != nil {
		return Outcome{}, fmt.Errorf("lendo a mudança: %w", err)
	}
	if !change.Open {
		return done("ignorado: a mudança não está aberta")
	}
	if change.Fork {
		maintains, err := a.client(t).Maintains(ctx, account.BaseURL, account.Token, ev.Project, ev.Author)
		if err != nil {
			return Outcome{}, fmt.Errorf("conferindo quem pediu a revisão: %w", err)
		}
		if !maintains {
			return done("ignorado: a mudança vem de um fork, e %s não administra o repositório", ev.Author)
		}
	}
	return a.queueReview(ctx, t, ev.MRIID, change.Head, ev.Author)
}

// reviewRepo é o repositório do gatilho como as revisões o guardam.
func reviewRepo(t cp.Trigger) string { return strings.ToLower(cp.RepoName(t.RepoURL)) }

// queueReview põe a ponta na fila. by é quem pediu; vazio, foi automático. A mesma ponta
// só é revisada de novo a pedido, e se a revisão falhou.
func (a *Service) queueReview(ctx context.Context, t cp.Trigger, iid int, head, by string) (Outcome, error) {
	policy, err := a.svc.PolicyFor(ctx, t.TeamID)
	if err != nil {
		return Outcome{}, err
	}
	if !policy.Review.Enabled.Value {
		return done("ignorado: as regras da organização ou do time desligaram o revisor")
	}
	for range maxReviewRaces {
		r, err := a.store.FindReview(ctx, reviewRepo(t), iid)
		if errors.Is(err, cp.ErrNotFound) {
			r = cp.Review{ID: ids.New("rev-"), Repo: reviewRepo(t), IID: iid}
		} else if err != nil {
			return Outcome{}, err
		}
		if r.TriggerID != t.ID && r.TriggerID != "" {
			other, err := a.store.GetTrigger(ctx, r.TriggerID)
			if err != nil && !errors.Is(err, cp.ErrNotFound) {
				return Outcome{}, err
			}
			if err == nil && other.Review != nil || r.Open() {
				return done("ignorado: outro gatilho deste repositório já revisa a mudança")
			}
			r.Note, r.Comments = "", nil // são de outra conta, que esta pode não poder editar
		}
		busy := r.Version > 0 && r.Open()
		switch {
		case busy && r.Head == head || r.Next == head:
			return done("ignorado: esta versão já está sendo revisada")
		case r.Reviewed == head:
			return done("ignorado: esta versão já foi revisada")
		case !busy && r.Head == head && by == "":
			return done("ignorado: a revisão desta versão falhou; comente para pedir outra")
		case busy && r.State != cp.ReviewWaiting:
			r.Next, r.NextBy = head, by
		default:
			r.TriggerID, r.State, r.Head, r.Detail, r.Tries = t.ID, cp.ReviewWaiting, head, "", 0
			r.RequestedBy = cmp.Or(by, r.RequestedBy)
			if !busy {
				r.RequestedBy = by
			}
		}
		if _, err = a.store.PutReview(ctx, r); errors.Is(err, cp.ErrConflict) {
			continue // outro evento do mesmo MR chegou junto
		} else if err != nil {
			return Outcome{}, err
		}
		if r.State == cp.ReviewWaiting {
			a.inBackground(func(ctx context.Context) { a.startReview(ctx, r.ID) })
		}
		return done("ok: revisão na fila")
	}
	return Outcome{}, fmt.Errorf("%w: a revisão mudou durante o pedido", cp.ErrConflict)
}

// maxReviewRaces é quantas vezes se tenta gravar uma revisão que outro muda junto.
const maxReviewRaces = 10

// errUnchanged faz changeReview não gravar nada.
var errUnchanged = errors.New("a revisão não muda")

// changeReview lê, muda e grava a revisão. Se outro a mudou no meio, começa de novo.
func (a *Service) changeReview(ctx context.Context, id string, change func(r *cp.Review) error) (cp.Review, error) {
	var err error
	for range maxReviewRaces {
		var r cp.Review
		if r, err = a.store.GetReview(ctx, id); err != nil {
			return cp.Review{}, err
		}
		if err = change(&r); err != nil {
			return r, err
		}
		if r.Version, err = a.store.PutReview(ctx, r); !errors.Is(err, cp.ErrConflict) {
			return r, err
		}
	}
	return cp.Review{}, err
}

// TriggerReviews devolve as últimas revisões de um gatilho que a pessoa vê.
func (a *Service) TriggerReviews(ctx context.Context, user cp.User, triggerID string) ([]cp.Review, error) {
	if _, err := a.trigger(ctx, user, cp.ViewTrigger, triggerID); err != nil {
		return nil, err
	}
	return a.store.TriggerReviews(ctx, triggerID, time.Time{}, maxListedReviews)
}

const maxListedReviews = 20

// checkReview confere se o gatilho pode ter um revisor.
func (a *Service) checkReview(ctx context.Context, t cp.Trigger) error {
	if t.IsTool() || t.IsSchedule() || t.RepoURL == "" {
		return fmt.Errorf("%w: só um gatilho de repositório revisa mudanças", cp.ErrInvalidInput)
	}
	policy, err := a.svc.PolicyFor(ctx, t.TeamID)
	if err == nil && !policy.Review.Enabled.Value {
		err = fmt.Errorf("%w: as regras da organização ou do time não deixam ligar o revisor", cp.ErrForbidden)
	}
	return err
}
