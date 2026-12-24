package automation

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/authorship"
	"remote-agents/internal/controlplane/scm"
)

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
	// queued é a ponta com que a revisão estava na fila.
	queued string
}

// load põe em j a revisão lida ou gravada agora. O que outra conta publicou, a de agora
// pode não poder editar: os ids são esquecidos, e o texto dos comentários fica.
func (j *reviewJob) load(r cp.Review) {
	if account := j.account.ID + "/" + j.account.Username; r.Account != account {
		r.Account, r.Note, r.Comments = account, "", slices.Clone(r.Comments)
		for i := range r.Comments {
			r.Comments[i].ID, r.Comments[i].Thread = "", ""
		}
	}
	j.Review = r
}

func (a *Service) reviewJob(ctx context.Context, r cp.Review) (reviewJob, error) {
	j := reviewJob{Review: r, queued: r.Head}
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
	j.load(r)
	return j, nil
}

// hopeless diz se tentar de novo não resolve: falta permissão, conta ou o próprio MR.
func hopeless(err error) bool {
	var missing *cp.AccountMissingError
	return errors.Is(err, errReviewOff) || errors.Is(err, cp.ErrForbidden) || errors.Is(err, cp.ErrInvalidInput) || errors.As(err, &missing) || cp.RepoDenied(err) ||
		errors.Is(err, scm.ErrUnauthorized) && scm.Refused(err) || scm.StatusOf(err) == 404
}

// startReview começa a revisão que espera, se houver lugar. known é o que a rodada já
// sabe das vagas.
func (a *Service) startReview(ctx context.Context, id string, known *reviewRooms) {
	defer a.lockTask(id)()
	r, err := a.store.GetReview(ctx, id)
	if err != nil || r.State != cp.ReviewWaiting || !due(r) {
		return // apagada com o gatilho, ou outro chegou antes
	}
	j, err := a.reviewJob(ctx, r)
	if err == nil {
		err = a.prepareReview(ctx, &j, known)
	}
	var wait *waitError
	switch {
	case err == nil:
		a.runReview(ctx, j)
	case errors.As(err, &wait):
		a.holdReview(ctx, r, wait)
	case errors.Is(err, errReviewEnded):
	case gaveUp(r, err):
		a.giveUp(ctx, j, "não foi possível ler a mudança no servidor de código", err.Error(), err)
	default:
		a.retryReview(ctx, r, err)
	}
}

// waitError é a revisão que continua na fila.
type waitError struct {
	reason string
	budget bool   // falta verba no time
	waits  string // cp.ReasonLimit e os outros; vazio, o que só reason diz
}

func (e *waitError) Error() string { return e.reason }

func (a *Service) holdReview(ctx context.Context, r cp.Review, wait *waitError) {
	waits := cmp.Or(wait.waits, cp.ReasonOther)
	if r.Detail == wait.reason && r.NoBudget == wait.budget && r.Waits == waits {
		return
	}
	if wait.budget && !r.NoBudget {
		a.svc.BudgetBlocked()
	}
	a.noteReview(ctx, r.ID, func(r *cp.Review) error {
		if r.State != cp.ReviewWaiting {
			return errUnchanged
		}
		r.Detail, r.NoBudget = wait.reason, wait.budget
		r.WaitFor(waits, time.Now())
		return nil
	})
}

// noRoom é o motivo da espera por lugar. Com um limite em um, ela não acaba sozinha.
func noRoom(err error) *waitError {
	out := reviewerWait(err)
	out.waits, _ = cp.WaitReason(err)
	return out
}

func reviewerWait(err error) *waitError {
	var full *cp.RunningLimitError
	var team *cp.TeamRunningLimitError
	var budget *cp.TeamBudgetError
	switch {
	case errors.As(err, &budget):
		return &waitError{reason: waitDetail(err), budget: true}
	case errors.As(err, &team) && team.Limit == 1:
		return &waitError{reason: "o limite do time é de uma sandbox ligada, e o revisor precisa de uma vaga além da que fica livre para as pessoas. Quem administra pode aumentá-lo em Uso"}
	case errors.As(err, &team):
		return &waitError{reason: waitDetail(err) + ", e o revisor só começa se ainda sobrar uma livre"}
	case errors.As(err, &full) && full.Limit == 1:
		return &waitError{reason: "o limite é de uma sandbox ligada por pessoa, e o revisor precisa de uma vaga além da que fica livre para o dono. Quem administra pode aumentá-lo em Tempos e limites"}
	}
	return &waitError{reason: "esperando uma vaga: o revisor só começa se ainda sobrar uma livre para o dono do gatilho"}
}

// reviewRooms guarda, numa rodada, a falta de lugar: somar o gasto do time para cada
// revisão da fila custaria caro. Que há lugar não é guardado, porque a primeira o ocupa.
type reviewRooms struct {
	mu   sync.Mutex
	full rooms
}

func (a *Service) reviewerRoom(ctx context.Context, j *reviewJob, known *reviewRooms) error {
	known.mu.Lock()
	defer known.mu.Unlock()
	key := roomKey{j.owner.ID, j.trigger.TeamID, j.NoBudget}
	if err := known.full[key]; err != nil {
		return err
	}
	err := a.svc.ReviewerRoom(ctx, key.owner, key.team, key.sure)
	if err != nil {
		known.full[key] = err
	}
	return err
}

// prepareReview confere a vaga e o limite, lê a mudança e marca a revisão como começada.
func (a *Service) prepareReview(ctx context.Context, j *reviewJob, known *reviewRooms) error {
	if err := a.reviewerRoom(ctx, j, known); cp.NoRoom(err) {
		return noRoom(err)
	} else if err != nil && j.NoBudget { // sem saber o gasto, continua como está
		a.log.WarnContext(ctx, "não foi possível conferir se a revisão já pode começar", "revisao", j.ID, "erro", err)
		return &waitError{reason: j.Detail, budget: true, waits: cp.ReasonTeamBudget}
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
	change.Title, change.Description = cleanText(change.Title), cleanText(change.Description)
	j.Head, j.Title, j.URL = change.Head, change.Title, change.URL
	if err := a.checkWanted(ctx, *j, change); err != nil {
		return err
	}
	if err := a.canComment(ctx, *j); err != nil {
		return err
	}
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
		return &waitError{reason: "a mudança recebeu commits durante a leitura"}
	}
	j.Change, j.Files = &change, cleanFiles(files)
	if !reviewable(j.Files) {
		return a.failReview(ctx, *j, "a mudança não acrescenta linhas de texto que dê para comentar", "")
	}
	return a.beginReview(ctx, j)
}

// checkWanted encerra a revisão que a mudança, como está agora, não deve ter.
func (a *Service) checkWanted(ctx context.Context, j reviewJob, change scm.Change) error {
	automatic := j.RequestedBy == ""
	switch {
	case !change.Open:
		return a.skipReview(ctx, j, changeClosed)
	case automatic && change.Draft:
		return a.skipReview(ctx, j, "a mudança voltou a ser rascunho")
	case automatic && change.Fork:
		return a.skipReview(ctx, j, "a mudança vem de um fork, e ninguém pediu a revisão")
	case j.queued != "" && j.queued != change.Head && j.Unready < maxStale && (change.Head == j.Reviewed || j.trigger.Review.EveryPush):
		// O evento pode chegar antes de o servidor atualizar o MR. Se é a mudança que está
		// adiante, o evento dela acaba com a espera; o limite é para o que não vier.
		return errStale
	case change.Head == j.Reviewed:
		if !automatic {
			a.RecordEvent(ctx, j.TriggerID, fmt.Sprintf("ignorado: a última versão de %s já foi revisada", a.changeName(j)))
		}
		return a.endReview(ctx, j, cp.ReviewDone, "")
	case !change.Fork:
		return nil
	}
	maintains, err := j.client.Maintains(ctx, j.account.BaseURL, j.account.Token, j.project, j.RequestedBy)
	if err != nil {
		return fmt.Errorf("conferindo quem pediu a revisão: %w", err)
	}
	if !maintains {
		return a.skipReview(ctx, j, fmt.Sprintf("a mudança vem de um fork, e %s não administra o repositório", j.RequestedBy))
	}
	return nil
}

// canComment encerra a revisão sem permissão para comentar nas linhas. O aviso fica no
// gatilho: sem ela, pode não dar para avisar na mudança. Na dúvida, a revisão segue.
func (a *Service) canComment(ctx context.Context, j reviewJob) error {
	report, err := j.client.Permissions(ctx, j.account.BaseURL, j.account.Token, []string{j.project})
	if err != nil {
		a.log.WarnContext(ctx, "não deu para conferir se a conta pode comentar na mudança", "revisao", j.ID, "erro", err)
		return nil
	}
	for _, p := range report.Permissions {
		if p.Key == scm.KeyMergeRequests && p.State == scm.PermissionMissing {
			return a.endReview(ctx, j, cp.ReviewFailed, "a conta de código não pode comentar na mudança. "+p.Detail)
		}
	}
	return nil
}

// beginReview marca a revisão como começada. Só uma do gatilho passa por aqui de cada
// vez: as que começam juntas contam umas às outras no limite por hora.
func (a *Service) beginReview(ctx context.Context, j *reviewJob) error {
	defer a.lockTask("revisões de " + j.trigger.ID)()
	if err := a.reviewRate(ctx, j.trigger); err != nil {
		return err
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
		if r.Head != j.queued { // um push chegou durante a leitura
			r.Next = r.Head
		}
		if r.Next == j.Head {
			r.Next = ""
		}
		r.State, r.Starts, r.Detail, r.NoBudget, r.RetryAt, r.Unready = cp.ReviewStarting, starts, "", false, nil, 0
		r.Head, r.Title, r.URL, r.Change, r.Files = j.Head, j.Title, j.URL, j.Change, j.Files
		r.WaitFor("", time.Now())
		return nil
	})
	if err == nil {
		j.load(saved)
	}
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
		return &waitError{reason: fmt.Sprintf("o gatilho chegou ao limite de %d revisões por hora", limits.EventsPerHour)}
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
		a.requeueReview(ctx, j.Review, noRoom(err), false)
		return
	case errors.Is(err, cp.ErrForkLogin):
		_ = a.failReview(ctx, j, "a mudança vem de um fork, e o agente configurado precisa de um login ou de uma chave, que as regras da organização não deixam levar a um fork", err.Error())
		return
	case err != nil:
		_ = a.failReview(ctx, j, "o ambiente do revisor não abriu", err.Error())
		return
	}
	err = a.stepReview(ctx, &j, func(r *cp.Review) { r.SandboxID = sb.ID })
	if errors.Is(err, errReviewClosed) { // o MR fechou enquanto ela era criada
		a.dropReviewer(ctx, sb.ID)
		return
	}
	if err == nil {
		err = a.waitReady(ctx, sb.ID)
	}
	if errors.Is(err, cp.ErrNotFound) { // cedeu a vaga, ou o gatilho foi apagado
		a.requeueReview(ctx, j.Review, &waitError{reason: "a vaga foi usada por outra sandbox", waits: cp.ReasonLimit}, true)
		return
	}
	if err == nil {
		err = a.openReviewer(ctx, &j, sb)
	}
	if err != nil {
		_ = a.failReview(ctx, j, "o ambiente do revisor não abriu", err.Error())
	}
}

// stepReview grava um passo da revisão, se ela ainda está no estado de j.
func (a *Service) stepReview(ctx context.Context, j *reviewJob, step func(r *cp.Review)) error {
	r, err := a.changeReview(ctx, j.ID, func(r *cp.Review) error {
		if r.State != j.State {
			return errReviewClosed
		}
		step(r)
		return nil
	})
	if err == nil {
		j.load(r)
	}
	return err
}

func (a *Service) openReviewer(ctx context.Context, j *reviewJob, sb cp.Sandbox) error {
	cmd, err := a.svc.ReviewCommand(ctx, j.owner, sb, cp.TaskCommandRequest{
		Agent: j.trigger.Agent, PermissionMode: j.trigger.PermissionMode, Conversation: taskConversation(sb.ID), Prompt: reviewPrompt(*j),
	})
	if err != nil {
		return err
	}
	// Antes de abrir: o agente pode entregar em seguida.
	err = a.stepReview(ctx, j, func(r *cp.Review) {
		now := time.Now().UTC()
		r.State, r.Deadline = cp.ReviewRunning, new(now.Add(time.Duration(j.policy.MaxMinutes.Value)*time.Minute))
		r.StartBy = new(now.Add(reviewStart))
	})
	if err != nil {
		return err
	}
	_, err = a.svc.OpenSession(ctx, a.sessions, sb, cp.SessionRequest{Name: "revisao", Launch: cmd, Mark: a.reviewMark(ctx, *j)})
	if err == nil {
		a.countPlaybook(ctx, j.trigger)
	}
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
func (a *Service) requeueReview(ctx context.Context, r cp.Review, wait *waitError, counts bool) {
	a.noteReview(ctx, r.ID, func(r *cp.Review) error {
		if !r.Open() || r.State == cp.ReviewPublishing {
			return errUnchanged
		}
		if counts {
			r.Tries++
		}
		if len(r.Starts) > 0 && !counts { // não chegou a começar
			r.Starts = r.Starts[1:]
		}
		r.State, r.Detail, r.SandboxID, r.Deadline, r.StartBy, r.Change, r.Files = cp.ReviewWaiting, wait.reason, "", nil, nil, nil, nil
		r.WaitFor(wait.waits, time.Now())
		return nil
	})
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
	known := &reviewRooms{full: rooms{}}
	for _, r := range open {
		a.followReview(ctx, r, known)
	}
	for _, sb := range sandboxes {
		if r, err := a.store.GetReview(ctx, sb.ReviewID()); err == nil && r.Open() && (r.SandboxID == sb.ID || r.State == cp.ReviewStarting) || err != nil && !errors.Is(err, cp.ErrNotFound) {
			continue
		}
		a.dropReviewer(ctx, sb.ID)
	}
	return nil
}

func (a *Service) followReview(ctx context.Context, r cp.Review, known *reviewRooms) {
	if !due(r) {
		return
	}
	now := time.Now()
	switch r.State {
	case cp.ReviewWaiting:
		a.inBackground(func(ctx context.Context) { a.startReview(ctx, r.ID, known) })
	case cp.ReviewStarting:
		if now.Sub(r.UpdatedAt) > a.ReadyTimeout+2*time.Minute {
			a.dropReviewer(ctx, r.SandboxID)
			a.requeueReview(ctx, r, &waitError{reason: "a sandbox não ficou pronta a tempo"}, true)
		}
	case cp.ReviewPublishing:
		if r.RetryAt != nil || now.Sub(r.UpdatedAt) > a.ReviewRetry {
			a.inBackground(func(ctx context.Context) { a.publishReview(ctx, r.ID) })
		}
	case cp.ReviewRunning:
		a.watchReviewer(ctx, r, now)
	}
}

// watchReviewer encerra a revisão que passou do prazo, perdeu a sandbox ou tem o agente
// parado antes de começar.
func (a *Service) watchReviewer(ctx context.Context, r cp.Review, now time.Time) {
	defer a.lockTask(r.ID)() // o agente pode estar entregando
	r, err := a.store.GetReview(ctx, r.ID)
	if err != nil || r.State != cp.ReviewRunning {
		return
	}
	sb, err := a.store.GetSandbox(ctx, r.SandboxID)
	gone := errors.Is(err, cp.ErrNotFound) || err == nil && sb.State != cp.StateRunning
	late := r.Deadline == nil || now.After(*r.Deadline)
	stuck := r.StartBy != nil && now.After(*r.StartBy)
	if !gone && !late && !stuck {
		return
	}
	if gone && !late && r.Tries+1 < maxReviewTries {
		a.dropReviewer(ctx, r.SandboxID)
		a.requeueReview(ctx, r, &waitError{reason: "a vaga foi usada por outra sandbox", waits: cp.ReasonLimit}, true)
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
	if stuck {
		_ = a.failReview(ctx, j, fmt.Sprintf("o agente não começou a ler a mudança em %d minutos", int(reviewStart.Minutes())),
			"o agente não começou. Abra uma sandbox com ele e veja se ele pede login ou outra confirmação; depois, comente para pedir outra revisão")
		return
	}
	_ = a.failReview(ctx, j, fmt.Sprintf("o agente não entregou a revisão em %d minutos", j.policy.MaxMinutes.Value), "o prazo acabou; confira se o agente entrou na conta dele e se usa as ferramentas da plataforma")
}

// recoverReviews devolve à fila o que a queda da plataforma interrompeu. O agente que já
// lia continua: a sandbox dele não caiu. O que ainda não leu pode ter tentado com a
// plataforma parada, e a espera por ele recomeça.
func (a *Service) recoverReviews(ctx context.Context) error {
	open, err := a.store.OpenReviews(ctx)
	if err != nil {
		return err
	}
	for _, r := range open {
		if r.State == cp.ReviewStarting {
			a.dropReviewer(ctx, r.SandboxID)
			a.requeueReview(ctx, r, &waitError{reason: "a plataforma reiniciou"}, true)
			continue
		}
		if r.StartBy == nil {
			continue
		}
		a.noteReview(ctx, r.ID, func(r *cp.Review) error {
			if r.StartBy == nil {
				return errUnchanged
			}
			r.StartBy = new(time.Now().UTC().Add(reviewStart))
			return nil
		})
	}
	return nil
}
