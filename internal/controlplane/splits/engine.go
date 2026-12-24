package splits

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"slices"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/ids"
	"remote-agents/internal/protocol"
)

const (
	// partSession é a sessão do agente de uma parte. O nome é fixo: o agentd recusa a
	// segunda, e uma réplica que caiu depois de abri-la não abre outra.
	partSession = "parte"
	// readyTimeout é quanto uma sandbox tem para subir e o agente abrir.
	readyTimeout = 15 * time.Minute
	// releaseAfter deixa o agente que terminou dizer a última palavra antes de a sandbox
	// desligar.
	releaseAfter = 30 * time.Second
	// goneAfter é a folga entre abrir a sessão e o Relay a contar.
	goneAfter = time.Minute
	// quietAfter é quanto a sandbox de origem fica parada antes de ceder a vaga.
	quietAfter = 2 * time.Minute
)

// Kick pede uma rodada agora. Um pedido já à espera basta: a rodada olha tudo.
func (s *Service) Kick() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Watch leva as divisões até ctx acabar.
func (s *Service) Watch(ctx context.Context, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-s.wake: // a rodada que começa atende o que foi pedido até aqui
		default:
		}
		err := s.Round(ctx)
		if ctx.Err() != nil { // o desligamento não é falha
			return
		}
		s.meter.Routine(cp.RoutineSplits, err)
		if err != nil {
			s.log.WarnContext(ctx, "rotina das tarefas divididas falhou", "erro", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-s.wake:
		}
	}
}

// Round anda um passo em cada divisão aberta, da que espera há mais tempo. Uma que falha
// não para as outras.
func (s *Service) Round(ctx context.Context) error {
	s.turn.Lock()
	defer s.turn.Unlock()
	open, err := s.store.OpenSplits(ctx)
	if err != nil || len(open) == 0 {
		return err
	}
	live, liveErr := s.svc.LiveSandboxes(ctx)
	errs := []error{liveErr}
	for _, sp := range open {
		if err := s.step(ctx, sp, view{live, liveErr == nil}); err != nil {
			errs = append(errs, fmt.Errorf("tarefa %s: %w", sp.ID, err))
		}
	}
	return errors.Join(errs...)
}

// view é o que as sandboxes contaram; sem known, o Relay não respondeu inteiro.
type view struct {
	live  map[string]cp.LiveSandbox
	known bool
}

func (s *Service) step(ctx context.Context, sp cp.Split, now view) error {
	var errs []error
	for _, p := range sp.All() {
		if p.SandboxID == "" {
			continue
		}
		var err error
		switch {
		case p.State.Ended() && !p.Released:
			err = s.release(ctx, sp, *p, now)
		case p.Live():
			err = s.follow(ctx, sp, *p, now)
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("parte %s: %w", p.Key, err))
		}
	}
	sp, err := s.advance(ctx, sp.ID)
	if err == nil {
		err = s.startNext(ctx, sp, now)
	}
	return errors.Join(append(errs, err)...)
}

// mark muda a parte se ela ainda é a tentativa e a sandbox que se viu, e se fn a aceita.
// Quem cancelou, refez ou concluiu no meio tem a palavra.
func (s *Service) mark(ctx context.Context, id string, seen cp.SplitPart, fn func(*cp.SplitPart)) error {
	_, err := cp.ChangeSplit(ctx, s.store, id, func(sp *cp.Split) error {
		p, err := sp.Find(seen.Key)
		if err != nil {
			return err
		}
		if p.Attempt != seen.Attempt || p.SandboxID != seen.SandboxID || p.State != seen.State {
			return errMoved
		}
		fn(p)
		return nil
	})
	if errors.Is(err, errMoved) || errors.Is(err, cp.ErrNotFound) {
		return nil
	}
	return err
}

var errMoved = errors.New("a parte já mudou")

func (s *Service) fail(ctx context.Context, sp cp.Split, p cp.SplitPart, reason string) error {
	failed := false
	err := s.mark(ctx, sp.ID, p, func(p *cp.SplitPart) {
		p.End(cp.PartFailed, reason, s.now().UTC())
		failed = true
	})
	if err == nil && failed {
		s.svc.NotifySplit(ctx, sp, "uma parte falhou e espera você", fmt.Sprintf(": %q, porque %s", p.Title, reason))
	}
	return err
}

// release desliga a sandbox de quem terminou, também a que ainda estava nascendo quando a
// pessoa cancelou. A de quem falhou ou concluiu espera a pessoa sair dela.
func (s *Service) release(ctx context.Context, sp cp.Split, p cp.SplitPart, now view) error {
	sb, err := s.store.GetSandbox(ctx, p.SandboxID)
	switch {
	case errors.Is(err, cp.ErrNotFound):
	case err != nil:
		return err
	case sb.State == cp.StateProvisioning || sb.State == cp.StateResuming:
		return nil // só dá para desligá-la depois de ligada
	case sb.State == cp.StateRunning:
		if p.State == cp.PartDone && sp.State != cp.SplitCanceled && p.EndedAt != nil && s.now().Sub(*p.EndedAt) < releaseAfter {
			return nil
		}
		if (p.State == cp.PartDone || p.State == cp.PartFailed) && sp.State != cp.SplitCanceled && s.occupied(p, now) {
			return nil
		}
		if err := s.svc.SuspendForSplit(ctx, sb.ID); err != nil {
			return err
		}
	}
	return s.mark(ctx, sp.ID, p, func(p *cp.SplitPart) { p.Released = true })
}

// occupied diz se alguém usa a sandbox de uma parte que terminou. Sem saber, espera um tempo.
// Na de uma parte pronta, só conta quem está ligado: o agente dela ainda pode estar ocupado.
func (s *Service) occupied(p cp.SplitPart, now view) bool {
	live, connected := now.live[p.SandboxID]
	if !now.known || !connected || !live.Reported {
		return p.EndedAt != nil && s.now().Sub(*p.EndedAt) < readyTimeout
	}
	return attended(live) || p.State == cp.PartFailed && s.working(live)
}

// attended diz se há alguém ligado à sandbox.
func attended(live cp.LiveSandbox) bool {
	for _, n := range live.Terminals {
		if n > 0 {
			return true
		}
	}
	return slices.ContainsFunc(live.Sessions, func(i protocol.SessionInfo) bool { return i.Attached > 0 })
}

// working diz se alguma sessão trabalha, ou trabalhou há pouco.
func (s *Service) working(live cp.LiveSandbox) bool {
	return slices.ContainsFunc(live.Sessions, func(i protocol.SessionInfo) bool {
		return i.Busy || i.Input == protocol.InputBusy || s.now().Sub(i.LastActivity) < quietAfter
	})
}

// follow confere a parte que ocupa uma sandbox: abre o agente quando ela sobe, e percebe o
// que caiu.
func (s *Service) follow(ctx context.Context, sp cp.Split, p cp.SplitPart, now view) error {
	sb, err := s.store.GetSandbox(ctx, p.SandboxID)
	if errors.Is(err, cp.ErrNotFound) {
		return s.fail(ctx, sp, p, "a sandbox dela foi apagada")
	}
	if err != nil {
		return err
	}
	switch sb.State {
	case cp.StateFailed:
		return s.fail(ctx, sp, p, "a sandbox falhou: "+sb.LastError)
	case cp.StateDeleting:
		return s.fail(ctx, sp, p, "a sandbox dela foi apagada")
	case cp.StateSuspending, cp.StateSuspended, cp.StateResuming: // religada depressa, só se vê uma delas
		if p.Paused {
			return nil
		}
		return s.mark(ctx, sp.ID, p, func(p *cp.SplitPart) { p.Paused = true })
	case cp.StateRunning:
		if !now.known {
			return nil
		}
		return s.session(ctx, sp, p, sb, now)
	}
	return s.late(ctx, sp, p)
}

// late desiste de quem não ficou pronta a tempo.
func (s *Service) late(ctx context.Context, sp cp.Split, p cp.SplitPart) error {
	if p.State != cp.PartStarting || p.Paused || p.StartedAt == nil || s.now().Sub(*p.StartedAt) < readyTimeout {
		return nil
	}
	reason := "a sandbox não ficou pronta a tempo"
	if p.Detail != "" {
		reason += ": " + p.Detail
	}
	return s.fail(ctx, sp, p, reason)
}

func (s *Service) session(ctx context.Context, sp cp.Split, p cp.SplitPart, sb cp.Sandbox, now view) error {
	live, connected := now.live[sb.ID]
	if !connected || !live.Reported {
		return s.late(ctx, sp, p)
	}
	open := slices.ContainsFunc(live.Sessions, func(i protocol.SessionInfo) bool { return i.Name == partSession })
	switch {
	case open && p.State == cp.PartRunning && !p.Paused:
		return nil
	case open:
		return s.opened(ctx, sp, p)
	case p.State == cp.PartRunning && !p.Paused:
		if p.OpenedAt != nil && s.now().Sub(*p.OpenedAt) < goneAfter {
			return nil
		}
		return s.fail(ctx, sp, p, "o agente fechou sem dizer que terminou")
	}
	// Quem cancela muda a divisão antes: relida agora, a sessão de uma parte cancelada não
	// abre.
	fresh, err := s.store.GetSplit(ctx, sp.ID)
	if err != nil {
		return err
	}
	if f, err := fresh.Find(p.Key); err != nil || fresh.Held || !f.Live() || f.SandboxID != p.SandboxID {
		return nil
	}
	if err := s.launch(ctx, fresh, p, sb); err != nil {
		if err := s.explain(ctx, sp, p, err.Error()); err != nil {
			return err
		}
		return s.late(ctx, sp, p)
	}
	return s.opened(ctx, sp, p)
}

func (s *Service) opened(ctx context.Context, sp cp.Split, p cp.SplitPart) error {
	return s.mark(ctx, sp.ID, p, func(p *cp.SplitPart) {
		p.State, p.Detail, p.Paused, p.OpenedAt = cp.PartRunning, "", false, new(s.now().UTC())
	})
}

// launch abre o agente da parte, ou continua a conversa dela depois de uma pausa.
func (s *Service) launch(ctx context.Context, sp cp.Split, p cp.SplitPart, sb cp.Sandbox) error {
	owner, err := s.owner(ctx, sp)
	if err != nil {
		return err
	}
	ref := p.Ref(sp.ID)
	text := prompt(sp, p)
	req := cp.TaskCommandRequest{Agent: sp.Agent, PermissionMode: sp.PermissionMode, Conversation: conversation(ref), Prompt: text}
	if p.OpenedAt != nil {
		req.Resume, req.Prompt, req.Fresh = true, resumed, resumed+"\n\n"+text
	}
	cmd, err := s.svc.TaskCommand(ctx, sb, req)
	if err != nil {
		return err
	}
	_, err = s.svc.OpenSession(ctx, s.sessions, sb, cp.SessionRequest{Name: partSession, Launch: cmd, Mark: s.svc.PartMark(ref, owner)})
	return err
}

func conversation(ref cp.PartRef) string {
	sum := sha256.Sum256([]byte("parte:" + ref.Task()))
	return ids.FormatUUID([16]byte(sum[:16]))
}

// owner lê a pessoa como ela está agora: bloqueada, nada dela trabalha.
func (s *Service) owner(ctx context.Context, sp cp.Split) (cp.User, error) {
	u, err := s.store.GetUser(ctx, sp.OwnerID)
	if err != nil {
		return cp.User{}, err
	}
	return u, cp.CheckOperator(u)
}

// next diz para onde a divisão vai; vazio, fica onde está.
func next(sp cp.Split) cp.SplitState {
	switch sp.State {
	case cp.SplitJoining:
		if sp.Join.State == cp.PartDone {
			return cp.SplitDone
		}
	case cp.SplitRunning:
		if slices.ContainsFunc(sp.Parts, func(p cp.SplitPart) bool { return !p.State.Ended() || p.State == cp.PartFailed }) {
			return "" // a que falhou espera a pessoa
		}
		changed := slices.ContainsFunc(sp.Parts, func(p cp.SplitPart) bool { return p.State == cp.PartDone && p.Commit != "" })
		if changed && !sp.Separate {
			return cp.SplitJoining
		}
		return cp.SplitDone
	}
	return ""
}

// advance passa a divisão à etapa final ou ao fim, quando as partes deixam.
func (s *Service) advance(ctx context.Context, id string) (cp.Split, error) {
	sp, err := s.store.GetSplit(ctx, id)
	if err != nil || next(sp) == "" {
		return sp, err
	}
	sp, err = cp.ChangeSplit(ctx, s.store, id, func(sp *cp.Split) error {
		to := next(*sp)
		if to == "" {
			return errMoved
		}
		sp.State = to
		if to == cp.SplitJoining {
			sp.Join = cp.SplitPart{Key: cp.JoinKey, Title: "Juntar as partes", State: cp.PartWaiting, Attempt: 1}
		}
		return nil
	})
	if errors.Is(err, errMoved) {
		return s.store.GetSplit(ctx, id)
	}
	if err == nil && sp.State == cp.SplitDone {
		s.svc.NotifySplit(ctx, sp, outcome(sp), "")
	}
	return sp, err
}

func outcome(sp cp.Split) string {
	switch {
	case sp.Join.ChangeURL != "":
		return "as partes foram reunidas em " + sp.Join.ChangeURL
	case !slices.ContainsFunc(sp.Parts, func(p cp.SplitPart) bool { return p.Commit != "" }):
		return "terminou sem mudanças para reunir"
	}
	return "todas as partes terminaram"
}

// startNext cria a sandbox da próxima parte que espera. É uma por rodada: a divisão que
// começou uma vai para o fim da fila, e as outras têm a vez delas.
func (s *Service) startNext(ctx context.Context, sp cp.Split, now view) error {
	if !sp.Active() || sp.Held {
		return nil
	}
	parts := []*cp.SplitPart{&sp.Join}
	if sp.State == cp.SplitRunning {
		parts = sp.All()[:len(sp.Parts)]
	}
	var p *cp.SplitPart
	busy := 0
	for _, c := range parts {
		if c.Live() && !c.Paused {
			busy++
		}
		if p == nil && c.State == cp.PartWaiting {
			p = c
		}
	}
	if p == nil {
		return nil
	}
	owner, err := s.owner(ctx, sp)
	if err != nil {
		return s.refused(ctx, sp, *p, err)
	}
	policy, err := s.svc.PolicyFor(ctx, sp.TeamID)
	if err != nil {
		return err
	}
	if busy >= int(policy.Split.Parallel.Value) {
		return nil
	}
	err = s.birth(ctx, owner, sp, *p)
	switch {
	case errors.Is(err, cp.ErrSplitChanged): // outra mudança veio antes; a próxima rodada vê
		s.Kick()
		return nil
	case err == nil:
		s.svc.Audit(ctx, owner, "split.part_start", sp.ID, "parte="+p.Key)
		s.Kick()
		return nil
	case waits(err):
		if busy == 0 {
			s.yieldParent(ctx, sp, err, now)
		}
		return s.explain(ctx, sp, *p, err.Error())
	}
	return s.refused(ctx, sp, *p, err)
}

// waits diz se a falta é de vaga, que passa.
func waits(err error) bool {
	var share *cp.PartsShareError
	return cp.NoRoom(err) || errors.As(err, &share)
}

// refused falha a parte pelo que as regras recusam. O que não é uma recusa, como o banco
// fora do ar, tenta de novo na próxima rodada.
func (s *Service) refused(ctx context.Context, sp cp.Split, p cp.SplitPart, err error) error {
	var account *cp.AccountMissingError
	refusal := errors.As(err, &account) || cp.RepoDenied(err)
	for _, kind := range []error{cp.ErrForbidden, cp.ErrInvalidInput, cp.ErrNotFound, cp.ErrConflict} {
		refusal = refusal || errors.Is(err, kind)
	}
	if refusal {
		return s.fail(ctx, sp, p, err.Error())
	}
	return errors.Join(err, s.explain(ctx, sp, p, "a plataforma teve uma falha ao começar esta parte e tenta de novo"))
}

// explain guarda por que a parte espera, uma vez só: cada gravação a leva ao fim da fila.
func (s *Service) explain(ctx context.Context, sp cp.Split, p cp.SplitPart, reason string) error {
	if p.Detail == reason {
		return nil
	}
	return s.mark(ctx, sp.ID, p, func(p *cp.SplitPart) { p.Detail = reason })
}

// birth cria a sandbox da parte, com o que a pessoa, o time e a origem podem agora.
func (s *Service) birth(ctx context.Context, owner cp.User, sp cp.Split, p cp.SplitPart) error {
	if sp.Parent != "" {
		switch sb, err := s.store.GetSandbox(ctx, sp.Parent); {
		case err == nil:
			sp.Ceiling = cp.CeilingOf(sb)
		case !errors.Is(err, cp.ErrNotFound): // apagada, vale o que ela tinha
			return err
		}
	}
	checked := sp
	if err := s.check(ctx, owner, &checked); err != nil {
		return err
	}
	if err := s.svc.PartRoom(ctx, sp.OwnerID, sp.TeamID); err != nil {
		return err
	}
	place := func(sandboxID string) cp.Split {
		out := sp
		out.Parts = slices.Clone(sp.Parts)
		at, _ := out.Find(p.Key) // p saiu desta divisão
		at.State, at.SandboxID, at.Detail, at.StartedAt = cp.PartStarting, sandboxID, "", new(s.now().UTC())
		return out
	}
	_, err := s.svc.CreateSandbox(ctx, owner, cp.CreateSandboxRequest{
		Title: p.Title, Auto: true, Agent: sp.Agent, Blueprint: checked.Blueprint, RepoURL: sp.RepoURL, Branch: sp.Base, ConnectionID: checked.ConnectionID,
		TeamID: sp.TeamID, Size: sp.Size, OwnVariables: sp.Variables,
		Part: &cp.PartBirth{Task: p.Ref(sp.ID).Task(), Ceiling: sp.Ceiling, Place: place},
	})
	return err
}

// yieldParent desliga a sandbox de origem que não faz nada, se é ela que segura a vaga: as
// partes esperariam por ela, e ela, pelas partes.
func (s *Service) yieldParent(ctx context.Context, sp cp.Split, err error, now view) {
	var mine *cp.RunningLimitError
	var team *cp.TeamRunningLimitError
	if sp.Parent == "" || !now.known || !errors.As(err, &mine) && !errors.As(err, &team) {
		return
	}
	sb, err := s.store.GetSandbox(ctx, sp.Parent)
	live, connected := now.live[sp.Parent]
	if err != nil || sb.OwnerID != sp.OwnerID || sb.State != cp.StateRunning || sb.Pinned || !connected || !live.Reported || attended(live) || s.working(live) {
		return
	}
	if err := s.svc.SuspendForSplit(ctx, sb.ID); err != nil {
		s.log.WarnContext(ctx, "a sandbox de origem não cedeu a vaga", "divisao", sp.ID, "sandbox", sb.ID, "erro", err)
	}
}
