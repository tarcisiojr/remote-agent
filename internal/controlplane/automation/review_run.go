package automation

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/authorship"
	"remote-agents/internal/controlplane/scm"
)

// maxReviewTries é quantas vezes se tenta de novo o que falhou por fora: o servidor de
// código que não respondeu ou a vaga que a pessoa tomou.
const maxReviewTries = 5

// reviewJob é uma revisão com o que é preciso para trabalhar nela, lido agora: a conta e
// as regras podem ter mudado desde o pedido.
type reviewJob struct {
	cp.Review
	trigger cp.Trigger
	owner   cp.User
	policy  cp.ReviewPolicy
	account cp.GitAccount
	project string
	client  scm.Client
}

func (a *Service) reviewJob(ctx context.Context, r cp.Review) (reviewJob, error) {
	j := reviewJob{Review: r}
	var err error
	if j.trigger, err = a.store.GetTrigger(ctx, r.TriggerID); err != nil {
		return j, err
	}
	policy, err := a.svc.PolicyFor(ctx, j.trigger.TeamID)
	if err != nil {
		return j, err
	}
	if j.policy = policy.Review; j.trigger.Review == nil || !j.policy.Enabled.Value {
		return j, errReviewOff
	}
	if j.owner, err = a.owner(ctx, j.trigger); err != nil {
		return j, err
	}
	if err = a.accounts.CheckRepo(ctx, j.trigger.RepoUse()); err != nil {
		return j, err
	}
	if j.account, err = a.accounts.TriggerAccount(ctx, j.trigger); err != nil {
		return j, err
	}
	if j.project, err = scm.ProjectPath(j.trigger.RepoURL, j.account.BaseURL); err != nil {
		return j, err
	}
	j.client = a.client(j.trigger)
	return j, nil
}

// hopeless diz se tentar de novo não resolve: falta permissão, conta ou o próprio MR.
func hopeless(err error) bool {
	var missing *cp.AccountMissingError
	return errors.Is(err, errReviewOff) || errors.Is(err, cp.ErrForbidden) || errors.Is(err, cp.ErrInvalidInput) || errors.As(err, &missing) || cp.RepoDenied(err) ||
		errors.Is(err, scm.ErrUnauthorized) && !errors.Is(err, scm.ErrRateLimited) || scm.StatusOf(err) == 404
}

// startReview começa a revisão que espera, se houver vaga.
func (a *Service) startReview(ctx context.Context, id string) {
	defer a.lockTask(id)()
	r, err := a.store.GetReview(ctx, id)
	if err != nil || r.State != cp.ReviewWaiting {
		return // apagada com o gatilho, ou outro chegou antes
	}
	j, err := a.reviewJob(ctx, r)
	if err == nil {
		err = a.prepareReview(ctx, &j)
	}
	var wait *waitError
	switch {
	case err == nil:
		a.runReview(ctx, j)
	case errors.As(err, &wait):
		a.holdReview(ctx, r, wait.reason)
	case errors.Is(err, errReviewEnded):
	case hopeless(err) || r.Tries+1 >= maxReviewTries:
		a.endReview(ctx, j, cp.ReviewFailed, err.Error())
	default:
		a.log.WarnContext(ctx, "a revisão não começou; tentando de novo", "revisao", id, "erro", err)
		_, _ = a.changeReview(ctx, id, func(r *cp.Review) error { r.Tries++; r.Detail = err.Error(); return nil })
	}
}

// waitError é a revisão que continua na fila.
type waitError struct{ reason string }

func (e *waitError) Error() string { return e.reason }

// errReviewEnded é a revisão que terminou antes de o agente começar.
var errReviewEnded = errors.New("a revisão terminou")

func (a *Service) holdReview(ctx context.Context, r cp.Review, reason string) {
	if r.Detail == reason {
		return
	}
	if _, err := a.changeReview(ctx, r.ID, func(r *cp.Review) error { r.Detail = reason; return nil }); err != nil {
		a.log.WarnContext(ctx, "o motivo da espera não foi guardado", "revisao", r.ID, "erro", err)
	}
}

// prepareReview confere a vaga e o limite, lê a mudança e marca a revisão como começada.
func (a *Service) prepareReview(ctx context.Context, j *reviewJob) error {
	if err := a.svc.Room(ctx, j.owner.ID, j.trigger.TeamID, false); cp.NoRoom(err) {
		return &waitError{"esperando uma vaga entre as sandboxes ligadas"}
	} else if err != nil {
		return err
	}
	if err := a.reviewRate(ctx, j.trigger); err != nil {
		return err
	}
	change, err := j.client.GetChange(ctx, j.account.BaseURL, j.account.Token, j.project, j.IID)
	if err != nil {
		return err
	}
	automatic := j.RequestedBy == ""
	switch {
	case !change.Open:
		return a.endReview(ctx, *j, cp.ReviewFailed, "a mudança foi fechada")
	case automatic && change.Draft:
		return a.endReview(ctx, *j, cp.ReviewFailed, "a mudança voltou a ser rascunho")
	case automatic && change.Fork:
		return a.endReview(ctx, *j, cp.ReviewFailed, "a mudança vem de um fork, e ninguém pediu a revisão")
	case change.Head == j.Reviewed:
		return a.endReview(ctx, *j, cp.ReviewDone, "")
	}
	j.Head, j.Title, j.URL = change.Head, change.Title, change.URL
	files, err := j.client.ChangeFiles(ctx, j.account.BaseURL, j.account.Token, j.project, j.IID, int(j.policy.MaxDiffKB.Value)<<10)
	if errors.Is(err, scm.ErrChangeTooLarge) {
		return a.failReview(ctx, *j, fmt.Sprintf("a mudança passa do limite de %d KB de diff. Divida-a em partes menores", j.policy.MaxDiffKB.Value), "")
	}
	if err != nil {
		return err
	}
	// O diff é sempre o da ponta: se ela mudou durante a leitura, os dois não combinam.
	now, err := j.client.GetChange(ctx, j.account.BaseURL, j.account.Token, j.project, j.IID)
	if err != nil {
		return err
	}
	if now.Head != change.Head {
		return &waitError{"a mudança recebeu commits durante a leitura"}
	}
	change.Title, change.Description = cleanText(change.Title), cleanText(change.Description)
	j.Title, j.Change, j.Files = change.Title, &change, cleanFiles(files)
	if !reviewable(j.Files) {
		return a.failReview(ctx, *j, "a mudança não acrescenta linhas de texto que dê para comentar", "")
	}
	saved, err := a.changeReview(ctx, j.ID, func(r *cp.Review) error {
		if r.State != cp.ReviewWaiting {
			return errReviewEnded
		}
		since := time.Now().Add(-time.Hour)
		starts := []time.Time{time.Now().UTC()}
		for _, at := range r.Starts {
			if at.After(since) {
				starts = append(starts, at)
			}
		}
		for i := range r.Comments { // o que ficou de uma tentativa que falhou nesta ponta não é desta
			if r.Comments[i].Head == j.Head {
				r.Comments[i].Head = ""
			}
		}
		if r.Next == j.Head {
			r.Next, r.NextBy = "", ""
		}
		r.State, r.Starts, r.Detail = cp.ReviewStarting, starts, ""
		r.Head, r.Title, r.URL, r.Change, r.Files = j.Head, j.Title, j.URL, j.Change, j.Files
		return nil
	})
	j.Review = saved
	return err
}

// cleanText tira o que o banco não guarda: o caractere nulo e o que não é UTF-8.
func cleanText(text string) string {
	return strings.ToValidUTF8(strings.ReplaceAll(text, "\x00", ""), "�")
}

func cleanFiles(files []scm.FileDiff) []scm.FileDiff {
	out := make([]scm.FileDiff, len(files))
	for i, f := range files {
		f.Patch = cleanText(f.Patch)
		out[i] = f
	}
	return out
}

func reviewable(files []scm.FileDiff) bool {
	for _, f := range files {
		if len(scm.AddedLines(f.Patch)) > 0 {
			return true
		}
	}
	return false
}

// reviewRate segura o gatilho que já começou revisões demais na última hora. É o mesmo
// limite dos eventos de ferramentas.
func (a *Service) reviewRate(ctx context.Context, t cp.Trigger) error {
	limits, err := a.svc.Limits(ctx)
	if err != nil {
		return err
	}
	since := time.Now().Add(-time.Hour)
	recent, err := a.store.TriggerReviews(ctx, t.ID, since, 1000)
	if err != nil {
		return err
	}
	started := 0
	for _, r := range recent {
		for _, at := range r.Starts {
			if at.After(since) {
				started++
			}
		}
	}
	if started >= limits.EventsPerHour {
		return &waitError{fmt.Sprintf("o gatilho chegou ao limite de %d revisões por hora", limits.EventsPerHour)}
	}
	return nil
}

// runReview abre a sandbox e o agente. A revisão já está em ReviewStarting.
func (a *Service) runReview(ctx context.Context, j reviewJob) {
	conn, err := a.accounts.TriggerConnection(ctx, j.trigger)
	var sb cp.Sandbox
	if err == nil {
		sb, err = a.svc.StartReviewer(ctx, j.owner, cp.ReviewerRequest{
			ReviewID: j.ID, Title: "Revisão de " + triggerName(j.trigger), Blueprint: j.trigger.Blueprint, Agent: j.trigger.Agent,
			RepoURL: j.trigger.RepoURL, ConnectionID: conn.ID, TeamID: j.trigger.TeamID, Branch: j.Change.TargetBranch, Fork: j.Change.Fork,
		})
	}
	switch {
	case cp.NoRoom(err):
		a.requeueReview(ctx, j.Review, "esperando uma vaga entre as sandboxes ligadas", false)
		return
	case errors.Is(err, cp.ErrForkLogin):
		_ = a.failReview(ctx, j, "a mudança vem de um fork, e o agente configurado precisa de um login ou de uma chave, que as regras da organização não deixam levar a um fork", err.Error())
		return
	case err != nil:
		_ = a.failReview(ctx, j, "o ambiente do revisor não abriu", err.Error())
		return
	}
	if j.Review, err = a.changeReview(ctx, j.ID, func(r *cp.Review) error { r.SandboxID = sb.ID; return nil }); err == nil {
		err = a.waitReady(ctx, sb.ID)
	}
	if errors.Is(err, cp.ErrNotFound) { // cedeu a vaga, ou o gatilho foi apagado
		a.requeueReview(ctx, j.Review, "a vaga foi usada por outra sandbox", true)
		return
	}
	if err == nil {
		err = a.openReviewer(ctx, &j, sb)
	}
	if err != nil {
		_ = a.failReview(ctx, j, "o ambiente do revisor não abriu", err.Error())
	}
}

func (a *Service) openReviewer(ctx context.Context, j *reviewJob, sb cp.Sandbox) error {
	cmd, err := a.svc.ReviewCommand(ctx, j.owner, sb, cp.TaskCommandRequest{
		Agent: j.trigger.Agent, PermissionMode: j.trigger.PermissionMode, Conversation: taskConversation(sb.ID), Prompt: reviewPrompt(*j),
	})
	if err != nil {
		return err
	}
	// Antes de abrir: o agente pode entregar em seguida.
	j.Review, err = a.changeReview(ctx, j.ID, func(r *cp.Review) error {
		r.State, r.Deadline = cp.ReviewRunning, new(time.Now().UTC().Add(time.Duration(j.policy.MaxMinutes.Value)*time.Minute))
		return nil
	})
	if err != nil {
		return err
	}
	_, err = a.svc.OpenSession(ctx, a.sessions, sb, cp.SessionRequest{Name: "revisao", Launch: cmd, Mark: a.reviewMark(ctx, *j)})
	return err
}

// reviewMark é a autoria do que o revisor publica.
func (a *Service) reviewMark(ctx context.Context, j reviewJob) authorship.Mark {
	mark := a.svc.TaskMark(ctx, j.trigger, cp.Task{}, j.owner)
	mark.Trigger = authorship.ByReview
	return mark
}

// requeueReview devolve à fila a revisão que perdeu a sandbox. counts diz se a tentativa
// conta: na falta de vaga, não.
func (a *Service) requeueReview(ctx context.Context, r cp.Review, reason string, counts bool) {
	_, err := a.changeReview(ctx, r.ID, func(r *cp.Review) error {
		if !r.Open() || r.State == cp.ReviewPublishing {
			return errUnchanged
		}
		if counts {
			r.Tries++
		}
		if len(r.Starts) > 0 && !counts { // não chegou a começar
			r.Starts = r.Starts[1:]
		}
		r.State, r.Detail, r.SandboxID, r.Deadline, r.Change, r.Files = cp.ReviewWaiting, reason, "", nil, nil, nil
		return nil
	})
	if err != nil && !errors.Is(err, errUnchanged) && !errors.Is(err, cp.ErrNotFound) {
		a.log.WarnContext(ctx, "a revisão não voltou à fila", "revisao", r.ID, "erro", err)
	}
}

// endReview encerra a revisão e apaga a sandbox. Se outra ponta esperava, ela entra na
// fila. Devolve sempre errReviewEnded, para quem ainda ia continuar.
func (a *Service) endReview(ctx context.Context, j reviewJob, state, detail string) error {
	sandboxID := j.SandboxID
	r, err := a.changeReview(ctx, j.ID, func(r *cp.Review) error {
		if r.State != j.State {
			return errReviewClosed
		}
		sandboxID = r.SandboxID
		if j.Head != "" {
			r.Head = j.Head
		}
		if state == cp.ReviewDone {
			r.Reviewed = r.Head
		}
		next, by := r.Next, r.NextBy
		r.State, r.Detail, r.Tries, r.SandboxID, r.Deadline, r.RequestedBy = state, detail, 0, "", nil, ""
		r.Change, r.Files, r.Result, r.Next, r.NextBy = nil, nil, nil, "", ""
		if next != "" && next != r.Head {
			r.State, r.Head, r.RequestedBy, r.Detail = cp.ReviewWaiting, next, by, ""
		}
		return nil
	})
	if err != nil { // a rodada seguinte de Reviews a encontra
		a.log.WarnContext(ctx, "a revisão não foi encerrada", "revisao", j.ID, "erro", err)
		return errReviewEnded
	}
	if detail != "" {
		a.RecordEvent(ctx, j.TriggerID, fmt.Sprintf("atenção: a revisão de %s não terminou: %s", a.changeName(j), detail))
	}
	a.dropReviewer(ctx, sandboxID)
	if r.State == cp.ReviewWaiting {
		a.inBackground(func(ctx context.Context) { a.startReview(ctx, r.ID) })
	}
	return errReviewEnded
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

// Reviews cuida das revisões em andamento: começa as que esperam, encerra as que
// passaram do prazo, publica de novo as que falharam e apaga as sandboxes que sobraram.
func (a *Service) Reviews(ctx context.Context) error {
	sandboxes, err := a.svc.Reviewers(ctx) // antes das revisões: a de uma nova não parece sobra
	if err != nil {
		return err
	}
	open, err := a.store.OpenReviews(ctx)
	if err != nil {
		return err
	}
	for _, r := range open {
		a.followReview(ctx, r)
	}
	for _, sb := range sandboxes {
		if r, err := a.store.GetReview(ctx, sb.ReviewID()); err == nil && r.Open() && (r.SandboxID == sb.ID || r.State == cp.ReviewStarting) || err != nil && !errors.Is(err, cp.ErrNotFound) {
			continue
		}
		a.dropReviewer(ctx, sb.ID)
	}
	return nil
}

func (a *Service) followReview(ctx context.Context, r cp.Review) {
	now := time.Now()
	switch r.State {
	case cp.ReviewWaiting:
		a.inBackground(func(ctx context.Context) { a.startReview(ctx, r.ID) })
	case cp.ReviewStarting:
		if now.Sub(r.UpdatedAt) > a.ReadyTimeout+2*time.Minute {
			a.dropReviewer(ctx, r.SandboxID)
			a.requeueReview(ctx, r, "a sandbox não ficou pronta a tempo", true)
		}
	case cp.ReviewPublishing:
		if now.Sub(r.UpdatedAt) > a.PublishRetry {
			a.inBackground(func(ctx context.Context) { a.publishReview(ctx, r.ID) })
		}
	case cp.ReviewRunning:
		a.watchReviewer(ctx, r, now)
	}
}

// watchReviewer encerra a revisão que passou do prazo ou perdeu a sandbox.
func (a *Service) watchReviewer(ctx context.Context, r cp.Review, now time.Time) {
	defer a.lockTask(r.ID)() // o agente pode estar entregando
	r, err := a.store.GetReview(ctx, r.ID)
	if err != nil || r.State != cp.ReviewRunning {
		return
	}
	sb, err := a.store.GetSandbox(ctx, r.SandboxID)
	gone := errors.Is(err, cp.ErrNotFound) || err == nil && sb.State != cp.StateRunning
	late := r.Deadline == nil || now.After(*r.Deadline)
	if !gone && !late {
		return
	}
	if gone && !late && r.Tries+1 < maxReviewTries {
		a.dropReviewer(ctx, r.SandboxID)
		a.requeueReview(ctx, r, "a vaga foi usada por outra sandbox", true)
		return
	}
	j, err := a.reviewJob(ctx, r)
	if err != nil {
		_ = a.endReview(ctx, j, cp.ReviewFailed, err.Error())
		return
	}
	if gone {
		_ = a.failReview(ctx, j, "o ambiente do revisor foi interrompido", "")
		return
	}
	_ = a.failReview(ctx, j, fmt.Sprintf("o agente não entregou a revisão em %d minutos", j.policy.MaxMinutes.Value), "o prazo acabou; confira se o agente entrou na conta dele e se usa as ferramentas da plataforma")
}

// recoverReviews devolve à fila o que a queda da plataforma interrompeu. O agente que já
// lia continua: a sandbox dele não caiu.
func (a *Service) recoverReviews(ctx context.Context) error {
	open, err := a.store.OpenReviews(ctx)
	if err != nil {
		return err
	}
	for _, r := range open {
		if r.State == cp.ReviewStarting {
			a.dropReviewer(ctx, r.SandboxID)
			a.requeueReview(ctx, r, "a plataforma reiniciou", true)
		}
	}
	return nil
}
