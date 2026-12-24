package recordings

import (
	"context"
	"errors"
	"maps"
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
	s.prune(list)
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
		failed = errors.Join(failed, s.check(ctx, rules, live, r))
	}
	s.unconfirmed()
	return failed
}

// check para a gravação que não pode continuar e confirma a que pode.
func (s *Service) check(ctx context.Context, rules *policies, live map[string]cp.LiveSandbox, r cp.Recording) error {
	policy, why, err := s.allowed(ctx, rules, live, r)
	switch {
	case err != nil:
	case why != "" || s.isOver(r.ID):
		return s.end(ctx, []cp.Recording{r}, ending{why, cp.Platform})
	default:
		err = s.keep(ctx, r, policy)
	}
	if s.waitedTooLong(r.ID, err) {
		err = errors.Join(err, s.close(ctx, r, ending{cp.RecordingLost, cp.Platform}))
	}
	return err
}

func (s *Service) isOver(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, over := s.over[id]
	return over
}

// waitedTooLong diz se a gravação aberta no banco está há tempo demais sem conseguir continuar
// neste processo. As que gravam aqui são de unconfirmed.
func (s *Service) waitedTooLong(id string, err error) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err == nil || s.open[id] != nil {
		delete(s.waiting, id)
		return false
	}
	since, waiting := s.waiting[id]
	if !waiting {
		s.waiting[id] = s.Now()
		return false
	}
	return s.Now().Sub(since) > grace
}

// prune esquece o que se anotou das que já pararam no banco ou foram apagadas.
func (s *Service) prune(list []cp.Recording) {
	open := map[string]bool{}
	for _, r := range list {
		open[r.ID] = r.EndedAt == nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	maps.DeleteFunc(s.over, func(id string, _ ending) bool { return !open[id] })
	maps.DeleteFunc(s.waiting, func(id string, _ time.Time) bool { return !open[id] })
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
	if err := s.learn(c, values); err != nil {
		c.stop(ending{cp.RecordingTooManySecrets, cp.Platform})
		return nil
	}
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
	// Primeiro registrar: o valor entregue à sandbox daqui em diante já passa por Learn.
	c, err := s.register(r, key, policy)
	if err != nil { // começou agora por outro caminho
		return nil
	}
	if goes, err := s.ready(ctx, c); !goes || err != nil {
		s.undo(ctx, c)
		if how, stopped := errors.AsType[ending](context.Cause(c.ctx)); stopped { // alguém a parou enquanto isso
			err = s.close(ctx, r, how)
		}
		return err
	}
	s.Tell(ctx, r.SandboxID, r.Session)
	s.launch(c, nil)
	return nil
}

// ready prepara a gravação que se retoma. false diz que ela não continua: a lista é de antes,
// e ela pode ter parado aqui mesmo depois disso.
func (s *Service) ready(ctx context.Context, c *capture) (bool, error) {
	now, err := s.Store.Recordings(ctx, cp.RecordingFilter{ID: c.rec.ID})
	if err != nil {
		return false, err
	}
	if len(now) != 1 || now[0].EndedAt != nil || now[0].Chunks != c.rec.Chunks {
		return false, nil // com mais pedaços do que se leu, a próxima conferência a retoma
	}
	values, err := s.Platform.KnownSecrets(ctx, c.rec.SandboxID)
	if err != nil {
		return false, err
	}
	if s.learn(c, values) != nil {
		c.stop(ending{cp.RecordingTooManySecrets, cp.Platform})
		return false, nil
	}
	return true, nil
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

// Run confere as gravações até ctx acabar. A primeira vez retoma as que a partida de antes
// deixou abertas: é aqui, e não antes de a plataforma atender, para nenhuma a impedir de
// começar.
func (s *Service) Run(ctx context.Context) {
	s.Recheck(ctx)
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
