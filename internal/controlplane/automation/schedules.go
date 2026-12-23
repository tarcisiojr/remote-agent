package automation

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"remote-agents/internal/adapter"
	"remote-agents/internal/ids"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/recurrence"
)

const (
	// minScheduleGap evita gastar a licença da pessoa com execuções coladas.
	minScheduleGap = 15 * time.Minute
	maxSchedules   = 30
	// busyWindow é há quanto tempo a tela pode ter mudado para o agente ser
	// considerado trabalhando.
	busyWindow = time.Minute
)

// ErrBusy indica que a execução anterior ainda não terminou.
var ErrBusy = fmt.Errorf("%w: a execução anterior ainda está em andamento", cp.ErrConflict)

// ScheduleRequest cria ou altera uma tarefa agendada.
type ScheduleRequest struct {
	Name      string `json:"name"`
	RepoURL   string `json:"repoUrl"`
	Blueprint string `json:"blueprint"`
	// Agent é o agente homologado das execuções; vazio, o padrão da sandbox.
	Agent          string `json:"agent"`
	PermissionMode string `json:"permissionMode"`
	Instructions   string `json:"instructions"`
	// Playbook entra no lugar de Instructions, que é ignorado. Ausente, com as mesmas
	// instruções, o agendamento segue no playbook que já tem; com outras, sai dele.
	Playbook *PlaybookChoice `json:"playbook"`
	// Cron tem cinco campos (minuto, hora, dia, mês, dia da semana), no fuso TimeZone.
	Cron     string `json:"cron"`
	TimeZone string `json:"timeZone"`
	Paused   bool   `json:"paused"`
	// TeamID é o time que vê o agendamento; vazio, é pessoal.
	TeamID string `json:"teamId"`
	// ConnectionID é a conta de código das execuções. Vazio mantém a atual; num
	// repositório novo, a plataforma escolhe pelo endereço dele.
	ConnectionID string `json:"connectionId"`
	// Variables são as variáveis do dono que as execuções recebem. Ausente, fica como está;
	// ao criar, nenhuma. Só o dono a envia, e um token de API só cria com nenhuma.
	Variables *cp.VariableChoice `json:"variables,omitempty"`
}

// keepsText diz se o pedido deixa o que o agente faz como está.
func (r ScheduleRequest) keepsText(t cp.Trigger) bool {
	if r.Playbook != nil {
		return r.Playbook.same(t)
	}
	return strings.TrimSpace(r.Instructions) == t.Instructions
}

// onlyPauses diz se o pedido deixa t como está ou só o pausa.
func (r ScheduleRequest) onlyPauses(t cp.Trigger) bool {
	return !r.lends(t) && !r.changesAccount(t) && (r.Variables == nil || r.Variables.Equal(t.OwnVariables)) && (r.Paused || t.NextRunAt != nil) &&
		strings.TrimSpace(r.Name) == t.Name && r.keepsText(t) && r.Agent == t.Agent &&
		recurrence.Clean(r.Cron) == t.Cron && r.TimeZone == t.TimeZone
}

// changesAccount diz se o pedido escolhe outra conta de código.
func (r ScheduleRequest) changesAccount(t cp.Trigger) bool {
	return r.ConnectionID != "" && r.ConnectionID != t.ConnectionID
}

// lends diz se o pedido muda onde a conta do dono é usada.
func (r ScheduleRequest) lends(t cp.Trigger) bool {
	return r.RepoURL != t.RepoURL || r.Blueprint != t.Blueprint || r.TeamID != t.TeamID ||
		cmp.Or(r.PermissionMode, adapter.ModeAutonomous) != t.PermissionMode
}

// fill confere o pedido de user e o passa para t, que age em nome de owner.
func (a *Service) fill(ctx context.Context, user, owner cp.User, t *cp.Trigger, req ScheduleRequest) error {
	name := strings.TrimSpace(req.Name)
	if name == "" || utf8.RuneCountInString(name) > maxTriggerName || strings.ContainsFunc(name, cp.HiddenRune) {
		return fmt.Errorf("%w: dê um nome de até %d caracteres", cp.ErrInvalidInput, maxTriggerName)
	}
	if t.ID != "" && req.TeamID != t.TeamID {
		if err := a.movesPlaybook(ctx, owner, *t, req); err != nil {
			return err
		}
	}
	var err error
	if !req.keepsText(*t) || t.ID == "" {
		if req.Playbook != nil {
			err = a.choosePlaybook(ctx, user, t, *req.Playbook, req.TeamID)
		} else {
			t.Playbook = nil
			t.Instructions, err = cleanInstructions(req.Instructions)
		}
		if err != nil {
			return err
		}
	}
	if t.Instructions == "" {
		return fmt.Errorf("%w: diga o que o agente deve fazer", cp.ErrInvalidInput)
	}
	req.PermissionMode = cmp.Or(req.PermissionMode, adapter.ModeAutonomous)
	if !adapter.ValidPermissionMode(req.PermissionMode) {
		return fmt.Errorf("%w: modo de permissão desconhecido", cp.ErrInvalidInput)
	}
	if err := cp.ValidateRepoURL(req.RepoURL); err != nil {
		return err
	}
	// Pausar não depende de o blueprint ainda existir ou estar ao alcance.
	if !req.Paused || req.Blueprint != t.Blueprint {
		if err := a.blueprints.Check(ctx, owner, req.Blueprint); err != nil {
			return err
		}
	}
	if err := a.svc.CheckTaskAgent(ctx, req.Agent); err != nil {
		return err
	}
	if t.ConnectionID, err = a.scheduleAccount(ctx, owner, *t, req); err != nil {
		return err
	}
	expr := recurrence.Clean(req.Cron)
	now := time.Now()
	schedule, err := recurrence.Parse(expr, req.TimeZone, now, minScheduleGap)
	if err != nil {
		return err
	}
	t.Name, t.PermissionMode, t.RepoURL, t.Blueprint, t.Agent, t.TeamID = name, req.PermissionMode, req.RepoURL, req.Blueprint, req.Agent, req.TeamID
	t.Cron, t.TimeZone, t.NextRunAt = expr, req.TimeZone, nil
	if !req.Paused {
		next := schedule.Next(now).UTC()
		t.NextRunAt = &next
	}
	return nil
}

// errAccountStays recusa levar o agendamento a outro time com a conta que ele tem.
var errAccountStays = fmt.Errorf("%w: a conta de código deste agendamento não vai com ele para outro time; escolha com qual ele continua", cp.ErrInvalidInput)

// scheduleAccount é a conta com que o agendamento segue depois do pedido.
func (a *Service) scheduleAccount(ctx context.Context, owner cp.User, t cp.Trigger, req ScheduleRequest) (string, error) {
	created, moved, shared := t.ID == "", req.RepoURL != t.RepoURL, req.TeamID != t.TeamID
	use := cp.RepoUse{OwnerID: owner.ID, TeamID: req.TeamID, ConnectionID: req.ConnectionID, RepoURL: req.RepoURL, New: created, Unattended: true, ByToken: created && owner.Token != nil}
	if created || req.changesAccount(t) || shared && req.ConnectionID != "" { // no time novo, a mesma também é uma escolha
		conn, err := cp.BindConnection(ctx, a.accounts, use)
		var missing *cp.AccountMissingError
		if errors.As(err, &missing) && missing.Reason == cp.AccountGone && !created && !req.changesAccount(t) {
			err = errAccountStays
		}
		return conn.ID, err
	}
	if req.RepoURL == "" { // sem repositório, sem conta
		return "", nil
	}
	if !moved && !shared {
		return t.ConnectionID, nil
	}
	personal, err := a.personalAccount(ctx, t)
	switch {
	case err != nil:
		return "", err
	case !personal && shared:
		return "", errAccountStays
	case !personal: // a do time segue no repositório novo, se servir: nunca cai sozinha na pessoal
		use.ConnectionID = t.ConnectionID
	case !moved:
		// Segue com a que já tem, mas o time novo também precisa deixar trabalhar nele.
		use.ConnectionID = t.ConnectionID
		return t.ConnectionID, a.accounts.CheckRepo(ctx, use)
	}
	conn, err := cp.BindConnection(ctx, a.accounts, use)
	return conn.ID, err
}

// personalAccount diz se a conta do agendamento é do dono dele, ou se ainda não
// há uma. A apagada pode ter sido do time: conta como se fosse.
func (a *Service) personalAccount(ctx context.Context, t cp.Trigger) (bool, error) {
	if t.ConnectionID == "" {
		return true, nil
	}
	c, err := a.store.GetConnection(ctx, t.ConnectionID)
	if errors.Is(err, cp.ErrNotFound) {
		return false, nil
	}
	return c.TeamID == "", err
}

// ListSchedules devolve as tarefas agendadas da pessoa e as dos times dela.
func (a *Service) ListSchedules(ctx context.Context, user cp.User) ([]cp.Trigger, error) {
	return a.schedules(ctx, cp.ReachOfSchedules(user, cp.ViewTrigger))
}

func (a *Service) schedules(ctx context.Context, reach cp.Reach) ([]cp.Trigger, error) {
	all, err := a.store.ListTriggers(ctx, reach)
	return slices.DeleteFunc(all, func(t cp.Trigger) bool { return !t.IsSchedule() }), err
}

// CreateSchedule cadastra uma tarefa agendada.
func (a *Service) CreateSchedule(ctx context.Context, user cp.User, req ScheduleRequest) (cp.Trigger, error) {
	if err := cp.CheckUse(user, req.TeamID); err != nil {
		return cp.Trigger{}, err
	}
	mine, err := a.schedules(ctx, cp.OwnedBy(user.ID))
	if err != nil {
		return cp.Trigger{}, err
	}
	if len(mine) >= maxSchedules {
		return cp.Trigger{}, fmt.Errorf("%w: limite de %d tarefas agendadas por pessoa", cp.ErrConflict, maxSchedules)
	}
	t := cp.Trigger{Provider: cp.ProviderSchedule, OwnerID: user.ID}
	if err := a.fill(ctx, user, user, &t, req); err != nil {
		return cp.Trigger{}, err
	}
	if t.OwnVariables, err = a.chooseVariables(ctx, user, t, req.Variables); err != nil {
		return cp.Trigger{}, err
	}
	t.ID = ids.New("trg-")
	if err := a.store.CreateTrigger(ctx, t); err != nil {
		return cp.Trigger{}, err
	}
	a.svc.Audit(ctx, user, "schedule.create", t.ID, t.Name+createdWith(t.Playbook)+a.accountNote(ctx, t.ConnectionID))
	return a.store.GetTrigger(ctx, t.ID)
}

// schedule devolve o agendamento se a pessoa puder fazer a ação nele.
func (a *Service) schedule(ctx context.Context, user cp.User, action cp.Action, id string) (cp.Trigger, error) {
	t, err := a.trigger(ctx, user, action, id)
	if err == nil && !t.IsSchedule() {
		err = cp.ErrNotFound
	}
	return t, err
}

// UpdateSchedule altera, pausa ou retoma uma tarefa agendada. Ela segue agindo
// com a conta do dono: só ele troca o repositório, a conta de código, o
// blueprint, o modo de permissão e o time.
func (a *Service) UpdateSchedule(ctx context.Context, user cp.User, id string, req ScheduleRequest) (cp.Trigger, error) {
	t, err := a.schedule(ctx, user, cp.EditTrigger, id)
	if err != nil {
		return cp.Trigger{}, err
	}
	if !req.onlyPauses(t) {
		if err := a.checkToken(ctx, user, t); err != nil {
			return cp.Trigger{}, err
		}
	}
	owner, err := a.store.GetUser(ctx, t.OwnerID)
	if err != nil {
		return cp.Trigger{}, err
	}
	if req.lends(t) {
		if err := cp.Authorize(user, cp.LendTrigger, t.Resource()); err != nil {
			return cp.Trigger{}, err
		}
	}
	if req.changesAccount(t) {
		if err := cp.Authorize(user, cp.ChooseTriggerAccount, t.Resource()); err != nil {
			return cp.Trigger{}, err
		}
	}
	if req.TeamID != t.TeamID {
		if err := cp.CheckShare(user, req.TeamID); err != nil {
			return cp.Trigger{}, err
		}
	}
	old := t
	if err := a.fill(ctx, user, owner, &t, req); err != nil {
		return cp.Trigger{}, err
	}
	if t.OwnVariables, err = a.chooseVariables(ctx, user, t, req.Variables); err != nil {
		return cp.Trigger{}, err
	}
	err = a.store.UpdateSchedule(ctx, old, t)
	if errors.Is(err, cp.ErrConflict) {
		err = fmt.Errorf("%w: o agendamento mudou enquanto você editava; abra de novo", cp.ErrConflict)
	}
	if err != nil {
		return cp.Trigger{}, err
	}
	if t.TeamID != old.TeamID { // as sandboxes dele foram junto
		a.svc.FollowPolicies(ctx)
		if a.TeamChanged != nil {
			a.TeamChanged(ctx)
		}
	}
	if old.OwnVariables.Changes(t.OwnVariables) {
		a.svc.Audit(ctx, user, "trigger.variables", t.ID, t.OwnVariables.Summary())
	}
	if !t.OwnVariables.Equal(old.OwnVariables) || t.ScheduleBranch() != old.ScheduleBranch() || t.TeamID != old.TeamID {
		a.svc.RefreshOwnVariables(t.OwnerID)
	}
	a.svc.Audit(ctx, user, "schedule.update", t.ID, fmt.Sprintf("%s, repositório=%s, conta=%s, blueprint=%s, %s", t.Name, t.RepoURL, t.ConnectionID, t.Blueprint, playbookNote(t.Playbook))+a.accountNote(ctx, t.ConnectionID))
	return t, nil
}

// RunSchedule executa agora, sem mexer na próxima execução.
func (a *Service) RunSchedule(ctx context.Context, user cp.User, id string) error {
	t, err := a.schedule(ctx, user, cp.RunTrigger, id)
	if err != nil {
		return err
	}
	return a.fire(ctx, user, t)
}

// RunDue executa os agendamentos vencidos. O que venceu com a plataforma
// desligada roda uma vez só.
func (a *Service) RunDue(ctx context.Context, now time.Time) error {
	due, err := a.store.DueSchedules(ctx, now)
	if err != nil {
		return err
	}
	var errs []error
	for _, t := range due {
		schedule, err := recurrence.Parse(t.Cron, t.TimeZone, now, minScheduleGap)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", t.ID, err))
			continue
		}
		// Quem conseguir avançar a data é quem executa, mesmo com mais de um control plane.
		won, err := a.store.AdvanceSchedule(ctx, t.ID, *t.NextRunAt, schedule.Next(now).UTC())
		if err != nil || !won {
			errs = append(errs, err)
			continue
		}
		if err := a.fire(ctx, cp.Platform, t); err != nil {
			var budget *cp.TeamBudgetError
			if errors.As(err, &budget) {
				a.svc.BudgetBlocked()
			}
			a.stopped(t, err)
			a.RecordEvent(ctx, t.ID, "não executou: "+err.Error())
		}
	}
	return errors.Join(errs...)
}

// fire começa, a pedido de actor, uma execução em segundo plano. Todas as execuções de um
// agendamento usam a mesma sandbox e a mesma conversa.
func (a *Service) fire(ctx context.Context, actor cp.User, t cp.Trigger) error {
	owner, err := a.owner(ctx, t)
	if err == nil {
		err = a.accounts.CheckTrigger(ctx, t)
	}
	if err != nil {
		return err
	}
	task, _, err := a.freeRun(ctx, t)
	if err != nil {
		return err
	}
	// Sem verba no time, a execução é pulada, e não guardada: a próxima vem na hora dela.
	// Na sandbox que já está ligada, ela não liga nada novo.
	if sb, err := a.store.GetSandbox(ctx, task.SandboxID); err != nil || !sb.State.On() {
		if err := a.svc.CheckTeamBudget(ctx, t.TeamID); err != nil {
			return err
		}
	}
	// Só agora a trava: a soma do gasto pode demorar, e a execução pode ter começado nela.
	defer a.lockEvents(t.ID)()
	task, first, err := a.freeRun(ctx, t)
	if err != nil {
		return err
	}
	if first {
		if task, err = a.newScheduleTask(ctx, owner, t); err != nil {
			return err
		}
	}
	if err := a.store.UpdateTask(ctx, task.ID, "", "", cp.TaskStarting, ""); err != nil {
		return err
	}
	a.svc.Audit(ctx, actor, "schedule.run", t.ID, t.Name)
	a.countPlaybook(ctx, t)
	a.RecordEvent(ctx, t.ID, "execução iniciada")
	a.inBackground(func(ctx context.Context) {
		if err := a.runScheduled(ctx, owner, t, task); err != nil {
			a.RecordEvent(ctx, t.ID, "falhou: "+err.Error())
		}
	})
	return nil
}

// freeRun acha a tarefa do agendamento, se a execução anterior já terminou. first diz que
// ele ainda não tem uma.
func (a *Service) freeRun(ctx context.Context, t cp.Trigger) (task cp.Task, first bool, err error) {
	task, err = a.store.FindTaskByBranch(ctx, t.ID, t.ScheduleBranch())
	if errors.Is(err, cp.ErrNotFound) {
		return cp.Task{}, true, nil
	}
	if err == nil && a.busy(ctx, task) {
		err = ErrBusy
	}
	return task, false, err
}

func (a *Service) newScheduleTask(ctx context.Context, owner cp.User, t cp.Trigger) (cp.Task, error) {
	task := cp.Task{
		ID: ids.New("tsk-"), TriggerID: t.ID, OwnerID: owner.ID, Project: "Agendada", Title: t.Name,
		Branch: t.ScheduleBranch(), State: cp.TaskStarting,
	}
	return task, a.store.CreateTask(ctx, task)
}

func (a *Service) runScheduled(ctx context.Context, owner cp.User, t cp.Trigger, task cp.Task) error {
	prompt := SchedulePrompt(t, task.Branch, time.Now())
	gone, err := a.sandboxGone(ctx, task)
	if err != nil {
		return a.fail(ctx, task, "", err)
	}
	if gone {
		defer a.lockTask(task.ID)()
		return a.run(ctx, owner, t, task, sessionName(task), prompt)
	}
	return a.deliver(ctx, owner, t, task, NoteInput{}, prompt)
}

// busy informa se a execução anterior ainda está abrindo ou se o agente mexeu
// na tela há pouco. Sem resposta do Relay, a tarefa não é considerada ocupada.
func (a *Service) busy(ctx context.Context, task cp.Task) bool {
	if task.State == cp.TaskWaiting {
		return true
	}
	if task.State == cp.TaskStarting {
		return time.Since(task.UpdatedAt) < a.ReadyTimeout
	}
	live, _, err := a.svc.Live(ctx, task.SandboxID)
	if err != nil {
		return false
	}
	for _, s := range live.Sessions {
		if s.Name == task.Session {
			return s.Busy || time.Since(s.LastActivity) < busyWindow
		}
	}
	return false
}
