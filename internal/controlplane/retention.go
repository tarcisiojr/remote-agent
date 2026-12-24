package controlplane

import (
	"context"
	"errors"
	"fmt"
	"time"

	"remote-agents/internal/controlplane/notify"
)

// Este arquivo apaga as sandboxes suspensas de que ninguém se lembra. Nada é
// apagado na hora: o dono recebe um aviso com a data, e a data é cumprida mesmo
// que o administrador encurte o prazo depois.

const (
	// deletionNotice é a antecedência do aviso. Como a data nunca é antes dela,
	// ligar ou encurtar a limpeza também dá este prazo ao que já existe.
	deletionNotice        = time.Duration(deletionNoticeSeconds) * time.Second
	deletionNoticeSeconds = 7 * day
	// minNotice é há quanto tempo o aviso precisa estar registrado.
	minNotice = 3 * 24 * time.Hour
)

// Motivos de a plataforma não apagar uma sandbox.
const (
	HoldPinned  = "pinned"
	HoldUnsent  = "unsent"
	HoldUnknown = "unknown"
)

// deletion é o que a política diz de uma sandbox suspensa.
type deletion struct {
	due    time.Time // quando a política a alcança; zero, nunca
	hold   string    // por que ela fica mesmo assim
	done   bool      // pela regra das tarefas concluídas
	silent bool      // sem aviso: ver agreed
	loose  bool      // a política não deixa fixar: a fixação não a segura
	origin PolicyOrigin
}

// deletionOf aplica a política. done diz se a tarefa da sandbox foi concluída.
func (p Policy) deletionOf(sb Sandbox, done bool) deletion {
	if sb.State != StateSuspended || sb.Pool != "" {
		return deletion{}
	}
	since := sb.UpdatedAt
	if sb.SuspendedAt != nil {
		since = *sb.SuspendedAt
	}
	after := func(s Setting) time.Time {
		if s.Value == 0 {
			return time.Time{}
		}
		return since.Add(time.Duration(s.Value) * time.Second)
	}
	d := deletion{due: after(p.KeepSuspended), origin: p.KeepSuspended.Origin}
	if due := after(p.DoneKeep); done && !due.IsZero() {
		// O trabalho foi aceito, então ele não segura a sandbox; só pede o aviso.
		d = deletion{due: due, origin: p.DoneKeep.Origin, done: true, silent: p.agreed(sb)}
	}
	d.loose = p.PinnedPerUser.Value == 0
	switch {
	case sb.Pinned && !d.loose:
		d.hold = HoldPinned
	case d.due.IsZero() || d.done:
	case sb.Work == WorkUnsent:
		d.hold = HoldUnsent
	case sb.Work != WorkClean:
		d.hold = HoldUnknown
	}
	return d
}

// agreed diz se a sandbox de uma tarefa concluída sai sem aviso: ela disse que
// tudo foi enviado, ninguém prometeu outra data nem a fixou, e o prazo já valia
// quando ela foi suspensa. Na dúvida, o dono é avisado.
func (p Policy) agreed(sb Sandbox) bool {
	return sb.Work == WorkClean && sb.DeleteAt == nil && !sb.Pinned && sb.AgreedKeep != 0 && p.DoneKeep.Value >= sb.AgreedKeep
}

// date é quando a sandbox seria apagada, vista de agora.
func (d deletion) date(r Retention, now time.Time) time.Time {
	if d.silent {
		return d.due
	}
	if r.DeleteAt != nil && !d.due.After(*r.DeleteAt) {
		return *r.DeleteAt
	}
	if soonest := now.Add(deletionNotice); d.due.Before(soonest) {
		return soonest
	}
	return d.due
}

// WatchReclaim roda ReclaimSuspended a cada interval até ctx terminar.
func (s *Service) WatchReclaim(ctx context.Context, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.routineDone(ctx, RoutineReclaim, "limpeza das sandboxes suspensas falhou", s.ReclaimSuspended(ctx))
		}
	}
}

// ReclaimSuspended dá um passo em cada sandbox suspensa: avisa, espera ou apaga.
// Tudo o que decide está no banco, e um reinício não perde nem repete avisos.
// As de tarefas concluídas são de Retire.
func (s *Service) ReclaimSuspended(ctx context.Context) error {
	policies, err := s.Policies(ctx)
	if err != nil {
		return err
	}
	done, err := s.doneSandboxes(ctx)
	if err != nil {
		return err
	}
	list, err := s.store.ListSandboxes(ctx, Everything)
	if err != nil {
		return err
	}
	var errs []error
	for _, sb := range list {
		if sb.State != StateSuspended {
			continue
		}
		p := policies(sb.TeamID)
		if err := s.followKeep(ctx, sb, p); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", sb.ID, err))
		}
		if done[sb.ID] {
			continue
		}
		if err := s.reclaim(ctx, sb, p.deletionOf(sb, false)); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", sb.ID, err))
		}
	}
	return errors.Join(errs...)
}

// followKeep acompanha o prazo das concluídas quando ele é ampliado ou
// desligado: voltar depois ao antigo é encurtar, e pede aviso.
func (s *Service) followKeep(ctx context.Context, sb Sandbox, p Policy) error {
	keep := p.DoneKeep.Value
	if sb.AgreedKeep == 0 || keep != 0 && keep <= sb.AgreedKeep {
		return nil
	}
	return s.store.SetSandboxAgreedKeep(ctx, sb.ID, sb.AgreedKeep, keep)
}

// followAll faz o mesmo com todas antes de uma política nova valer: entre uma
// rodada e outra, o prazo pode ir e voltar.
func (s *Service) followAll(ctx context.Context, policies Policies) error {
	list, err := s.store.ListSandboxes(ctx, Everything)
	if err != nil {
		return err
	}
	for _, sb := range list {
		if sb.State != StateSuspended {
			continue
		}
		if err := s.followKeep(ctx, sb, policies(sb.TeamID)); err != nil && !errors.Is(err, ErrNotFound) {
			return err
		}
	}
	return nil
}

// FollowPolicies acompanha a política que acabou de mudar com um time ou com uma
// sandbox que trocou de time. Se falhar, a próxima rodada da limpeza o faz.
func (s *Service) FollowPolicies(ctx context.Context) {
	policies, err := s.Policies(ctx)
	if err == nil {
		err = s.followAll(ctx, policies)
	}
	if err != nil {
		s.log.WarnContext(ctx, "prazos não conferidos depois da mudança", "erro", err)
	}
}

// doneSandboxes são as das tarefas concluídas.
func (s *Service) doneSandboxes(ctx context.Context) (map[string]bool, error) {
	tasks, err := s.store.DoneTasks(ctx)
	done := make(map[string]bool, len(tasks))
	for _, t := range tasks {
		done[t.SandboxID] = true
	}
	return done, err
}

// reclaim dá o próximo passo da exclusão de uma sandbox. Quem a retoma ou fixa
// no meio ganha: cada passo confere no banco que ela não mudou.
func (s *Service) reclaim(ctx context.Context, sb Sandbox, d deletion) error {
	now := s.now().UTC()
	err := func() error {
		switch {
		case d.due.IsZero() || d.hold != "":
			return s.keep(ctx, sb, d, now)
		case d.silent:
			if now.After(d.due) {
				return s.expireDone(ctx, sb, d)
			}
			return nil
		case sb.DeleteAt == nil || d.due.After(*sb.DeleteAt):
			return s.schedule(ctx, sb, d, now)
		case !sb.NoticeSent:
			// Se ele saiu só agora, a data mudou no banco, e expire a recusa.
			if err := s.sendNotice(ctx, sb, d, now); err != nil {
				return err
			}
		}
		if now.Before(*sb.DeleteAt) || sb.NoticeAt == nil || now.Sub(*sb.NoticeAt) < minNotice {
			return nil
		}
		return s.expire(ctx, sb, d)
	}()
	if errors.Is(err, ErrConflict) || errors.Is(err, ErrNotFound) {
		return nil // retomada, fixada ou apagada enquanto isso
	}
	return err
}

// keep desfaz a exclusão marcada e, se é o trabalho não enviado que segura a
// sandbox, conta isso ao dono uma vez.
func (s *Service) keep(ctx context.Context, sb Sandbox, d deletion, now time.Time) error {
	if sb.DeleteAt != nil {
		if err := s.store.SetSandboxRetention(ctx, sb.ID, Retention{}); err != nil {
			return err
		}
		s.Audit(ctx, platformUser, "sandbox.delete_cancel", sb.ID, "")
		sb.Retention = Retention{}
	}
	if d.due.IsZero() || d.hold == HoldPinned || sb.NoticeAt != nil || now.Before(d.due.Add(-deletionNotice)) {
		return nil
	}
	if err := s.store.SetSandboxRetention(ctx, sb.ID, Retention{NoticeAt: &now, NoticeSent: true}); err != nil {
		return err
	}
	s.Decided(ctx, DecisionHold, "sandbox.delete_hold", sb.ID, "motivo="+d.hold)
	reason := "tem trabalho que não foi enviado a nenhum repositório"
	if d.hold == HoldUnknown {
		reason = "pode ter trabalho não enviado: ela não respondeu ao ser suspensa"
	}
	s.Notify(sb.OwnerID, s.retentionText(ctx, sb, "está suspensa há bastante tempo e "+reason+
		". Ela continua guardada. Retome-a para enviar o que importa, ou apague-a se não precisar mais"))
	return nil
}

// schedule registra o aviso com a data, já uma semana à frente ou mais.
func (s *Service) schedule(ctx context.Context, sb Sandbox, d deletion, now time.Time) error {
	if now.Before(d.due.Add(-deletionNotice)) {
		if sb.DeleteAt == nil {
			return nil
		}
		// O prazo foi ampliado: a data antiga não vale mais, e haverá outro aviso.
		return s.store.SetSandboxRetention(ctx, sb.ID, Retention{})
	}
	at := d.date(Retention{}, now)
	r := Retention{DeleteAt: &at, NoticeAt: &now}
	if err := s.store.SetSandboxRetention(ctx, sb.ID, r); err != nil {
		return err
	}
	sb.Retention = r
	s.Decided(ctx, DecisionNotice, "sandbox.delete_notice", sb.ID, "data="+at.UTC().Format(time.DateOnly))
	return s.sendNotice(ctx, sb, d, now)
}

// sendNotice leva o aviso ao canal do dono. Com o canal fora do ar, tenta de
// novo na próxima rodada; se só chegar perto da data, ela é adiada para restar
// minNotice. Sem nunca chegar, vale o aviso da interface.
func (s *Service) sendNotice(ctx context.Context, sb Sandbox, d deletion, now time.Time) error {
	r := sb.Retention
	if soonest := now.Add(minNotice); r.DeleteAt.Before(soonest) {
		r.DeleteAt = &soonest
	}
	why := "está suspensa há bastante tempo"
	switch {
	case d.done && sb.Work == WorkUnsent:
		why = "é de uma tarefa concluída e tem trabalho não enviado"
	case d.done && sb.Work != WorkClean:
		why = "é de uma tarefa concluída e pode ter trabalho não enviado"
	case d.done:
		why = "é de uma tarefa concluída, com tudo enviado, e o prazo para apagá-la só passou a valer depois que ela parou"
	}
	text := s.retentionText(ctx, sb, fmt.Sprintf("%s. Ela será apagada em %s. Para ficar com ela, retome-a ou fixe-a antes disso", why, r.DeleteAt.UTC().Format("02/01/2006")))
	if err := s.notifyNow(ctx, sb.OwnerID, text); err != nil {
		s.log.WarnContext(ctx, "aviso de exclusão não entregue; vou tentar de novo", "sandbox", sb.ID, "erro", err)
		return nil
	}
	r.NoticeSent = true
	return s.store.SetSandboxRetention(ctx, sb.ID, r)
}

func (s *Service) retentionText(ctx context.Context, sb Sandbox, what string) string {
	text := "*" + s.noticeTitle(ctx, sb) + "* " + what + "."
	if link := s.SessionURL(sb.ID, ""); link != "" {
		text += "\n" + notify.Link(link, "Abrir a sandbox")
	}
	return text
}

// expire apaga a sandbox cuja data chegou.
func (s *Service) expire(ctx context.Context, sb Sandbox, d deletion) error {
	if err := s.store.ExpireSandbox(ctx, sb.ID, d.expiry(sb)); err != nil {
		return err
	}
	decision := DecisionDelete
	if d.done {
		decision = DecisionDeleteDone
	}
	s.Decided(ctx, decision, "sandbox.delete_expired", sb.ID, "avisada em "+sb.NoticeAt.UTC().Format(time.DateOnly))
	s.erase(ctx, sb)
	return nil
}

// expireDone apaga, sem aviso, a de uma tarefa concluída com tudo enviado.
func (s *Service) expireDone(ctx context.Context, sb Sandbox, d deletion) error {
	if err := s.store.ExpireSandbox(ctx, sb.ID, d.expiry(sb)); err != nil {
		return err
	}
	s.Decided(ctx, DecisionDeleteDone, "sandbox.delete", sb.ID, "")
	s.erase(ctx, sb)
	return nil
}

func (d deletion) expiry(sb Sandbox) Expiry {
	return Expiry{SuspendedAt: sb.SuspendedAt, DeleteAt: sb.DeleteAt, PinnedToo: d.loose}
}

// Decided registra uma decisão da plataforma na auditoria e nas medidas.
func (s *Service) Decided(ctx context.Context, decision, action, target, detail string) {
	s.Audit(ctx, platformUser, action, target, detail)
	s.meter.Decision(decision)
}
