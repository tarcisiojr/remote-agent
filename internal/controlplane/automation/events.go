package automation

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/toolhook"
	"remote-agents/internal/ids"
)

const (
	// eventWindow é por quanto tempo o mesmo evento não abre outra tarefa.
	eventWindow    = 24 * time.Hour
	maxTriggerName = 80
)

// ErrTooManyEvents indica um gatilho que já abriu tarefas demais.
var ErrTooManyEvents = errors.New("limite de tarefas por hora atingido")

// checkTool valida o que só os gatilhos de ferramentas têm.
func checkTool(source, name, instructions string) error {
	if !(cp.Trigger{Provider: source}).IsTool() {
		return fmt.Errorf("%w: origem desconhecida", cp.ErrInvalidInput)
	}
	if name == "" || utf8.RuneCountInString(name) > maxTriggerName || strings.ContainsFunc(name, cp.HiddenRune) {
		return fmt.Errorf("%w: dê um nome de até %d caracteres", cp.ErrInvalidInput, maxTriggerName)
	}
	if source == toolhook.Custom && strings.TrimSpace(instructions) == "" {
		return fmt.Errorf("%w: diga nas instruções o que o agente faz com cada evento", cp.ErrInvalidInput)
	}
	return nil
}

// VerifyTool confere o chamador de um gatilho de ferramenta: pelo token ou, se
// houver, pela assinatura HMAC-SHA256 do corpo.
func (a *Service) VerifyTool(ctx context.Context, triggerID string, body []byte, token, signature string) (cp.Trigger, error) {
	t, err := a.store.GetTrigger(ctx, triggerID)
	if err != nil || !t.IsTool() {
		return cp.Trigger{}, cp.ErrNotFound
	}
	got, _ := hex.DecodeString(strings.TrimPrefix(signature, "sha256=")) // inválida fica vazia, e não confere
	for i, secret := range a.hookSecrets(t.ID) {
		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write(body)
		if subtle.ConstantTimeCompare([]byte(token), []byte(secret)) == 1 || hmac.Equal(got, mac.Sum(nil)) {
			a.noteOldSecret(ctx, &t, i > 0)
			return t, nil
		}
	}
	return cp.Trigger{}, cp.ErrForbidden
}

// oldSecretNote avisa o dono de um webhook que vai parar quando a chave anterior
// sair da configuração.
const oldSecretNote = " (este webhook ainda usa o segredo antigo: copie o novo do gatilho antes que o antigo deixe de valer)"

// noteOldSecret registra que o webhook chegou com o segredo da chave anterior.
func (a *Service) noteOldSecret(ctx context.Context, t *cp.Trigger, old bool) {
	if t.OldSecret = old; old {
		a.log.WarnContext(ctx, "o webhook ainda usa o segredo da chave anterior", "gatilho", t.ID)
	}
}

// RecordEvent guarda o que aconteceu com o último evento, para o dono ver na
// interface por que o agente começou ou não.
func (a *Service) RecordEvent(ctx context.Context, triggerID, result string) {
	if err := a.store.SetTriggerEvent(ctx, triggerID, result); err != nil && !errors.Is(err, cp.ErrNotFound) {
		a.log.Warn("não foi possível registrar o evento do gatilho", "gatilho", triggerID, "erro", err)
	}
}

// lockEvents deixa um evento ou uma execução do gatilho de cada vez decidir se abre a tarefa.
func (a *Service) lockEvents(triggerID string) (unlock func()) {
	return a.lockTask("eventos de " + triggerID)
}

// checkEvent recusa o evento que já abriu uma tarefa e o que passa do limite por hora.
func (a *Service) checkEvent(ctx context.Context, t cp.Trigger, key string) error {
	limits, err := a.svc.Limits(ctx)
	if err != nil {
		return err
	}
	now := time.Now()
	recent, err := a.store.TriggerTasksSince(ctx, t.ID, now.Add(-eventWindow))
	if err != nil {
		return err
	}
	lastHour := 0
	for _, task := range recent {
		if task.EventKey == key {
			return fmt.Errorf("%w: o evento já tem uma tarefa", cp.ErrConflict)
		}
		if task.CreatedAt.After(now.Add(-time.Hour)) {
			lastHour++
		}
	}
	if lastHour >= limits.EventsPerHour {
		return ErrTooManyEvents
	}
	return nil
}

// StartEventTask abre a tarefa de um evento de ferramenta. Quem aciona é a
// ferramenta que tem o segredo. Lembretes do mesmo evento não abrem outra. Sem verba no
// time, o evento é recusado: uma fila de alertas de semanas começaria toda no dia 1.
func (a *Service) StartEventTask(ctx context.Context, t cp.Trigger, ev toolhook.Event) (cp.Task, error) {
	// Antes da soma do gasto, que é cara: a maioria dos avisos é repetida.
	if err := a.checkEvent(ctx, t, ev.Key); err != nil {
		return cp.Task{}, err
	}
	owner, err := a.owner(ctx, t)
	if err == nil {
		err = a.accounts.CheckTrigger(ctx, t)
	}
	if err == nil {
		err = a.svc.CheckTeamBudget(ctx, t.TeamID)
	}
	if err != nil {
		return cp.Task{}, err
	}
	// Ferramentas reenviam em paralelo: a conferência e a criação são uma coisa só. A trava é
	// do gatilho, e nada lento roda nela.
	defer a.lockEvents(t.ID)()
	if err := a.checkEvent(ctx, t, ev.Key); err != nil {
		return cp.Task{}, err
	}
	short := ids.New("")[:8]
	task := cp.Task{
		ID: ids.New("tsk-"), TriggerID: t.ID, OwnerID: owner.ID, Project: t.Name, IssueURL: ev.URL, Title: ev.Title,
		EventKey: ev.Key, State: cp.TaskStarting,
	}
	if t.RepoURL != "" {
		task.Branch = "agent/evento-" + short
	}
	if err := a.store.CreateTask(ctx, task); err != nil {
		return cp.Task{}, err
	}
	a.svc.Audit(ctx, owner, "task.start", task.ID, t.Name)
	a.countPlaybook(ctx, t)
	a.launch(owner, t, task, "evento-"+short, EventPrompt(t, ev, task.Branch))
	return task, nil
}
