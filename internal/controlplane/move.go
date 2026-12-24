package controlplane

import (
	"context"
	"errors"
	"fmt"
	"time"

	"remote-agents/internal/controlplane/provider"
	"remote-agents/internal/ids"
)

// MovedEnv avisa o agentd de que o workspace veio da sandbox anterior da mesma
// tarefa: ele fica como está, com os commits e as mudanças do agente.
const MovedEnv = "AGENTD_MOVED_FROM"

// MovedContinueEnv pede ao agentd que ele mesmo continue a conversa mais
// recente, na sessão em que ela estava. Vale fora das tarefas, cuja sessão o
// control plane abre; sem isso, a sessão restaurada e a nova dividiriam a conversa.
const MovedContinueEnv = "AGENTD_MOVED_CONTINUE"

// MoveDone recebe o resultado da troca, já com a sandbox nova criada (ou não).
type MoveDone func(ctx context.Context, moved Sandbox, err error)

// MoveSandbox continua o trabalho de uma sandbox noutra, com outro blueprint:
// para a atual, copia o workspace e o histórico do agente e cria a nova. A
// anterior só é apagada quando a nova sobe; se ela falhar, a antiga fica
// suspensa, com tudo dentro, e done recebe o erro.
//
// Exemplo: o agente percebe que precisa de Docker e pede o blueprint com ele.
//
// agentContinues deixa com o agentd a sessão que segue a conversa (fora das tarefas).
//
//	moved, err := svc.MoveSandbox(ctx, owner, "sbx-a", "linux-docker", true, nil)
func (s *Service) MoveSandbox(ctx context.Context, user User, id, blueprintID string, agentContinues bool, done MoveDone) (Sandbox, error) {
	old, err := s.Get(ctx, user, OpenSandbox, id)
	if err != nil {
		return Sandbox{}, err
	}
	if _, part := old.Part(); part { // a parte seguiria com mais do que a pessoa confirmou
		return Sandbox{}, fmt.Errorf("%w: a sandbox de uma parte de uma tarefa dividida não troca de blueprint", ErrConflict)
	}
	if old.State != StateRunning && old.State != StateSuspended {
		return Sandbox{}, fmt.Errorf("%w: a sandbox está %s; espere ela terminar a operação", ErrConflict, old.State)
	}
	if err := s.accounts.CheckRepo(ctx, old.RepoUse()); err != nil {
		return Sandbox{}, err
	}
	bp, err := s.blueprints.Choose(ctx, user, blueprintID, old.RepoURL)
	if err != nil {
		return Sandbox{}, err
	}
	if bp.ID == old.Blueprint {
		return Sandbox{}, fmt.Errorf("%w: a sandbox já usa o blueprint %s", ErrInvalidInput, bp.ID)
	}
	limits, err := s.Limits(ctx)
	if err != nil {
		return Sandbox{}, err
	}
	policy, err := s.PolicyFor(ctx, old.TeamID)
	if err != nil {
		return Sandbox{}, err
	}
	if err := policy.Sandbox.CheckBlueprint(bp); err != nil {
		return Sandbox{}, err
	}
	// Antes de parar a atual: a pessoa não pode ficar sem nenhuma por isso.
	if err := s.checkImages(ctx, bp, s.agentFor(ctx, bp, ""), policy.Rules); err != nil {
		return Sandbox{}, err
	}
	limit, widens, err := s.network.MoveLimit(ctx, old, bp.ID)
	if err != nil {
		return Sandbox{}, err
	}
	moved := Sandbox{
		ID: ids.New("sbx-"), OwnerID: old.OwnerID, TeamID: old.TeamID, OriginTeam: JoinOrigins(old.OriginTeam, bp.Origin()), AccountTeam: JoinOrigins(old.AccountTeam, bp.AccountTeam), OriginTask: old.OriginTask, Title: old.Title, TitleByUser: old.TitleByUser,
		Blueprint: bp.ID, RepoURL: old.RepoURL, Branch: old.Branch, SaveWIP: old.SaveWIP, ConnectionID: old.ConnectionID, Pinned: old.Pinned, Size: policy.MovedSize(bp, old.Size), Docker: &bp.Docker, Browser: bp.Browser, ImageDigest: bp.Proof.Digest, NetworkLimit: limit.Hosts, NetworkLimitExact: limit.Exact, OwnVariables: old.OwnVariables, FreedVariables: old.FreedVariables, State: StateProvisioning,
	}
	if policy.keptUntil(old).After(s.now()) {
		moved.KeepOnSince, moved.KeepOnUntil = old.KeepOnSince, old.KeepOnUntil
	}
	// A anterior some no fim: ela não conta contra os limites da pessoa. No de
	// ligadas, só há o que descontar se ela está ligada.
	quota := limits.quota(1)
	if !old.State.On() {
		quota.Running, quota.Extra = limits.RunningPerUser, 0
	}
	if err := s.store.CreateSandbox(ctx, moved, quota); err != nil {
		return Sandbox{}, s.nameRunning(ctx, user, old.OwnerID, old.TeamID, err)
	}
	s.Audit(ctx, user, "sandbox.move", moved.ID, fmt.Sprintf("de %s para blueprint=%s", old.ID, bp.ID))
	s.yieldReserves(ctx, moved)
	created, err := s.store.GetSandbox(ctx, moved.ID)
	s.async(ctx, func(ctx context.Context) {
		err := s.move(ctx, user, old, moved, bp, agentContinues, !widens)
		if done != nil {
			current, getErr := s.store.GetSandbox(ctx, moved.ID)
			if getErr != nil {
				current = moved
			}
			done(ctx, current, err)
		}
	})
	return created, err
}

// MoveRefusedError é a troca que nem começou: a sandbox anterior ficou como estava.
type MoveRefusedError struct{ Err error }

func (e *MoveRefusedError) Error() string { return e.Err.Error() }
func (e *MoveRefusedError) Unwrap() error { return e.Err }

// move faz a troca em segundo plano. remember deixa o repositório começar no blueprint novo.
func (s *Service) move(ctx context.Context, user User, old, moved Sandbox, bp Blueprint, agentContinues, remember bool) error {
	start := time.Now()
	// Antes de parar a atual: até a pessoa responder, a nova não ligaria.
	refused := s.checkLogins(ctx, moved)
	err := refused
	if err == nil {
		err = s.stopForMove(ctx, old)
	}
	if err == nil { // parada, ninguém mais digita nela
		err = s.store.CopySandboxDrivers(ctx, old.ID, moved.ID, s.now().UTC())
	}
	if err == nil {
		err = s.sameReader(ctx, old)
	}
	if err == nil {
		// A cópia recusaria o volume que falta; aqui se diz qual foi a perda.
		var loss Loss
		if loss, err = s.findLoss(ctx, old); loss == LossWorkspace || loss == LossHome {
			err = &LossError{Loss: loss}
		}
	}
	var spec provider.Spec
	if err == nil {
		spec, err = s.newSpec(ctx, user, moved, bp)
	}
	if err == nil {
		err = s.prov.CopyVolume(ctx, s.cfg.SandboxImage, HomeVolume(old.ID), HomeVolume(moved.ID))
	}
	var ref string
	if err == nil {
		spec.TemplateVolume, spec.Env[MovedEnv] = WorkspaceVolume(old.ID), old.ID
		if agentContinues {
			spec.Env[MovedContinueEnv] = "true"
		}
		// De novo, com a anterior já parada: ela mesma poderia ter trocado o login depois da
		// primeira vez, na hora em que escolheu pedir a troca.
		err = s.checkLogins(ctx, moved)
	}
	if err == nil {
		s.reserveResources(ctx, moved.ID, spec.CPUs, spec.MemoryMB)
		ref, err = s.create(ctx, spec)
	}
	s.measure(StateProvisioning, start, err)
	s.finish(ctx, moved.ID, StateProvisioning, ref, err)
	if refused != nil {
		return &MoveRefusedError{Err: refused}
	}
	if err != nil {
		return fmt.Errorf("criando a sandbox nova: %w", err)
	}
	s.dropMoved(ctx, user, old, moved)
	if remember {
		s.rememberBigger(ctx, user, moved)
	}
	s.notifyMoveLost(ctx, old, moved, s.now())
	return nil
}

// rememberBigger faz o modo automático do repositório começar no blueprint da
// troca, para a próxima tarefa não esbarrar no mesmo limite. Uma escolha que
// já exista (feita pela pessoa ou pelo agente) fica como está. Com um limite de rede,
// nada se lembra: a próxima sandbox nasceria sem ele, e a troca foi do agente. Quem chama
// também não lembra um blueprint que alcança mais.
func (s *Service) rememberBigger(ctx context.Context, user User, moved Sandbox) {
	if moved.RepoURL == "" || moved.NetworkLimit != nil {
		return
	}
	repo := RepoKey(moved.RepoURL)
	_, err := s.store.RepoBlueprint(ctx, user.ID, repo)
	if err == nil {
		return
	}
	if errors.Is(err, ErrNotFound) {
		err = s.store.SetRepoBlueprint(ctx, user.ID, repo, moved.Blueprint)
	}
	if err != nil {
		s.log.WarnContext(ctx, "não foi possível lembrar o blueprint do repositório", "sandbox", moved.ID, "erro", err)
	}
}

// stopForMove suspende a sandbox anterior: a cópia precisa dela parada.
func (s *Service) stopForMove(ctx context.Context, old Sandbox) error {
	if old.State == StateSuspended {
		return nil
	}
	if err := s.store.UpdateSandbox(ctx, old.ID, StateRunning, StateSuspending, "", ""); err != nil {
		return err
	}
	start := time.Now()
	err := s.stop(ctx, old)
	s.measure(StateSuspending, start, err)
	s.finish(ctx, old.ID, StateSuspending, "", err)
	if err != nil {
		return fmt.Errorf("parando a sandbox anterior: %w", err)
	}
	return nil
}

// dropMoved apaga a sandbox anterior depois que a nova subiu e recebeu os prints dela.
func (s *Service) dropMoved(ctx context.Context, user User, old, moved Sandbox) {
	if err := s.store.MoveWork(ctx, old.ID, moved.ID); err != nil {
		// Apagá-la agora levaria os prints junto: ela fica suspensa, e a pessoa decide.
		s.log.ErrorContext(ctx, "os prints e os vínculos não foram para a sandbox nova; a anterior não será apagada", "sandbox", old.ID, "nova", moved.ID, "erro", err)
		return
	}
	if err := s.store.UpdateSandbox(ctx, old.ID, StateSuspended, StateDeleting, "", ""); err != nil {
		s.log.ErrorContext(ctx, "falha ao marcar a sandbox anterior para apagar", "sandbox", old.ID, "erro", err)
		return
	}
	s.Audit(ctx, user, "sandbox.delete", old.ID, "substituída por outra sandbox")
	start := time.Now()
	err := s.destroy(ctx, old)
	s.measure(StateDeleting, start, err)
	if err != nil {
		s.finish(ctx, old.ID, StateDeleting, "", err)
		return
	}
	if err := s.store.DeleteSandbox(ctx, old.ID); err != nil && !errors.Is(err, ErrNotFound) {
		s.log.ErrorContext(ctx, "falha ao apagar registro da sandbox", "sandbox", old.ID, "erro", err)
	}
}
