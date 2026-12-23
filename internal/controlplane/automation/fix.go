package automation

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/cilog"
	"remote-agents/internal/controlplane/scm"
	"remote-agents/internal/ids"
)

// Este arquivo acompanha o CI dos MRs e PRs que as tarefas abriram e decide quando o
// agente recebe uma falha. Quem a entrega é fix_deliver.go. O evento do servidor só adianta
// a hora de olhar: tudo o que decide é lido na API. Ver ADR 0040.

const (
	// maxFixRound é quantas mudanças uma rodada olha.
	maxFixRound = 20
	// maxFixesAtOnce é quantas se conferem ao mesmo tempo.
	maxFixesAtOnce = 4
	// fixHorizon é por quanto tempo se olha um commit; depois, só um evento o faz.
	fixHorizon = 14 * 24 * time.Hour
	// fixPause é a espera do que uma pessoa precisa resolver.
	fixPause = time.Hour
	// maxFixJobs é quantos jobs de uma falha vão ao agente.
	maxFixJobs = 10
	// maxStopTries é quantas vezes se tenta contar no MR que a plataforma parou.
	maxStopTries = 5
	// rawFixLog é quanto do fim de um log se baixa, antes de limpá-lo.
	rawFixLog = 512 << 10
)

// errFixOff é a correção que o gatilho ou as regras não deixam mais fazer.
var errFixOff = errors.New("a correção do CI está desligada no gatilho ou pelas regras")

// checkFixRules confere se o gatilho pode corrigir o CI, com f tentativas.
func (a *Service) checkFixRules(ctx context.Context, t cp.Trigger, f *cp.TriggerFix) error {
	if t.IsTool() || t.IsSchedule() || t.RepoURL == "" {
		return fmt.Errorf("%w: só um gatilho de repositório corrige o CI", cp.ErrInvalidInput)
	}
	if f.Attempts == 0 {
		f.Attempts = cp.DefaultFixAttempts
	}
	if f.Attempts < 1 || f.Attempts > cp.MaxFixAttempts {
		return fmt.Errorf("%w: as tentativas vão de 1 a %d", cp.ErrInvalidInput, cp.MaxFixAttempts)
	}
	policy, err := a.svc.PolicyFor(ctx, t.TeamID)
	switch {
	case err != nil:
		return err
	case !policy.Fix.Enabled.Value:
		return fmt.Errorf("%w: as regras da organização ou do time não deixam corrigir o CI", cp.ErrForbidden)
	case int64(f.Attempts) > policy.Fix.MaxAttempts.Value:
		return fmt.Errorf("%w: as regras da organização ou do time deixam até %d tentativas", cp.ErrForbidden, policy.Fix.MaxAttempts.Value)
	}
	return nil
}

// followChange passa a acompanhar o CI do MR que a plataforma acabou de abrir na tarefa,
// se ele é do branch dela.
func (a *Service) followChange(ctx context.Context, task cp.Task, mr scm.CreatedMR, branch string) {
	t, err := a.store.GetTrigger(ctx, task.TriggerID)
	if err == nil && t.Fix != nil && branch == task.Branch && mr.IID > 0 {
		at := time.Now().Add(a.FixSettle)
		_, err = a.store.PutFix(ctx, cp.ChangeFix{ID: ids.New("fix-"), TaskID: task.ID, IID: mr.IID, Branch: branch, State: cp.FixWatching, CheckAt: &at, FixData: cp.FixData{URL: safeLink(t, mr.WebURL)}})
	}
	if err != nil && !errors.Is(err, cp.ErrConflict) && !errors.Is(err, cp.ErrNotFound) {
		a.log.ErrorContext(ctx, "o CI do MR não vai ser acompanhado", "tarefa", task.ID, "erro", err)
	}
}

// safeLink devolve o endereço se ele é uma página do servidor do repositório.
func safeLink(t cp.Trigger, link string) string {
	if !strings.HasPrefix(link, "https://") || !scm.SameHost(link, t.RepoURL) || strings.ContainsFunc(link, func(r rune) bool { return r <= ' ' || strings.ContainsRune("<>()[]\"'`\\", r) }) {
		return ""
	}
	return link
}

// receiveChecks trata um pipeline que terminou.
func (a *Service) receiveChecks(ctx context.Context, t cp.Trigger, ev scm.CheckEvent) (Outcome, error) {
	if t.Fix == nil || !sameProject(t, ev.Project) || ev.Branch == "" {
		return unrelated(t), nil
	}
	woken, err := a.store.WakeFixes(ctx, t.ID, ev.Branch, time.Now().Add(a.FixSettle))
	if err != nil {
		return Outcome{}, err
	}
	if woken == 0 {
		return unrelated(t), nil
	}
	return Outcome{Result: "ok: o CI de uma tarefa terminou, e a plataforma vai conferir"}, nil
}

// Fixes olha o CI das mudanças cuja hora chegou, cada uma no seu prazo: a que demora não
// atrasa as outras.
func (a *Service) Fixes(ctx context.Context) error {
	list, err := a.store.DueFixes(ctx, time.Now(), maxFixRound)
	for _, f := range list {
		if _, running := a.fixing.LoadOrStore(f.ID, true); running {
			continue
		}
		a.inBackground(func(ctx context.Context) {
			defer a.fixing.Delete(f.ID)
			select {
			case a.fixTurns <- struct{}{}:
				defer func() { <-a.fixTurns }()
				a.checkFix(ctx, f.ID)
			case <-ctx.Done():
			}
		})
	}
	return err
}

// fixJob é uma mudança acompanhada com tudo de que se precisa para agir nela.
type fixJob struct {
	cp.ChangeFix
	task    cp.Task
	trigger cp.Trigger
	owner   cp.User
	account cp.GitAccount
	client  scm.Client
	policy  cp.FixPolicy
}

// limit é quantas tentativas valem agora.
func (j fixJob) limit() int {
	return min(j.trigger.Fix.Attempts, int(j.policy.MaxAttempts.Value))
}

// loadFix junta o que a mudança precisa. A conta e o dono são conferidos a cada vez: podem
// ter perdido o acesso.
func (a *Service) loadFix(ctx context.Context, f cp.ChangeFix) (fixJob, error) {
	j := fixJob{ChangeFix: f}
	var err error
	if j.task, err = a.store.GetTask(ctx, f.TaskID); err != nil {
		return j, err
	}
	if j.trigger, err = a.store.GetTrigger(ctx, j.task.TriggerID); err != nil {
		return j, err
	}
	policy, err := a.svc.PolicyFor(ctx, j.trigger.TeamID)
	if err != nil {
		return j, err
	}
	j.policy = policy.Fix
	if j.client = a.client(j.trigger); j.client == nil {
		return j, fmt.Errorf("%w: a instalação não conhece mais o servidor do repositório", cp.ErrConflict)
	}
	if err = a.accounts.CheckRepo(ctx, j.trigger.RepoUse()); err != nil {
		return j, err
	}
	if j.owner, err = a.owner(ctx, j.trigger); err != nil {
		return j, err
	}
	j.account, err = a.accounts.TriggerAccount(ctx, j.trigger)
	return j, err
}

// nextLook é quando olhar de novo: um commit novo, a cada minuto, e um antigo, cada vez
// menos. nil, só um evento o faz.
func nextLook(f cp.ChangeFix, now time.Time) *time.Time {
	since := f.HeadAt
	if since.IsZero() {
		since = f.CreatedAt
	}
	var wait time.Duration
	switch age := now.Sub(since); {
	case age > fixHorizon:
		return nil
	case age > 24*time.Hour:
		wait = time.Hour
	case age > time.Hour:
		wait = 10 * time.Minute
	default:
		wait = time.Minute
	}
	return new(now.Add(wait))
}

// saveFix grava a mudança. false diz que outro a mudou, ou que não deu: a rodada seguinte a
// olha de novo.
func (a *Service) saveFix(ctx context.Context, f *cp.ChangeFix) bool {
	version, err := a.store.PutFix(ctx, *f)
	if err != nil {
		if !errors.Is(err, cp.ErrConflict) && !errors.Is(err, cp.ErrNotFound) {
			a.log.ErrorContext(ctx, "o acompanhamento do CI não foi gravado", "tarefa", f.TaskID, "erro", err)
		}
		return false
	}
	f.Version = version
	return true
}

// later deixa a mudança para depois, com o motivo.
func (a *Service) later(ctx context.Context, f cp.ChangeFix, detail string) {
	a.hold(ctx, f, &heldError{reason: detail})
}

// hold é later, com o que a segura.
func (a *Service) hold(ctx context.Context, f cp.ChangeFix, held *heldError) {
	now := time.Now()
	f.WaitFor(held.waits, now)
	f.Detail, f.CheckAt = held.reason, nextLook(f, now)
	a.saveFix(ctx, &f)
}

// checkFix olha uma mudança e faz o que falta.
func (a *Service) checkFix(ctx context.Context, id string) {
	f, err := a.store.GetFix(ctx, id)
	if err != nil {
		return // saiu com a tarefa, ou a rodada seguinte lê de novo
	}
	switch f.State {
	case cp.FixDone:
		f.CheckAt = nil
		a.saveFix(ctx, &f)
		return
	case cp.FixSending: // quem entregava sumiu
		a.resendFix(ctx, f)
		return
	}
	// O que se grava depois do prazo usa o contexto de fora.
	look, cancel := context.WithTimeout(ctx, a.FixTimeout)
	defer cancel()
	j, err := a.loadFix(look, f)
	if errors.Is(err, cp.ErrNotFound) && j.account.Token == "" && j.trigger.ID == "" {
		return
	}
	if f.State == cp.FixStopped {
		a.tellStopped(look, j, err)
		return
	}
	if err == nil && (j.trigger.Fix == nil || !j.policy.Enabled.Value) {
		err = errFixOff
	}
	if err == nil {
		err = a.lookAt(look, &j)
	}
	if err != nil {
		a.fixFailed(ctx, j.ChangeFix, err)
	}
}

// fixFailed deixa para depois o que não deu para conferir. Uma recusa espera alguém
// resolvê-la.
func (a *Service) fixFailed(ctx context.Context, f cp.ChangeFix, err error) {
	next := nextLook(f, time.Now())
	pause := func() {
		if next != nil {
			next = new(time.Now().Add(fixPause))
		}
	}
	switch {
	case errors.Is(err, errFixOff):
		f.Detail = errFixOff.Error()
		pause()
	case scm.StatusOf(err) == http.StatusNotFound:
		f.Detail = "o servidor de código não achou o que a plataforma pediu: não existe mais, ou a conta do gatilho não o alcança; confira o projeto e as permissões do token"
		pause()
	case scm.Refused(err):
		f.Detail = "o servidor de código não deixou a conta do gatilho ler o CI; no GitHub, o token ou o App precisa da permissão Actions, de leitura, e no GitLab, do escopo api"
		pause()
	case scm.StatusOf(err) != 0 || errors.Is(err, scm.ErrRateLimited):
		f.Detail = "o servidor de código não respondeu como esperado; a plataforma tenta de novo"
	case cp.AccountLost(err) || errors.Is(err, cp.ErrForbidden):
		f.Detail = "o gatilho está parado: a conta ou o dono dele não pode agir agora"
		pause()
	case accountStopped(err) != nil: // sem pausa: volta a olhar logo que a conta voltar
		f.Detail = accountStopped(err).Error()
	default:
		f.Detail = "não deu para conferir o CI agora; a plataforma tenta de novo"
	}
	a.log.WarnContext(ctx, "o CI da tarefa não foi conferido", "tarefa", f.TaskID, "erro", err)
	if at := scm.RetryAt(err); next != nil && at.After(*next) {
		next = &at
	}
	f.CheckAt = next
	a.saveFix(ctx, &f)
}

// lookAt lê a mudança e o CI do último commit dela.
func (a *Service) lookAt(ctx context.Context, j *fixJob) error {
	base, token, project := j.account.BaseURL, j.account.Token, j.task.Project
	change, err := j.client.GetChange(ctx, base, token, project, j.IID)
	if errors.Is(err, scm.ErrChangeNotReady) {
		a.later(ctx, j.ChangeFix, j.Detail)
		return nil
	}
	if err != nil {
		return err
	}
	switch {
	case !change.Open:
		a.endFix(ctx, j.ChangeFix, changeClosed)
		return nil
	case change.Fork || change.SourceBranch != j.Branch:
		a.endFix(ctx, j.ChangeFix, "a mudança não é mais do branch da tarefa")
		return nil
	}
	if change.Head != j.Head {
		j.Head, j.HeadAt = change.Head, time.Now().UTC()
	}
	if changed, err := a.pipelineChanged(ctx, j, change); err != nil {
		return err
	} else if changed {
		// No meio da rodada, o agente ainda pode desfazer: vale o commit em que ela terminar.
		if held, err := a.heldFix(ctx, *j); err != nil {
			return err
		} else if held != nil && held.round {
			a.later(ctx, j.ChangeFix, held.reason)
			return nil
		}
		a.stopFix(ctx, j, stopPipeline)
		return nil
	}
	checks, err := j.client.GetChecks(ctx, base, token, project, change)
	if err != nil {
		return err
	}
	switch checks.State {
	case scm.ChecksFailed:
		if j.State == cp.FixWorking && j.Head == j.Handled && j.task.State == cp.TaskCanceled && j.task.How == cp.AskedToGoOn {
			a.refundFix(ctx, j.ChangeFix, "a tarefa saiu da fila antes de o agente receber a falha; comente no MR ou na issue para ele continuar")
			return nil
		}
		if j.Head == j.Handled && !j.Doubt { // é a falha que o agente já recebeu
			a.later(ctx, j.ChangeFix, j.Detail)
			return nil
		}
		return a.handleFailure(ctx, j, checks.Jobs)
	case scm.ChecksPassed:
		return a.passed(ctx, j)
	case scm.ChecksAborted:
		j.waitNext()
		a.later(ctx, j.ChangeFix, boardText(checks.Reason))
	default:
		j.waitNext()
		a.later(ctx, j.ChangeFix, "")
	}
	return nil
}

// waitNext volta a acompanhar se há um commit depois do que o agente recebeu.
func (j *fixJob) waitNext() {
	if j.Head != j.Handled {
		j.State = cp.FixWatching
	}
}

// passed encerra a falha que o agente recebeu: o que mudar no branch dali em diante, até no
// pipeline, não é mais por causa dela. No meio da rodada do agente, ainda pode ser.
func (a *Service) passed(ctx context.Context, j *fixJob) error {
	if j.Handled != "" {
		held, err := a.heldFix(ctx, *j)
		if err != nil {
			return err
		}
		if held == nil || !held.round {
			j.FixMark, j.Jobs = cp.FixMark{}, nil
		}
	}
	if j.Handled == "" {
		j.State = cp.FixWatching
	}
	a.later(ctx, j.ChangeFix, "o CI passou")
	return nil
}

// pipelineChanged diz se, depois de o agente receber uma falha, a definição do pipeline
// mudou no branch, e as regras mandam parar. A que o branch de destino já tem não é uma
// mudança do agente: chegou ao trazer o destino para o branch.
func (a *Service) pipelineChanged(ctx context.Context, j *fixJob, change scm.Change) (bool, error) {
	if j.Handled == "" || j.Head == j.Handled || j.Head == j.Compared || j.policy.PipelineFiles.Value {
		return false, nil
	}
	version, err := j.pipeline(ctx, j.Head)
	if err != nil {
		return false, err
	}
	same := version == j.Pipeline
	for _, ref := range []string{change.TargetBranch, change.Base} { // o destino pode já ter andado
		if same || ref == "" {
			continue
		}
		target, err := j.pipeline(ctx, ref)
		if err != nil {
			return false, err
		}
		same = version == target
	}
	if same {
		j.Compared, j.Pipeline = j.Head, version
	}
	return !same, nil
}

func (j *fixJob) pipeline(ctx context.Context, ref string) (string, error) {
	return j.client.PipelineVersion(ctx, j.account.BaseURL, j.account.Token, j.task.Project, ref)
}

func (a *Service) endFix(ctx context.Context, f cp.ChangeFix, detail string) {
	f.State, f.Detail, f.CheckAt = cp.FixDone, detail, nil
	a.saveFix(ctx, &f)
}

// handleFailure decide o que fazer com uma falha do código no último commit.
func (a *Service) handleFailure(ctx context.Context, j *fixJob, jobs []scm.FailedJob) error {
	held, err := a.heldFix(ctx, *j)
	if err != nil {
		return err
	}
	j.Jobs = cleanJobs(j.trigger, jobs)
	if held != nil && held.round && j.Handled != "" {
		// Um commit no meio da rodada, dele ou de outra pessoa, ainda não é a correção.
		a.hold(ctx, j.ChangeFix, held)
		return nil
	}
	j.State = cp.FixWatching
	// Os logs só são lidos quando decidem alguma coisa.
	if j.Failure != "" || held == nil && j.Attempts < j.limit() {
		if err := a.signFailure(ctx, j, jobs); err != nil {
			return err
		}
	}
	switch {
	case j.Failure != "" && j.Failure == j.Sign:
		a.stopFix(ctx, j, stopSame)
		return nil
	case j.Attempts >= j.limit():
		a.stopFix(ctx, j, fmt.Sprintf(stopLimit, attempts(j.Attempts)))
		return nil
	case held != nil:
		a.hold(ctx, j.ChangeFix, held)
		return nil
	}
	pipeline, err := j.pipeline(ctx, j.Head)
	if err != nil {
		return err
	}
	// A tentativa é contada antes de o agente saber dela: um reinício não dá outra de graça.
	before := j.FixMark
	j.Undo = &before
	j.FixMark = cp.FixMark{Handled: j.Head, Failure: j.Sign, Pipeline: pipeline, Given: j.Jobs}
	j.State, j.Detail, j.Limit = cp.FixSending, "", j.limit()
	j.WaitFor("", time.Now())
	j.Attempts++
	j.CheckAt = new(time.Now().Add(a.ReadyTimeout + 5*time.Minute))
	if a.saveFix(ctx, &j.ChangeFix) {
		a.inBackground(func(ctx context.Context) { a.sendFix(ctx, *j) })
	}
	return nil
}

func attempts(n int) string {
	if n == 1 {
		return "1 tentativa"
	}
	return fmt.Sprintf("%d tentativas", n)
}

// cleanJobs prepara os jobs para a tela e o agente: os nomes são de quem escreve o
// pipeline, e o link só vale no servidor do repositório.
func cleanJobs(t cp.Trigger, jobs []scm.FailedJob) []scm.FailedJob {
	out := []scm.FailedJob{}
	for _, job := range jobs[:min(len(jobs), maxFixJobs)] {
		out = append(out, scm.FailedJob{ID: job.ID, Name: boardText(job.Name), Step: boardText(job.Step), URL: safeLink(t, job.URL)})
	}
	return out
}

// signFailure guarda em j a impressão da falha inteira, lida uma vez por falha. Sem o log de
// um job, que o servidor não deu ou não deu a tempo, ela fica vazia.
func (a *Service) signFailure(ctx context.Context, j *fixJob, jobs []scm.FailedJob) error {
	jobs = jobs[:min(len(jobs), maxFixJobs)]
	failure := j.Head
	for _, job := range jobs {
		failure += " " + job.ID
	}
	if j.Signed == failure {
		return nil
	}
	download, cancel := context.WithTimeout(ctx, a.FixTimeout/2)
	defer cancel()
	signs := []string{}
	for _, job := range jobs {
		text, err := a.jobLog(download, *j, job.ID, rawFixLog)
		late := download.Err() != nil && ctx.Err() == nil
		if err != nil && !late && !scm.Refused(err) && !errors.Is(err, scm.ErrLogTooLarge) {
			return err
		}
		signs = append(signs, cilog.Sign(job.Name+"\n"+job.Step, text))
	}
	j.Signed, j.Sign = failure, cilog.Join(signs)
	return nil
}

// jobLog baixa e limpa o fim do log de um job.
func (a *Service) jobLog(ctx context.Context, j fixJob, id string, limit int) (string, error) {
	raw, err := j.client.JobLog(ctx, j.account.BaseURL, j.account.Token, j.task.Project, id, rawFixLog)
	if err != nil {
		return "", err
	}
	return cilog.Clean(raw, limit, len(raw) >= rawFixLog), nil
}

// TaskFix é o acompanhamento do CI como a tela o mostra.
type TaskFix struct {
	Number int    `json:"number"`
	URL    string `json:"url,omitempty"`
	State  string `json:"state"`
	// Attempts são as tentativas gastas, e Limit, quantas havia na última.
	Attempts int `json:"attempts"`
	Limit    int `json:"limit,omitempty"`
	// Detail diz por que parou ou o que se espera.
	Detail string `json:"detail,omitempty"`
	// Jobs são os que falharam na última falha tratada.
	Jobs      []scm.FailedJob `json:"jobs"`
	UpdatedAt time.Time       `json:"updatedAt"`
}

// TaskFixes diz, na ordem de tasks, como está o CI do último MR de cada uma; nil, nenhum é
// acompanhado.
func (a *Service) TaskFixes(ctx context.Context, tasks []cp.Task) ([]*TaskFix, error) {
	out, taskIDs := make([]*TaskFix, len(tasks)), make([]string, len(tasks))
	for i, t := range tasks {
		taskIDs[i] = t.ID
	}
	list, err := a.store.TaskFixes(ctx, taskIDs)
	if err != nil {
		return nil, err
	}
	for _, f := range list { // do mais novo ao mais antigo
		i := slices.Index(taskIDs, f.TaskID)
		if i < 0 || out[i] != nil {
			continue
		}
		out[i] = &TaskFix{Number: f.IID, URL: f.URL, State: f.State, Attempts: f.Attempts, Limit: cmp.Or(f.Limit, f.Attempts), Detail: f.Detail, Jobs: append([]scm.FailedJob{}, f.Jobs...), UpdatedAt: f.UpdatedAt}
	}
	return out, nil
}
