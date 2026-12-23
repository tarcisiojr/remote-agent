package automation

import (
	"context"
	"errors"
	"fmt"

	cp "remote-agents/internal/controlplane"
)

// claimWarm tenta começar a tarefa numa sandbox da reserva do gatilho que use a
// conta connectionID. Se ela não subir, é apagada e a tarefa segue com uma nova.
func (a *Service) claimWarm(ctx context.Context, owner cp.User, t cp.Trigger, task cp.Task, blueprint, connectionID string) (cp.Sandbox, bool) {
	if t.Warm == 0 {
		return cp.Sandbox{}, false
	}
	if err := a.svc.Room(ctx, owner.ID, t.TeamID, false); err != nil {
		return cp.Sandbox{}, false // a reserva fica para quando a tarefa tiver vaga
	}
	chosen, err := a.svc.ChooseBlueprint(ctx, owner, blueprint, t.RepoURL)
	if err == nil {
		err = a.svc.CheckTeamBlueprint(ctx, t.TeamID, chosen, t.Agent)
	}
	if err != nil {
		return cp.Sandbox{}, false // a criação diz o motivo
	}
	sb, err := a.svc.ClaimWarm(ctx, owner, t.ID, chosen, connectionID, taskTitle(task.Title), t.OwnVariables)
	if sb.ID == "" && (errors.Is(err, cp.ErrNotFound) || noRunningRoom(err)) {
		return cp.Sandbox{}, false // sem reserva, ou sem vaga: a criação faz a tarefa esperar
	}
	if err == nil {
		err = a.assign(ctx, t, task, sb)
	}
	if err == nil {
		err = a.waitReady(ctx, sb.ID)
	}
	if err != nil {
		a.log.Warn("a reserva do gatilho não subiu; criando uma sandbox nova", "gatilho", t.ID, "sandbox", sb.ID, "erro", err)
		if sb.ID != "" {
			a.discard(ctx, owner, sb.ID)
		}
		return cp.Sandbox{}, false
	}
	if a.profiles != nil {
		a.profiles.Refresh(ctx, sb.ID)
	}
	return sb, true
}

// KeepWarm repõe as reservas dos gatilhos: cria as que faltam, desliga as que
// já ficaram prontas (o disco guarda o clone e a preparação) e apaga as que
// sobraram, as de gatilhos apagados e as de outro blueprint ou repositório.
func (a *Service) KeepWarm(ctx context.Context) error {
	triggers, err := a.store.ListTriggers(ctx, cp.Everything)
	if err != nil {
		return err
	}
	sandboxes, err := a.store.ListSandboxes(ctx, cp.Everything)
	if err != nil {
		return err
	}
	pools := map[string][]cp.Sandbox{}
	for _, sb := range sandboxes {
		if sb.Pool != "" && !sb.Locked() { // as de teste e as de revisor têm quem cuide delas
			pools[sb.Pool] = append(pools[sb.Pool], sb)
		}
	}
	var errs []error
	for _, t := range triggers {
		if t.Warm > 0 || len(pools[t.ID]) > 0 {
			errs = append(errs, a.keepPool(ctx, t, pools[t.ID]))
		}
		delete(pools, t.ID)
	}
	for _, orphans := range pools {
		for _, sb := range orphans {
			errs = append(errs, a.dropWarm(ctx, sb))
		}
	}
	return errors.Join(errs...)
}

// keepPool deixa o gatilho com t.Warm reservas válidas.
func (a *Service) keepPool(ctx context.Context, t cp.Trigger, pool []cp.Sandbox) error {
	owner, err := a.owner(ctx, t)
	if errors.Is(err, cp.ErrForbidden) { // sem acesso, nada roda nem espera com a conta dela
		var errs []error
		for _, sb := range pool {
			errs = append(errs, a.dropWarm(ctx, sb))
		}
		return errors.Join(errs...)
	}
	if err != nil {
		return err
	}
	blueprint, err := a.svc.ChooseBlueprint(ctx, owner, t.Blueprint, t.RepoURL)
	if err != nil {
		return err
	}
	conn, err := a.accounts.TriggerConnection(ctx, t)
	if err == nil {
		err = a.checkCommanders(ctx, t, conn)
	}
	var missing *cp.AccountMissingError
	if cp.RepoDenied(err) || errors.As(err, &missing) && !cp.NoAccount(err) {
		t.Warm = 0 // fora das listas, sem quem o comande ou sem saber com que conta clonar, nenhuma reserva serve
	} else if err != nil && !cp.NoAccount(err) {
		return err
	}
	if err := a.svc.CheckTeamBlueprint(ctx, t.TeamID, blueprint, t.Agent); errors.Is(err, cp.ErrInvalidInput) {
		t.Warm = 0 // as regras não deixam mais criar sandboxes assim
	} else if err != nil {
		return err
	}
	var errs []error
	kept := 0
	for _, sb := range pool {
		if kept >= t.Warm || sb.Blueprint != blueprint || sb.RepoURL != t.RepoURL || sb.TeamID != t.TeamID || sb.ConnectionID != conn.ID || sb.State == cp.StateFailed || !sb.BornWith(t.OwnVariables) || errors.Is(a.svc.CheckReserve(ctx, sb), cp.ErrInvalidInput) {
			errs = append(errs, a.dropWarm(ctx, sb))
			continue
		}
		kept++
		errs = append(errs, a.parkWarm(ctx, owner, sb))
	}
	for range t.Warm - kept {
		_, err := a.svc.CreateSandbox(ctx, owner, cp.CreateSandboxRequest{
			Title: "Reserva de " + triggerName(t), Auto: true, Agent: t.Agent, Blueprint: t.Blueprint, RepoURL: t.RepoURL, ConnectionID: conn.ID, TeamID: t.TeamID, Pool: t.ID, OwnVariables: t.OwnVariables,
		})
		if noRunningRoom(err) {
			break // a reserva espera sobrar uma vaga, ou o time ter verba
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("criando a reserva do gatilho %s: %w", t.ID, err))
			break // no limite de sandboxes, as outras também falhariam
		}
	}
	errs = append(errs, ignoreBusy(a.svc.YieldReserves(ctx, owner.ID)), ignoreBusy(a.svc.YieldTeamReserves(ctx, t.TeamID)))
	return errors.Join(errs...)
}

// parkWarm desliga a reserva que já ficou pronta: o agentd só conecta ao Relay
// depois de clonar e rodar a preparação.
func (a *Service) parkWarm(ctx context.Context, owner cp.User, sb cp.Sandbox) error {
	if sb.State != cp.StateRunning {
		return nil
	}
	if _, connected, _ := a.svc.Live(ctx, sb.ID); !connected {
		return nil
	}
	return ignoreBusy(a.svc.SuspendReserve(ctx, owner, sb))
}

func (a *Service) dropWarm(ctx context.Context, sb cp.Sandbox) error {
	owner, err := a.store.GetUser(ctx, sb.OwnerID)
	if err != nil {
		return err
	}
	return ignoreBusy(a.svc.DeleteReserve(ctx, owner, sb))
}

// ignoreBusy deixa para a próxima volta a sandbox que está mudando de estado
// ou que outra tarefa acabou de pegar.
func ignoreBusy(err error) error {
	if errors.Is(err, cp.ErrInvalidTransition) || errors.Is(err, cp.ErrConflict) || errors.Is(err, cp.ErrNotFound) {
		return nil
	}
	return err
}

// triggerName é como a reserva aparece no título: o nome do gatilho ou o repositório.
func triggerName(t cp.Trigger) string {
	for _, name := range []string{t.Name, t.RepoURL, t.ID} {
		if name != "" {
			return name
		}
	}
	return ""
}
