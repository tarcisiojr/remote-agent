package controlplane

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	_ "time/tzdata" // a imagem do control plane não tem a base de fusos
	"unicode/utf8"

	"github.com/robfig/cron/v3"
)

const (
	// ProviderSchedule marca os gatilhos acionados pelo relógio.
	ProviderSchedule = "schedule"
	// minScheduleGap evita gastar a licença da pessoa com execuções coladas.
	minScheduleGap = 15 * time.Minute
	maxSchedules   = 30
	// busyWindow é há quanto tempo a tela pode ter mudado para o agente ser
	// considerado trabalhando.
	busyWindow = time.Minute
)

// ErrBusy indica que a execução anterior ainda não terminou.
var ErrBusy = fmt.Errorf("%w: a execução anterior ainda está em andamento", ErrConflict)

// IsSchedule diz se quem aciona o gatilho é o relógio.
func (t Trigger) IsSchedule() bool { return t.Provider == ProviderSchedule }

// ScheduleRequest cria ou altera uma tarefa agendada.
type ScheduleRequest struct {
	Name           string `json:"name"`
	RepoURL        string `json:"repoUrl"`
	Blueprint      string `json:"blueprint"`
	PermissionMode string `json:"permissionMode"`
	Instructions   string `json:"instructions"`
	// Cron tem cinco campos (minuto, hora, dia, mês, dia da semana), no fuso TimeZone.
	Cron     string `json:"cron"`
	TimeZone string `json:"timeZone"`
	Paused   bool   `json:"paused"`
}

// parseCron confere a expressão e o intervalo entre as execuções.
func parseCron(expr, zone string, now time.Time) (cron.Schedule, error) {
	// Os cinco campos são exigidos aqui: o pacote aceitaria "@every 1s" e "TZ=...".
	if len(strings.Fields(expr)) != 5 || strings.ContainsAny(expr, "@=") {
		return nil, fmt.Errorf("%w: a periodicidade precisa ter cinco campos, como 0 9 * * 1-5", ErrInvalidInput)
	}
	if _, err := time.LoadLocation(zone); err != nil || zone == "" || zone == "Local" {
		return nil, fmt.Errorf("%w: fuso horário desconhecido", ErrInvalidInput)
	}
	s, err := cron.ParseStandard("CRON_TZ=" + zone + " " + expr)
	if err != nil {
		return nil, fmt.Errorf("%w: não entendi a periodicidade %q", ErrInvalidInput, expr)
	}
	next := s.Next(now)
	if next.IsZero() {
		return nil, fmt.Errorf("%w: essa periodicidade nunca acontece", ErrInvalidInput)
	}
	for range 200 {
		after := s.Next(next)
		if after.IsZero() {
			break
		}
		if after.Sub(next) < minScheduleGap {
			return nil, fmt.Errorf("%w: deixe pelo menos %d minutos entre as execuções", ErrInvalidInput, int(minScheduleGap/time.Minute))
		}
		next = after
	}
	return s, nil
}

// fill confere o pedido e o passa para t.
func (a *Automation) fill(ctx context.Context, t *Trigger, req ScheduleRequest) error {
	name := strings.TrimSpace(req.Name)
	if name == "" || utf8.RuneCountInString(name) > maxTriggerName || strings.ContainsFunc(name, hiddenRune) {
		return fmt.Errorf("%w: dê um nome de até %d caracteres", ErrInvalidInput, maxTriggerName)
	}
	instructions, err := cleanInstructions(req.Instructions)
	if err != nil {
		return err
	}
	if instructions == "" {
		return fmt.Errorf("%w: diga o que o agente deve fazer", ErrInvalidInput)
	}
	if req.PermissionMode == "" {
		req.PermissionMode = "bypassPermissions"
	}
	if !permissionModes[req.PermissionMode] {
		return fmt.Errorf("%w: modo de permissão desconhecido", ErrInvalidInput)
	}
	if err := validateRepo(CreateSandboxRequest{RepoURL: req.RepoURL}); err != nil {
		return err
	}
	if err := a.svc.checkBlueprint(ctx, User{ID: t.OwnerID}, req.Blueprint); err != nil {
		return err
	}
	expr := strings.Join(strings.Fields(req.Cron), " ")
	now := time.Now()
	schedule, err := parseCron(expr, req.TimeZone, now)
	if err != nil {
		return err
	}
	t.Name, t.Instructions, t.PermissionMode, t.RepoURL, t.Blueprint = name, instructions, req.PermissionMode, req.RepoURL, req.Blueprint
	t.Cron, t.TimeZone, t.NextRunAt = expr, req.TimeZone, nil
	if !req.Paused {
		next := schedule.Next(now).UTC()
		t.NextRunAt = &next
	}
	return nil
}

// ListSchedules devolve as tarefas agendadas da pessoa.
func (a *Automation) ListSchedules(ctx context.Context, user User) ([]Trigger, error) {
	all, err := a.store.ListTriggers(ctx, user.ID)
	return slices.DeleteFunc(all, func(t Trigger) bool { return !t.IsSchedule() }), err
}

// CreateSchedule cadastra uma tarefa agendada.
func (a *Automation) CreateSchedule(ctx context.Context, user User, req ScheduleRequest) (Trigger, error) {
	mine, err := a.ListSchedules(ctx, user)
	if err != nil {
		return Trigger{}, err
	}
	if len(mine) >= maxSchedules {
		return Trigger{}, fmt.Errorf("%w: limite de %d tarefas agendadas por pessoa", ErrConflict, maxSchedules)
	}
	t := Trigger{Provider: ProviderSchedule, OwnerID: user.ID}
	if err := a.fill(ctx, &t, req); err != nil {
		return Trigger{}, err
	}
	id, err := randomHex(8)
	if err != nil {
		return Trigger{}, err
	}
	t.ID = "trg-" + id
	if err := a.store.CreateTrigger(ctx, t); err != nil {
		return Trigger{}, err
	}
	a.svc.Audit(ctx, user, "schedule.create", t.ID, t.Name)
	return a.store.GetTrigger(ctx, t.ID)
}

func (a *Automation) ownSchedule(ctx context.Context, user User, id string) (Trigger, error) {
	t, err := a.ownTrigger(ctx, user, id)
	if err == nil && !t.IsSchedule() {
		err = ErrNotFound
	}
	return t, err
}

// UpdateSchedule altera, pausa ou retoma uma tarefa agendada. Só o dono pode.
func (a *Automation) UpdateSchedule(ctx context.Context, user User, id string, req ScheduleRequest) (Trigger, error) {
	t, err := a.ownSchedule(ctx, user, id)
	if err != nil {
		return Trigger{}, err
	}
	if err := a.fill(ctx, &t, req); err != nil {
		return Trigger{}, err
	}
	if err := a.store.UpdateSchedule(ctx, t); err != nil {
		return Trigger{}, err
	}
	a.svc.Audit(ctx, user, "schedule.update", t.ID, t.Name)
	return t, nil
}

// RunSchedule executa agora, sem mexer na próxima execução.
func (a *Automation) RunSchedule(ctx context.Context, user User, id string) error {
	t, err := a.ownSchedule(ctx, user, id)
	if err != nil {
		return err
	}
	return a.fire(ctx, t)
}

// RunDue executa os agendamentos vencidos. O que venceu com a plataforma
// desligada roda uma vez só.
func (a *Automation) RunDue(ctx context.Context, now time.Time) error {
	due, err := a.store.DueSchedules(ctx, now)
	if err != nil {
		return err
	}
	var errs []error
	for _, t := range due {
		schedule, err := parseCron(t.Cron, t.TimeZone, now)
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
		if err := a.fire(ctx, t); err != nil {
			a.RecordEvent(ctx, t.ID, "não executou: "+err.Error())
		}
	}
	return errors.Join(errs...)
}

// scheduleBranch identifica a tarefa do agendamento. Trocar o repositório ou o
// blueprint exige outra sandbox e, com isso, outra tarefa.
func scheduleBranch(t Trigger) string {
	sum := sha256.Sum256([]byte(t.ID + "\n" + t.RepoURL + "\n" + t.Blueprint))
	return fmt.Sprintf("agent/agenda-%x", sum[:3])
}

// fire começa uma execução em segundo plano. Todas as execuções de um
// agendamento usam a mesma sandbox e a mesma conversa.
func (a *Automation) fire(ctx context.Context, t Trigger) error {
	a.events.Lock()
	defer a.events.Unlock()
	owner, err := a.owner(ctx, t)
	if err != nil {
		return err
	}
	task, err := a.store.FindTaskByBranch(ctx, t.ID, scheduleBranch(t))
	switch {
	case errors.Is(err, ErrNotFound):
		if task, err = a.newScheduleTask(ctx, owner, t); err != nil {
			return err
		}
	case err != nil:
		return err
	case a.busy(ctx, task):
		return ErrBusy
	}
	if err := a.store.UpdateTask(ctx, task.ID, "", "", TaskStarting, ""); err != nil {
		return err
	}
	a.svc.Audit(ctx, owner, "schedule.run", t.ID, t.Name)
	a.RecordEvent(ctx, t.ID, "execução iniciada")
	a.wg.Add(1)
	go func() {
		defer a.wg.Done()
		ctx, cancel := context.WithTimeout(context.Background(), a.ReadyTimeout+time.Minute)
		defer cancel()
		if err := a.runScheduled(ctx, owner, t, task); err != nil {
			a.RecordEvent(ctx, t.ID, "falhou: "+err.Error())
		}
	}()
	return nil
}

func (a *Automation) newScheduleTask(ctx context.Context, owner User, t Trigger) (Task, error) {
	id, err := randomHex(8)
	if err != nil {
		return Task{}, err
	}
	task := Task{
		ID: "tsk-" + id, TriggerID: t.ID, OwnerID: owner.ID, Project: "Agendada", Title: t.Name,
		Branch: scheduleBranch(t), State: TaskStarting,
	}
	return task, a.store.CreateTask(ctx, task)
}

func (a *Automation) runScheduled(ctx context.Context, owner User, t Trigger, task Task) error {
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
func (a *Automation) busy(ctx context.Context, task Task) bool {
	if task.State == TaskStarting {
		return time.Since(task.UpdatedAt) < a.ReadyTimeout
	}
	if a.svc.live == nil {
		return false
	}
	live, err := a.svc.live.List(ctx)
	if err != nil {
		return false
	}
	for _, l := range live {
		for _, s := range l.Sessions {
			if l.ID == task.SandboxID && s.Name == task.Session {
				return time.Since(s.LastActivity) < busyWindow
			}
		}
	}
	return false
}

// SchedulePrompt monta a mensagem de uma execução.
func SchedulePrompt(t Trigger, branch string, now time.Time) string {
	if zone, err := time.LoadLocation(t.TimeZone); err == nil {
		now = now.In(zone)
	}
	repo := "Termine com um resumo curto do que encontrou e do que fez."
	if t.RepoURL != "" {
		repo = fmt.Sprintf(`Antes de começar, traga o repositório para a versão atual do branch padrão, sem perder trabalho que ainda não foi enviado.
Se precisar mudar o código, use o branch %[1]s-%[2]s, rode lint e testes, envie e abra um merge request com a ferramenta open_merge_request da plataforma Remote Agents: ele nasce como rascunho. Se um merge request seu sobre o mesmo assunto ainda estiver aberto, continue nele em vez de abrir outro.
Se não houver nada a mudar, não crie branch nem merge request. Termine com um resumo curto do que encontrou e do que fez.`, branch, now.Format("20060102-1504"))
	}
	return fmt.Sprintf(`Execução da tarefa agendada "%s", de %s (%s).

%s

O que fazer, nas palavras de quem agendou:

%s

%s`, t.Name, now.Format("02/01/2006 15:04"), t.TimeZone, unattended, t.Instructions, repo)
}
