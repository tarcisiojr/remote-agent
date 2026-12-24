package recordings

import (
	"context"
	"errors"
	"slices"
	"time"

	cp "remote-agents/internal/controlplane"
)

// Refresh confere todas as gravações: apaga as vencidas, para as que não podem continuar e
// retoma as que uma partida da plataforma interrompeu. Quem muda acesso, times ou regras o
// chama; Run, de tempos em tempos.
func (s *Service) Refresh(ctx context.Context) error {
	list, err := s.Store.Recordings(ctx, cp.RecordingFilter{})
	if err != nil {
		s.unconfirmed()
		return err
	}
	rules := s.policies()
	var live map[string]cp.LiveSandbox
	var failed error
	for _, r := range list {
		expired, err := s.expire(ctx, rules, r)
		failed = errors.Join(failed, err)
		if expired || r.EndedAt != nil {
			continue
		}
		if live == nil {
			if live, err = s.live(ctx); err != nil { // sem o Relay, não se sabe das sessões; a regra ainda vale
				failed = errors.Join(failed, err)
				live = map[string]cp.LiveSandbox{}
			}
		}
		policy, why, err := s.allowed(ctx, rules, live, r)
		switch {
		case err != nil:
			failed = errors.Join(failed, err)
		case why != "":
			failed = errors.Join(failed, s.end(ctx, []cp.Recording{r}, ending{why, cp.Platform}))
		default:
			failed = errors.Join(failed, s.keep(ctx, r, policy))
		}
	}
	s.unconfirmed()
	return failed
}

// expire apaga a gravação que passou do prazo, e diz se passou: ela não se retoma, mesmo que
// apagá-la tenha falhado.
func (s *Service) expire(ctx context.Context, rules *policies, r cp.Recording) (bool, error) {
	until, err := rules.until(ctx, r)
	if err != nil || s.Now().Before(until) {
		return false, err
	}
	if r.EndedAt == nil {
		if err := s.end(ctx, []cp.Recording{r}, ending{cp.RecordingNotAllowed, cp.Platform}); err != nil {
			return true, err
		}
	}
	gone, err := s.Store.DeleteRecording(ctx, r.ID)
	if err == nil && gone {
		s.Platform.Audit(ctx, cp.Platform, "recording.expire", r.SandboxID, "sessão="+r.Session+" gravação="+r.ID)
	}
	return true, err
}

// allowed diz se a gravação pode continuar; why é por que não.
func (s *Service) allowed(ctx context.Context, rules *policies, live map[string]cp.LiveSandbox, r cp.Recording) (policy cp.RecordingPolicy, why cp.RecordingEnd, err error) {
	sb, err := s.Store.GetSandbox(ctx, r.SandboxID)
	if errors.Is(err, cp.ErrNotFound) {
		return policy, cp.RecordingSessionEnded, nil
	}
	if err != nil {
		return policy, "", err
	}
	owner, err := s.Store.GetUser(ctx, r.OwnerID)
	if err != nil {
		return policy, "", err
	}
	if policy, err = rules.ofSandbox(ctx, sb); err != nil {
		return policy, "", err
	}
	if sb.State != cp.StateRunning {
		return policy, cp.RecordingSessionEnded, nil
	}
	// Se a sandbox mudou de time, o que vem depois é de outro.
	if !policy.Enabled.Value || cp.CheckOperator(owner) != nil || !cp.Can(owner, cp.RecordSession, sb.Resource()) || !slices.Equal(sb.ShareTeams(), r.Teams) {
		return policy, cp.RecordingNotAllowed, nil
	}
	if now := live[sb.ID]; now.Reported {
		if born, exists := bornAt(now, r.Session); !exists || !born.Equal(r.SessionCreatedAt) {
			return policy, cp.RecordingSessionEnded, nil
		}
	}
	return policy, "", nil
}

// keep confirma a gravação em andamento, com a regra e os segredos de agora, ou retoma a que
// uma partida interrompeu.
func (s *Service) keep(ctx context.Context, r cp.Recording, policy cp.RecordingPolicy) error {
	c := s.capture(r.ID)
	if c == nil {
		return s.resume(ctx, r, policy)
	}
	values, err := s.Platform.KnownSecrets(ctx, r.SandboxID)
	if err != nil {
		return err
	}
	c.learn(values)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.policy, c.checked = policy, s.Now()
	return nil
}

func (s *Service) resume(ctx context.Context, r cp.Recording, policy cp.RecordingPolicy) error {
	if s.Keys == nil {
		return s.close(ctx, r, ending{cp.RecordingLost, cp.Platform})
	}
	master, err := platformKey(ctx, s.Keys, false)
	if err != nil {
		return err
	}
	key, err := open(master, r.Key, keyPlace(r.ID, r.OwnerID))
	if err != nil { // a chave é outra: nada do que se gravasse abriria
		return errors.Join(err, s.close(ctx, r, ending{cp.RecordingLost, cp.Platform}))
	}
	values, err := s.Platform.KnownSecrets(ctx, r.SandboxID)
	if err != nil {
		return err
	}
	c, err := s.register(r, key, policy)
	if err != nil { // começou agora por outro caminho
		return nil
	}
	c.learn(values)
	s.Tell(ctx, r.SandboxID, r.Session, true)
	s.launch(c, nil)
	return nil
}

// unconfirmed para as gravações que ficaram tempo demais sem confirmação.
func (s *Service) unconfirmed() {
	for _, c := range s.captures(func(cp.Recording) bool { return true }) {
		c.mu.Lock()
		late := s.Now().Sub(c.checked) > grace
		c.mu.Unlock()
		if late {
			c.stop(ending{cp.RecordingLost, cp.Platform})
		}
	}
}

// Recheck é o Refresh de quem acabou de mudar um acesso. Uma falha não desfaz a mudança: Run
// confere de novo em seguida.
func (s *Service) Recheck(ctx context.Context) {
	ctx, done := settle(ctx)
	defer done()
	if err := s.Refresh(ctx); err != nil {
		s.Log.WarnContext(ctx, "não foi possível conferir as gravações", "erro", err)
	}
}

// Run confere as gravações até ctx acabar.
func (s *Service) Run(ctx context.Context) {
	tick := time.NewTicker(checkEvery)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			s.Recheck(ctx)
		}
	}
}
