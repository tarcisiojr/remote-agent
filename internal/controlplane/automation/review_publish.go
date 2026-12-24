package automation

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/scm"
)

// Limites do texto de uma revisão, em caracteres.
const (
	maxReviewSummary = 4000
	maxFindingText   = 2000
)

// SubmitReview recebe a revisão do agente da sandbox. Confere tudo e recusa com o que
// corrigir; aceita, a plataforma publica em segundo plano. Só vale a primeira.
func (a *Service) SubmitReview(ctx context.Context, sandboxID string, result cp.ReviewResult) error {
	r, err := a.runningReview(ctx, sandboxID)
	if err != nil {
		return err
	}
	defer a.lockTask(r.ID)() // o prazo pode estar acabando
	j, err := a.reviewJob(ctx, r)
	if err != nil {
		return err
	}
	if result, err = checkResult(j, result); err != nil {
		return err
	}
	if err := a.svc.CheckReviewText(ctx, j.owner, sandboxID, j.trigger.Agent, result.Text()); err != nil {
		return err
	}
	_, err = a.changeReview(ctx, r.ID, func(r *cp.Review) error {
		if r.State != cp.ReviewRunning || r.SandboxID != sandboxID {
			return errReviewClosed
		}
		r.State, r.Result, r.Tries, r.RetryAt = cp.ReviewPublishing, &result, 0, nil
		return nil
	})
	if err != nil {
		return err
	}
	a.inBackground(func(ctx context.Context) { a.publishReview(ctx, r.ID) })
	return nil
}

var errReviewClosed = fmt.Errorf("%w: esta revisão já terminou; encerre", cp.ErrConflict)

// runningReview é a revisão que o agente da sandbox está fazendo.
func (a *Service) runningReview(ctx context.Context, sandboxID string) (cp.Review, error) {
	sb, err := a.svc.ReviewingSandbox(ctx, sandboxID)
	if err != nil {
		return cp.Review{}, err
	}
	r, err := a.store.GetReview(ctx, sb.ReviewID())
	if err != nil {
		return cp.Review{}, err
	}
	if r.State != cp.ReviewRunning || r.SandboxID != sandboxID || r.Deadline == nil || time.Now().After(*r.Deadline) {
		return cp.Review{}, errReviewClosed
	}
	return r, nil
}

// checkResult confere o formato da revisão e se cada comentário é de uma linha nova.
func checkResult(j reviewJob, result cp.ReviewResult) (cp.ReviewResult, error) {
	var err error
	if result.Summary, err = reviewText(result.Summary, maxReviewSummary, "summary"); err != nil {
		return result, err
	}
	if limit := int(j.policy.MaxComments.Value); len(result.Findings) > limit {
		return result, fmt.Errorf("%w: a revisão tem %d comentários e o limite é %d; envie só os mais graves", cp.ErrInvalidInput, len(result.Findings), limit)
	}
	result.Findings = slices.Clone(result.Findings)
	previous := map[int]bool{}
	for _, c := range j.Comments {
		previous[c.Number] = true
	}
	for i := range result.Findings {
		f := &result.Findings[i]
		where := fmt.Sprintf("comments[%d]", i)
		if f.Text, err = reviewText(f.Text, maxFindingText, where+".text"); err != nil {
			return result, err
		}
		if !slices.Contains(cp.FindingSeverities, f.Severity) {
			return result, fmt.Errorf("%w: %s.severity deve ser %s", cp.ErrInvalidInput, where, strings.Join(cp.FindingSeverities, ", "))
		}
		if _, ok := addedLine(j.Files, f.Path, f.Line); !ok {
			return result, fmt.Errorf("%w: %s aponta para %s:%d, que não é uma linha acrescentada pela mudança; use uma das linhas marcadas com + em read_change", cp.ErrInvalidInput, where, f.Path, f.Line)
		}
		if f.Previous != 0 {
			if !previous[f.Previous] {
				return result, fmt.Errorf("%w: %s.previous deve ser o número, ainda não usado, de um comentário anterior", cp.ErrInvalidInput, where)
			}
			delete(previous, f.Previous)
		}
	}
	slices.SortStableFunc(result.Findings, bySeverity)
	return result, nil
}

func reviewText(text string, limit int, field string) (string, error) {
	text = strings.TrimSpace(strings.ReplaceAll(text, "\r\n", "\n"))
	if text == "" || utf8.RuneCountInString(text) > limit || strings.ContainsFunc(text, cp.HiddenRune) {
		return "", fmt.Errorf("%w: %s deve ter de 1 a %d caracteres, sem caracteres invisíveis", cp.ErrInvalidInput, field, limit)
	}
	return text, nil
}

// addedLine é o conteúdo da linha, se a mudança a acrescentou.
func addedLine(files []scm.FileDiff, path string, line int) (string, bool) {
	i := slices.IndexFunc(files, func(f scm.FileDiff) bool { return f.Path == path })
	if i < 0 {
		return "", false
	}
	code, ok := scm.AddedLines(files[i].Patch)[line]
	return strings.TrimSpace(code), ok
}

// publishReview comenta no MR. Cada comentário é gravado assim que sai: se a plataforma
// cair no meio, a próxima tentativa continua dali.
func (a *Service) publishReview(ctx context.Context, id string) {
	defer a.lockTask(id)()
	r, err := a.store.GetReview(ctx, id)
	if err != nil || r.State != cp.ReviewPublishing || !due(r) || r.Result == nil || r.Change == nil {
		return
	}
	j, err := a.reviewJob(ctx, r)
	if err == nil {
		err = a.publish(ctx, &j)
	}
	switch {
	case err == nil:
		a.svc.Audit(ctx, j.owner, "review.publish", j.trigger.ID, fmt.Sprintf("%s commit=%s comentários=%d", j.URL, j.Head, len(j.Result.Findings)))
		a.RecordEvent(ctx, j.trigger.ID, fmt.Sprintf("ok: revisão publicada em %s", a.changeName(j)))
		_ = a.endReview(ctx, j, cp.ReviewDone, "")
	case errors.Is(err, errReviewClosed): // interrompida no meio
	case errors.Is(err, errClosed):
		_ = a.skipReview(ctx, j, changeClosed)
	case gaveUp(r, err):
		a.commentFailed(ctx, j.trigger, j.account, err)
		a.giveUp(ctx, j, "os comentários não puderam ser publicados", "a revisão não foi publicada: "+err.Error(), err)
	default:
		a.retryReview(ctx, r, err)
	}
}

func (a *Service) publish(ctx context.Context, j *reviewJob) error {
	now, err := j.client.GetChange(ctx, j.account.BaseURL, j.account.Token, j.project, j.IID)
	if err != nil && !errors.Is(err, scm.ErrChangeNotReady) {
		return err
	}
	if !now.Open {
		return errClosed
	}
	// Na dúvida, nada vai na linha: uma conversa aberta poderia travar o merge.
	blocks, err := j.client.ThreadsBlockMerge(ctx, j.account.BaseURL, j.account.Token, j.project, j.Change.TargetBranch)
	if err != nil {
		a.log.WarnContext(ctx, "não deu para saber se conversas abertas travam o merge; tudo vai no resumo", "revisao", j.ID, "erro", err)
	}
	for _, f := range j.Result.Findings {
		if err := a.publishFinding(ctx, j, f, !blocks && err == nil, blocks && err == nil); err != nil {
			return err
		}
	}
	if err := a.settleComments(ctx, j); err != nil {
		return err
	}
	return a.putNote(ctx, j, resultText(*j, blocks))
}

// saveComments grava o que já está publicado.
func (a *Service) saveComments(ctx context.Context, j *reviewJob) error {
	comments, numbers, note, account := j.Comments, j.Numbers, j.Note, j.Account
	return a.stepReview(ctx, j, func(r *cp.Review) {
		r.Comments, r.Numbers, r.Note, r.Account = comments, numbers, note, account
	})
}

// match acha o comentário anterior que o novo repete: o que o agente disse ou o da mesma
// linha de código. published diz que ele já saiu nesta revisão.
func match(comments []cp.PostedComment, head string, f cp.Finding, code string) (i int, published bool) {
	if i = slices.IndexFunc(comments, func(c cp.PostedComment) bool { return c.Head == head && c.Finding == f }); i >= 0 {
		return i, true
	}
	if f.Previous != 0 {
		return slices.IndexFunc(comments, func(c cp.PostedComment) bool { return c.Head != head && c.Number == f.Previous }), false
	}
	return slices.IndexFunc(comments, func(c cp.PostedComment) bool {
		return c.Head != head && c.Path == f.Path && c.Code == code && code != ""
	}), false
}

// publishFinding publica um comentário ou troca o texto do anterior. inline diz se um
// novo pode ir na linha, e blocks, que os que já estão nas linhas travam o merge: eles
// passam para o resumo, e a conversa é resolvida.
func (a *Service) publishFinding(ctx context.Context, j *reviewJob, f cp.Finding, inline, blocks bool) error {
	code, _ := addedLine(j.Files, f.Path, f.Line)
	i, published := match(j.Comments, j.Head, f, code)
	if published {
		return nil
	}
	var c cp.PostedComment
	if i >= 0 {
		c = j.Comments[i]
	} else {
		j.Numbers++
		c.Number = j.Numbers
	}
	c.Finding, c.Code, c.Head = f, code, j.Head
	if c.ID != "" && blocks {
		if _, err := a.putLine(ctx, j, c, movedText(f), true); err != nil && scm.StatusOf(err) != 404 {
			return err
		}
		c.ID, c.Thread = "", ""
	} else if c.ID != "" || inline {
		posted, err := a.putLine(ctx, j, c, findingText(f), false)
		switch status := scm.StatusOf(err); {
		case err == nil:
			c.ID, c.Thread = posted.ID, posted.Thread
		case c.ID != "" && status == 404: // alguém o apagou: fica só no resumo
			c.ID, c.Thread = "", ""
		case c.ID == "" && (status == 400 || status == 422): // a linha não aceita comentário
		default:
			return err
		}
	}
	if i >= 0 {
		j.Comments[i] = c
	} else {
		j.Comments = append(j.Comments, c)
	}
	return a.saveComments(ctx, j)
}

func (a *Service) putLine(ctx context.Context, j *reviewJob, c cp.PostedComment, text string, settled bool) (scm.LineComment, error) {
	old := c.Path
	if i := slices.IndexFunc(j.Files, func(f scm.FileDiff) bool { return f.Path == c.Path }); i >= 0 {
		old = j.Files[i].OldPath
	}
	posted, err := j.client.PutLineComment(ctx, j.account.BaseURL, j.account.Token, j.project, *j.Change, scm.LineComment{
		ID: c.ID, Thread: c.Thread, Path: c.Path, OldPath: old, Line: c.Line, Settled: settled,
		Text: a.signed(ctx, j.trigger, j.account, a.reviewMark(ctx, *j), text, ""),
	})
	if posted.Unresolved != nil {
		a.log.WarnContext(ctx, "o servidor de código não resolveu a conversa, que continua aberta", "revisao", j.ID, "comentario", c.ID, "erro", posted.Unresolved)
	}
	return posted, err
}

// settleComments marca os comentários que a revisão nova não repetiu e os esquece.
func (a *Service) settleComments(ctx context.Context, j *reviewJob) error {
	for _, c := range slices.Clone(j.Comments) {
		if c.Head == j.Head {
			continue
		}
		if c.ID != "" {
			if _, err := a.putLine(ctx, j, c, settledText(c.Finding, j.Head), true); err != nil && scm.StatusOf(err) != 404 {
				return err
			}
		}
		j.Comments = slices.DeleteFunc(slices.Clone(j.Comments), func(o cp.PostedComment) bool { return o.Number == c.Number })
		if err := a.saveComments(ctx, j); err != nil {
			return err
		}
	}
	return nil
}

// putNote escreve o resumo no comentário da revisão anterior ou, sem um, num novo.
func (a *Service) putNote(ctx context.Context, j *reviewJob, text string) error {
	text = a.signed(ctx, j.trigger, j.account, a.reviewMark(ctx, *j), text, "")
	put := func(id string) (string, error) {
		return j.client.PutChangeNote(ctx, j.account.BaseURL, j.account.Token, j.project, j.IID, id, text)
	}
	id, err := put(j.Note)
	if j.Note != "" && scm.StatusOf(err) == 404 { // alguém o apagou
		id, err = put("")
	}
	if err != nil {
		return err
	}
	j.Note = id
	return a.saveComments(ctx, j)
}

// failReview encerra a revisão e conta no MR o que aconteceu. reason é público: não traz
// nada do ambiente. detail é para quem cuida do gatilho; vazio, é o mesmo. A falha nunca
// vira um status no commit.
func (a *Service) failReview(ctx context.Context, j reviewJob, reason, detail string) error {
	if now, err := a.store.GetReview(ctx, j.ID); err != nil || now.State != j.State {
		return a.endReview(ctx, j, cp.ReviewFailed, reason) // interrompida ou apagada: nada a publicar
	}
	if err := a.putNote(ctx, &j, failureText(j, reason)); err != nil && !errors.Is(err, errReviewClosed) {
		a.commentFailed(ctx, j.trigger, j.account, err)
	}
	if detail == "" {
		detail = reason
	}
	return a.endReview(ctx, j, cp.ReviewFailed, detail)
}

// changeName é o MR ou PR como o servidor o chama: "MR !7".
func (a *Service) changeName(j reviewJob) string {
	p, _ := a.scm.ByID(j.trigger.Provider)
	return fmt.Sprintf("%s %s%d", p.Change, p.Mark, j.IID)
}
