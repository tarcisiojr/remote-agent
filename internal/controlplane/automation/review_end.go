package automation

import (
	"context"
	"errors"
	"fmt"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/scm"
)

// Este arquivo cuida de como uma revisão termina, é interrompida ou espera para tentar
// de novo.

// maxReviewTries é quantas vezes se tenta o que falhou por fora: o servidor de código que
// não respondeu ou a vaga que a pessoa tomou.
const maxReviewTries = 5

// maxReviewWait limita a espera que cresce entre as tentativas.
const maxReviewWait = time.Hour

// reviewStart é quanto o agente tem para ler a mudança. Sem login, ou parado numa pergunta,
// ele nunca a lê, e esperar o prazo inteiro só esconderia o motivo.
const reviewStart = 5 * time.Minute

// maxStale é quantas vezes se espera o servidor mostrar os commits que o evento trouxe.
const maxStale = 5

// maxUnready é quantas vezes se espera o servidor calcular o diff.
const maxUnready = 60

const changeClosed = "a mudança foi fechada ou mesclada"

var (
	// errReviewEnded é a revisão que terminou antes de o agente começar.
	errReviewEnded = errors.New("a revisão terminou")
	errClosed      = errors.New(changeClosed)
	errStale       = errors.New("o servidor de código ainda não mostra os commits novos da mudança")
)

// due diz se já é hora de tentar de novo.
func due(r cp.Review) bool { return r.RetryAt == nil || !time.Now().Before(*r.RetryAt) }

// retryReview deixa a revisão para depois. A espera cresce a cada tentativa e nunca é
// menor que a que o servidor pediu.
func (a *Service) retryReview(ctx context.Context, r cp.Review, cause error) {
	a.log.WarnContext(ctx, "a revisão parou; tentando de novo depois", "revisao", r.ID, "estado", r.State, "erro", cause)
	state := r.State
	a.noteReview(ctx, r.ID, func(r *cp.Review) error {
		if r.State != state {
			return errUnchanged
		}
		wait := a.ReviewRetry
		if errors.Is(cause, scm.ErrChangeNotReady) || errors.Is(cause, errStale) {
			r.Unready++
		} else {
			wait = min(a.ReviewRetry<<(2*r.Tries), maxReviewWait) // 1, 4, 16 e 60 minutos
			r.Tries++
		}
		at := time.Now().UTC().Add(wait)
		if asked := scm.RetryAt(cause); asked.After(at) {
			at = asked
		}
		r.RetryAt, r.Detail = &at, cause.Error()
		return nil
	})
}

// noteReview muda a revisão quando ninguém depende do resultado: a rodada seguinte de
// Reviews trata o que não foi gravado.
func (a *Service) noteReview(ctx context.Context, id string, change func(r *cp.Review) error) {
	_, err := a.changeReview(ctx, id, change)
	if err != nil && !errors.Is(err, errUnchanged) && !errors.Is(err, cp.ErrNotFound) {
		a.log.WarnContext(ctx, "a revisão não foi atualizada", "revisao", id, "erro", err)
	}
}

// gaveUp diz se não vale mais tentar.
func gaveUp(r cp.Review, err error) bool {
	if errors.Is(err, errStale) {
		return false // checkWanted tem o limite
	}
	if errors.Is(err, scm.ErrChangeNotReady) {
		return r.Unready >= maxUnready
	}
	return hopeless(err) || r.Tries+1 >= maxReviewTries
}

// giveUp encerra a revisão que não deu certo e tenta contar no MR. reason é público.
func (a *Service) giveUp(ctx context.Context, j reviewJob, reason, detail string, err error) {
	if j.client == nil || errors.Is(err, errReviewOff) { // sem conta ou sem licença para comentar
		_ = a.endReview(ctx, j, cp.ReviewFailed, detail)
		return
	}
	_ = a.failReview(ctx, j, reason, detail)
}

// release tira da revisão o que é só da tentativa que acabou.
func release(r *cp.Review) {
	r.SandboxID, r.Deadline, r.StartBy, r.RetryAt, r.Tries, r.Unready = "", nil, nil, nil, 0, 0
	r.Change, r.Files, r.Result, r.RequestedBy = nil, nil, nil, ""
}

// endReview encerra a revisão e apaga a sandbox. Se outra ponta ou outro pedido esperava,
// entra na fila. Devolve sempre errReviewEnded, para quem ainda ia continuar.
func (a *Service) endReview(ctx context.Context, j reviewJob, state, detail string) error {
	var sandboxID string
	r, err := a.changeReview(ctx, j.ID, func(r *cp.Review) error {
		// Na fila, um evento pode ter trocado a ponta ou o pedido depois da leitura.
		if r.State != j.State || r.State == cp.ReviewWaiting && (r.Head != j.queued || r.RequestedBy != j.RequestedBy) {
			return errReviewClosed
		}
		sandboxID = r.SandboxID
		release(r)
		r.Head, r.Title, r.URL = j.Head, j.Title, j.URL
		if state == cp.ReviewDone {
			r.Reviewed = r.Head
		}
		next, by := r.Next, r.NextBy
		r.State, r.Detail, r.Next, r.NextBy = state, detail, "", ""
		if next != "" && next != r.Head || by != "" {
			r.State, r.Head, r.RequestedBy, r.Detail = cp.ReviewWaiting, next, by, ""
		}
		return nil
	})
	if errors.Is(err, errReviewClosed) || errors.Is(err, cp.ErrNotFound) {
		return errReviewEnded
	}
	if err != nil { // a rodada seguinte de Reviews a encontra
		a.log.WarnContext(ctx, "a revisão não foi encerrada", "revisao", j.ID, "erro", err)
		return errReviewEnded
	}
	if detail != "" {
		a.RecordEvent(ctx, j.TriggerID, fmt.Sprintf("atenção: a revisão de %s não terminou: %s", a.changeName(j), detail))
	}
	a.dropReviewer(ctx, sandboxID)
	if r.State == cp.ReviewWaiting {
		a.inBackground(func(ctx context.Context) { a.startReview(ctx, r.ID, &reviewRooms{full: rooms{}}) })
	}
	return errReviewEnded
}

// skipReview encerra o que não chegou a ser revisado. A ponta é esquecida: se a mudança
// reabrir ou sair de rascunho, ela é revisada.
func (a *Service) skipReview(ctx context.Context, j reviewJob, detail string) error {
	j.Head = ""
	return a.endReview(ctx, j, cp.ReviewFailed, detail)
}

// interruptReview para a revisão de um MR que fechou, sem publicar nada.
func (a *Service) interruptReview(ctx context.Context, t cp.Trigger, iid int) (bool, error) {
	r, err := a.store.FindReview(ctx, reviewRepo(t), iid)
	if errors.Is(err, cp.ErrNotFound) || err == nil && r.TriggerID != t.ID {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	sandboxID := ""
	_, err = a.changeReview(ctx, r.ID, func(r *cp.Review) error {
		if !r.Open() {
			return errUnchanged
		}
		sandboxID = r.SandboxID
		release(r)
		r.State, r.Detail, r.Head, r.Next, r.NextBy = cp.ReviewFailed, changeClosed, "", "", ""
		return nil
	})
	if errors.Is(err, errUnchanged) {
		return false, nil
	}
	if err == nil {
		a.dropReviewer(ctx, sandboxID)
	}
	return err == nil, err
}

func (a *Service) dropReviewer(ctx context.Context, sandboxID string) {
	if sandboxID == "" {
		return
	}
	sb, err := a.store.GetSandbox(ctx, sandboxID)
	if err == nil {
		err = a.svc.DropLocked(ctx, sb)
	}
	if err != nil && !errors.Is(err, cp.ErrNotFound) { // Reviews tenta de novo
		a.log.WarnContext(ctx, "a sandbox do revisor não foi apagada", "sandbox", sandboxID, "erro", err)
	}
}
