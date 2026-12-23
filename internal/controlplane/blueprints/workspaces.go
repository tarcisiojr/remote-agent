package blueprints

import (
	"context"
	"errors"
	"fmt"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/provider"
	"remote-agents/internal/ids"
)

// Este arquivo salva de novo o workspace de um blueprint, depois que a sandbox de teste o
// levou ao código de agora e conferiu. O workspace em uso nunca é tocado: a cópia vai para
// outro volume, que passa a valer junto da versão, numa transação só. Ver ADR 0043.

const (
	saveTimeout = 30 * time.Minute
	// maxCopies é quantas vezes uma rodada copia, se o que falha é gravar o resultado.
	maxCopies = 3
	// oldWorkspaceKept é por quanto tempo fica um workspace trocado, ou uma cópia que não
	// valeu: quem criava uma sandbox com ele termina, e a cópia em curso não é apagada.
	oldWorkspaceKept = time.Hour
)

// save desliga a sandbox de teste que passou e copia o workspace dela. O reinício no meio
// continua daqui: ela segue parada, e a cópia recomeça em outro volume.
func (s *Service) save(ctx context.Context, run cp.BlueprintRun, about subject, trial cp.Sandbox) error {
	fail := func(reason, log string) error {
		return s.finish(ctx, run, about, outcome{state: cp.RunFailed, step: cp.StepSave, reason: reason, log: log})
	}
	switch trial.State {
	case cp.StateSuspended:
		if s.builds.has(run.ID) {
			return nil
		}
		if !s.builds.try(run.ID) {
			err := fail("a plataforma copiou o workspace e não conseguiu gravar o resultado", "")
			if err == nil {
				s.builds.forget(run.ID)
			}
			return err
		}
		s.goSave(ctx, run, about, trial)
		return nil
	case cp.StateDeleting: // cedeu a vaga antes de parar
		return s.move(ctx, run, cp.RunWaiting, "")
	case cp.StateFailed:
		return s.again(ctx, run, trial, fail)
	}
	if s.now().Sub(run.StateAt) > saveTimeout { // desde que passou no teste, que pode ter usado todo o prazo dele
		return fail("a sandbox de teste não parou a tempo", "")
	}
	if trial.State != cp.StateRunning {
		return nil
	}
	return s.sandboxes.SuspendTrial(ctx, trial)
}

// goSave copia em segundo plano: as outras rodadas não esperam. builds.stop encerra a cópia.
func (s *Service) goSave(ctx context.Context, run cp.BlueprintRun, about subject, trial cp.Sandbox) {
	held, done := s.builds.start(context.Background(), run.ID) // antes da próxima passada
	s.sandboxes.GoFrom(ctx, saveTimeout, func(ctx context.Context) {
		defer done()
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()
		defer context.AfterFunc(held, cancel)()
		if err := s.saveWorkspace(ctx, run, about, trial); err != nil && !errors.Is(ctx.Err(), context.Canceled) {
			s.log.WarnContext(ctx, "workspace do blueprint não salvo; tentando de novo", "blueprint", run.BlueprintID, "erro", err)
			return // na próxima passada, e não já: o banco pode estar fora do ar
		}
		s.builds.forget(run.ID)
		s.wake()
	})
}

// saveWorkspace copia o workspace e o põe para valer com a versão. O erro que ela devolve é
// da plataforma: a próxima passada tenta de novo.
func (s *Service) saveWorkspace(ctx context.Context, run cp.BlueprintRun, about subject, trial cp.Sandbox) error {
	volume := TemplateVolume(run.BlueprintID) + "-" + ids.Hex(4)
	if err := s.store.AddOldWorkspace(ctx, volume, s.now().UTC()); err != nil { // antes de existir: uma queda não o perde
		return err
	}
	valid := false
	defer func() {
		if !valid {
			s.dropWorkspace(ctx, volume)
		}
	}()
	tested, err := s.store.GetRun(ctx, run.BlueprintID, run.ID) // com a saída do teste
	if err != nil {
		return err
	}
	done := outcome{state: cp.RunDone, commit: tested.Commit, log: tested.Log, workspace: volume}
	copied := s.prov.SnapshotVolume(ctx, s.cfg.SandboxImage, cp.WorkspaceVolume(trial.ID), volume)
	if errors.Is(ctx.Err(), context.Canceled) { // cancelada, ou a plataforma parou
		return ctx.Err()
	}
	// Contexto próprio: a cópia pode ter usado quase todo o prazo.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
	defer cancel()
	why := notCopied(copied)
	if copied != nil {
		s.log.WarnContext(ctx, "cópia do workspace de um blueprint falhou", "blueprint", run.BlueprintID, "sandbox", trial.ID, "erro", copied)
	} else {
		// A cópia demora, e a conta, as regras ou a pessoa podem ter mudado.
		if canceled, err := s.cancelUnlent(ctx, run, about.version); err != nil || canceled {
			return err
		}
		if why, err = s.stillReads(ctx, run, about.blueprint); err != nil {
			return err
		}
	}
	if why != "" {
		done.state, done.step, done.reason, done.workspace = cp.RunFailed, cp.StepSave, why, ""
	}
	finished, err := s.settle(ctx, run, about, done)
	valid = finished && why == ""
	return err
}

// notCopied diz a quem edita por que a cópia falhou; vazio, ela não falhou.
func notCopied(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, provider.ErrCredentialsFound):
		return "o workspace ficou com credenciais depois da preparação (chaves, .netrc, .env ou .npmrc com tokens, ou um token na configuração do git)"
	case errors.Is(err, provider.ErrNoSpace):
		return "não há espaço em disco para guardar outra cópia do workspace"
	case errors.Is(err, context.DeadlineExceeded):
		return fmt.Sprintf("a cópia do workspace passou de %d minutos", int(saveTimeout.Minutes()))
	}
	return "a cópia do workspace falhou; quem administra a plataforma vê o motivo no registro"
}

// stillReads confere de novo o que abriu o teste: quem empresta a conta ainda alcança o
// blueprint e o repositório. Se não, diz por quê.
func (s *Service) stillReads(ctx context.Context, run cp.BlueprintRun, b cp.Blueprint) (string, error) {
	user, err := s.store.GetUser(ctx, run.ResponsibleID)
	if errors.Is(err, cp.ErrNotFound) {
		return "quem emprestaria a conta não está mais na plataforma", nil
	}
	if err != nil {
		return "", err
	}
	if !b.UsableBy(user) || cp.CheckOperator(user) != nil {
		return "quem empresta a conta não alcança mais este blueprint", nil
	}
	_, err = s.sandboxes.TrialConnection(ctx, user, b.TeamID, run.RepoURL, run.RepoBranch, run.ConnectionID)
	if err != nil && refused(err) {
		return "a conta ou as regras não deixam mais ler o repositório", nil
	}
	return "", err
}

// dropOldWorkspaces apaga os workspaces trocados e as cópias que não valeram.
func (s *Service) dropOldWorkspaces(ctx context.Context) error {
	volumes, err := s.store.OldWorkspaces(ctx, s.now().Add(-oldWorkspaceKept))
	if err != nil {
		return err
	}
	for _, volume := range volumes {
		s.dropWorkspace(ctx, volume)
	}
	return nil
}

// dropWorkspace apaga um volume anotado. O que não sai agora, como o que uma cópia ainda
// lê, continua anotado.
func (s *Service) dropWorkspace(ctx context.Context, volume string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
	defer cancel()
	err := s.prov.DeleteVolume(ctx, volume)
	if err == nil || errors.Is(err, provider.ErrNotFound) {
		err = s.store.DropOldWorkspace(ctx, volume)
	}
	if err != nil && !errors.Is(err, provider.ErrInUse) {
		s.log.WarnContext(ctx, "workspace antigo de blueprint não apagado", "volume", volume, "erro", err)
	}
}

// SavedWorkspace é o disco que a atualização do workspace salvo usa.
type SavedWorkspace struct {
	// Bytes é o tamanho do workspace: o que ele ocupa ou, no Kubernetes, o que reserva.
	Bytes int64 `json:"bytes"`
	// Shared diz que a cópia divide o disco com o original: só o que muda ocupa mais.
	Shared bool `json:"shared"`
}

// SavedWorkspace mede o workspace salvo, para quem edita o blueprint.
func (s *Service) SavedWorkspace(ctx context.Context, user cp.User, id string) (SavedWorkspace, error) {
	b, err := s.find(ctx, user, id)
	if err != nil {
		return SavedWorkspace{}, err
	}
	if err := cp.Authorize(user, cp.EditBlueprint, b.Resource()); err != nil {
		return SavedWorkspace{}, err
	}
	if b.TemplateVolume == "" {
		return SavedWorkspace{}, fmt.Errorf("%w: este blueprint não guarda um workspace", cp.ErrNotFound)
	}
	size, err := s.sizes.of(ctx, b.TemplateVolume, func(ctx context.Context) (int64, error) {
		return s.prov.VolumeSize(ctx, s.cfg.SandboxImage, b.TemplateVolume)
	})
	if errors.Is(err, provider.ErrVolumeMissing) {
		return SavedWorkspace{}, fmt.Errorf("%w: o workspace deste blueprint não existe mais", cp.ErrConflict)
	}
	return SavedWorkspace{Bytes: size, Shared: s.prov.InstantCopy()}, err
}

// sizes guarda o tamanho de cada workspace salvo, que nunca muda, e mede um por vez: medir
// abre um container.
type sizes struct {
	busy  chan struct{}
	known map[string]int64
}

func newSizes() *sizes { return &sizes{busy: make(chan struct{}, 1), known: map[string]int64{}} }

func (z *sizes) of(ctx context.Context, volume string, measure func(context.Context) (int64, error)) (int64, error) {
	select {
	case z.busy <- struct{}{}:
	case <-ctx.Done():
		return 0, ctx.Err()
	}
	defer func() { <-z.busy }()
	if size, ok := z.known[volume]; ok {
		return size, nil
	}
	size, err := measure(ctx)
	if err == nil {
		z.known[volume] = size
	}
	return size, err
}
