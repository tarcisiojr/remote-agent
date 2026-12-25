package controlplane

import (
	"context"
	"time"
)

// Este arquivo diz à pessoa por que e quando a plataforma vai suspender ou
// apagar cada sandbox. As contas são as mesmas de quem suspende e apaga.

// O que segura uma sandbox ligada.
const (
	AwakeTerminal = "terminal" // alguém está com o terminal aberto
	AwakeEditor   = "editor"   // o dono está com a sandbox aberta no editor
	AwakeBusy     = "busy"     // o agente roda um comando
	AwakeKept     = "kept"     // o dono mandou manter
	AwakeUnseen   = "unseen"   // desconectada: na dúvida, fica ligada
)

// Lifecycle é o próximo passo automático de uma sandbox. Vazio: nenhum.
type Lifecycle struct {
	// SuspendAt é quando ela será suspensa se nada acontecer.
	SuspendAt *time.Time `json:"suspendAt,omitempty"`
	// Awake diz o que a segura ligada: terminal, editor, busy, kept ou unseen.
	Awake string `json:"awake,omitempty"`
	// DeleteAt é quando ela será apagada se ninguém voltar.
	DeleteAt *time.Time `json:"deleteAt,omitempty"`
	// DeleteNoticed diz que o dono já foi avisado, e a data não muda mais para
	// antes.
	DeleteNoticed bool `json:"deleteNoticed,omitempty"`
	// Hold diz por que ela não será apagada: pinned, unsent ou unknown.
	Hold string `json:"hold,omitempty"`
	// Done diz que valem os prazos das tarefas concluídas.
	Done bool `json:"done,omitempty"`
	// Origin é de quem é o prazo: installation, organization ou team.
	Origin PolicyOrigin `json:"origin,omitempty"`
}

// lifecycleOf calcula o próximo passo da sandbox.
func (p Policy) lifecycleOf(sb Sandbox, live LiveSandbox, connected, done bool, now time.Time) Lifecycle {
	if sb.State == StateSuspended {
		d := p.deletionOf(sb, done)
		out := Lifecycle{Hold: d.hold, Done: d.done, Origin: d.origin}
		if d.due.IsZero() && d.hold == "" {
			return Lifecycle{}
		}
		if d.hold == "" {
			at := d.date(sb.Retention, now)
			out.DeleteAt, out.DeleteNoticed = &at, sb.DeleteAt != nil
		}
		return out
	}
	idle := p.IdleSuspend
	if done {
		idle = p.DoneSuspend
	}
	if sb.State != StateRunning || idle.Value == 0 {
		return Lifecycle{}
	}
	out := Lifecycle{Done: done, Origin: idle.Origin}
	if !connected {
		out.Awake = AwakeUnseen
		return out
	}
	last, awake := p.lastUse(sb, live, now)
	if out.Awake = awake; awake != "" {
		return out
	}
	at := last.Add(time.Duration(idle.Value) * time.Second)
	if until := p.keptUntil(sb); until.After(at) {
		at = until
		if until.After(now) {
			out.Awake = AwakeKept
		}
	}
	out.SuspendAt = &at
	return out
}

// keptUntil é até quando o dono mandou manter a sandbox ligada, se isso ainda é
// permitido. Reduzir o prazo máximo encurta o que já foi pedido.
func (p Policy) keptUntil(sb Sandbox) time.Time {
	if sb.KeepOnUntil == nil || p.KeepOnMax.Value == 0 {
		return time.Time{}
	}
	if sb.KeepOnSince != nil {
		if limit := sb.KeepOnSince.Add(time.Duration(p.KeepOnMax.Value) * time.Second); limit.Before(*sb.KeepOnUntil) {
			return limit
		}
	}
	return *sb.KeepOnUntil
}

// lastUse é quando algo aconteceu pela última vez na sandbox e, se ela está em
// uso agora, por quê. UpdatedAt cobre a que acabou de ser criada ou retomada e
// ainda não tem sessões. O editor que fechou há pouco conta: a rede da pessoa pode ter caído.
func (p Policy) lastUse(sb Sandbox, live LiveSandbox, now time.Time) (last time.Time, awake string) {
	last = sb.UpdatedAt
	if live.Editors > 0 {
		return last, AwakeEditor
	}
	// Com a regra desligada ninguém estava no editor, e o Relay que reinicia não adia nada.
	if seen := live.EditorSeenAt; p.Sandbox.Editor.Value && seen != nil && seen.After(last) {
		last = *seen
	}
	web := live.WebEditor
	if web.Open && now.Sub(web.SeenAt) <= webEditorInUse {
		return last, AwakeEditor
	}
	// Com a regra desligada, a plataforma que reinicia não adia nada.
	if web.SeenAt.After(last) && (!web.Guessed || p.Sandbox.WebEditor.Value) {
		last = web.SeenAt
	}
	for _, session := range live.Sessions {
		switch {
		case session.Attached > 0:
			return last, AwakeTerminal
		case session.Busy:
			awake = AwakeBusy
		}
		if session.LastActivity.After(last) {
			last = session.LastActivity
		}
	}
	return last, awake
}

// lifecycles devolve a função que calcula o próximo passo de cada sandbox. Sem
// a política, nada é prometido.
func (s *Service) lifecycles(ctx context.Context) func(sb Sandbox, live LiveSandbox, connected bool) Lifecycle {
	policies, err := s.Policies(ctx)
	var done map[string]bool
	if err == nil {
		done, err = s.doneSandboxes(ctx)
	}
	if err != nil {
		s.log.WarnContext(ctx, "não foi possível calcular o ciclo de vida das sandboxes", "erro", err)
		return func(Sandbox, LiveSandbox, bool) Lifecycle { return Lifecycle{} }
	}
	now := s.now()
	return func(sb Sandbox, live LiveSandbox, connected bool) Lifecycle {
		return policies(sb.TeamID).lifecycleOf(sb, live, connected, done[sb.ID], now)
	}
}
