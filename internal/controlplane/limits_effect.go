package controlplane

import (
	"context"
	"time"
)

// Usage é quanto a instalação tem agora, para o administrador.
type Usage struct {
	Running   int `json:"running"`
	Suspended int `json:"suspended"`
	// Scheduled são as suspensas com data para serem apagadas.
	Scheduled int `json:"scheduled"`
	// Held são as que a limpeza não apaga por terem trabalho não enviado, ou por
	// não se saber.
	Held int `json:"held"`
}

// LimitsEffect é o que uma mudança nos limites faria com o que existe hoje.
type LimitsEffect struct {
	// Suspended são as ligadas sem uso que seriam suspensas em seguida.
	Suspended int `json:"suspended"`
	// Deleted são as suspensas que seriam avisadas e apagadas em 7 dias, ou na
	// data que o aviso já prometeu.
	Deleted int `json:"deleted"`
	// Silent são as de tarefas concluídas, com tudo enviado, que saem nos
	// próximos 7 dias sem aviso, no prazo que já valia quando foram suspensas.
	Silent int `json:"silent"`
	// Held são as que passariam do prazo, mas ficam por causa do trabalho não
	// enviado.
	Held int `json:"held"`
	// OverRunning são as pessoas com mais ligadas do que o novo limite. Nada é
	// desligado: elas só não ligam outra.
	OverRunning int `json:"overRunning"`
	// Resized são as sandboxes que mudariam de recursos ao serem retomadas.
	Resized int `json:"resized"`
}

// LimitsUsage conta o que há ligado, suspenso e a apagar.
func (s *Service) LimitsUsage(ctx context.Context, user User) (Usage, error) {
	if err := Authorize(user, ManageLimits, OrgWide); err != nil {
		return Usage{}, err
	}
	policies, err := s.Policies(ctx)
	if err != nil {
		return Usage{}, err
	}
	done, err := s.doneSandboxes(ctx)
	if err != nil {
		return Usage{}, err
	}
	list, err := s.store.ListSandboxes(ctx, Everything)
	if err != nil {
		return Usage{}, err
	}
	var out Usage
	for _, sb := range list {
		switch {
		case sb.State.On():
			out.Running++
		case sb.State == StateSuspended:
			out.Suspended++
			if sb.DeleteAt != nil {
				out.Scheduled++
			}
			if d := policies(sb.TeamID).deletionOf(sb, done[sb.ID]); d.hold == HoldUnsent || d.hold == HoldUnknown {
				out.Held++
			}
		}
	}
	return out, nil
}

// PreviewLimits diz o efeito de l antes de salvá-lo. Não muda nada.
func (s *Service) PreviewLimits(ctx context.Context, user User, l Limits) (LimitsEffect, error) {
	if err := Authorize(user, ManageLimits, OrgWide); err != nil {
		return LimitsEffect{}, err
	}
	if err := l.check(); err != nil {
		return LimitsEffect{}, err
	}
	next, err := s.policiesWith(ctx, l, FromOrganization)
	if err != nil {
		return LimitsEffect{}, err
	}
	current, err := s.Policies(ctx)
	if err != nil {
		return LimitsEffect{}, err
	}
	done, err := s.doneSandboxes(ctx)
	if err != nil {
		return LimitsEffect{}, err
	}
	list, err := s.store.ListSandboxes(ctx, Everything)
	if err != nil {
		return LimitsEffect{}, err
	}
	live := s.liveByID(ctx)
	now := s.now()
	var out LimitsEffect
	on := map[string]int{}
	for _, sb := range list {
		p := next(sb.TeamID)
		if sb.State.On() {
			on[sb.OwnerID]++
		}
		idle := p.IdleSuspend
		if done[sb.ID] {
			idle = p.DoneSuspend
		}
		if l, ok := live[sb.ID]; ok && sb.State == StateRunning && idle.Value != 0 && p.idle(sb, l, idle, now) {
			out.Suspended++
		}
		if d := p.deletionOf(sb, done[sb.ID]); !d.due.IsZero() && !now.Add(deletionNotice).Before(d.due) {
			switch {
			case d.hold == HoldUnsent || d.hold == HoldUnknown:
				out.Held++
			case d.silent:
				out.Silent++
			case d.hold == "":
				out.Deleted++
			}
		}
		if bp, err := s.blueprints.ByID(ctx, sb.Blueprint); err == nil && p.Resources(bp, sb.Size) != current(sb.TeamID).Resources(bp, sb.Size) {
			out.Resized++
		}
	}
	for _, n := range on {
		if l.RunningPerUser > 0 && n > l.RunningPerUser {
			out.OverRunning++
		}
	}
	return out, nil
}

// liveByID é o que o Relay vê agora; vazio se ele não responde.
func (s *Service) liveByID(ctx context.Context) map[string]LiveSandbox {
	live := map[string]LiveSandbox{}
	if s.live == nil {
		return live
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	list, err := s.live.List(ctx)
	if err != nil {
		s.log.WarnContext(ctx, "Relay indisponível ao listar sandboxes", "erro", err)
	}
	for _, l := range list {
		live[l.ID] = l
	}
	return live
}
