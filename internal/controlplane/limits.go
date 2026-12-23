package controlplane

import (
	"context"
	"fmt"
	"time"
)

// Limits são os tempos e limites que o administrador ajusta. Tempos em segundos.
type Limits struct {
	// IdleSuspend suspende a sandbox sem terminal aberto e sem atividade; 0 desliga.
	IdleSuspend int64 `json:"idleSuspend"`
	// DoneSuspend é o mesmo, para as sandboxes de tarefas concluídas: o agente
	// pode estar terminando de escrever o resumo.
	DoneSuspend int64 `json:"doneSuspend"`
	// DoneKeep é quanto essa sandbox, suspensa, espera alguém voltar a ela antes
	// de ser apagada; 0 nunca apaga.
	DoneKeep int64 `json:"doneKeep"`
	// KeepSuspended é quanto uma sandbox suspensa espera alguém voltar a ela
	// antes de ser apagada, com aviso ao dono; 0 nunca apaga.
	KeepSuspended int64 `json:"keepSuspended"`
	// KeepOnMax é por quanto tempo, no máximo, o dono manda manter uma sandbox
	// ligada sem uso; 0 proíbe.
	KeepOnMax int64 `json:"keepOnMax"`
	// SandboxesPerUser é quantas sandboxes cada pessoa pode ter, contando as
	// suspensas.
	SandboxesPerUser int `json:"sandboxesPerUser"`
	// RunningPerUser é quantas cada pessoa pode ter ligadas ao mesmo tempo; 0
	// não limita.
	RunningPerUser int `json:"runningPerUser"`
	// PinnedPerUser é quantas cada pessoa pode fixar, para que a limpeza das
	// suspensas não as apague; 0 proíbe.
	PinnedPerUser int `json:"pinnedPerUser"`
	// Sizes é o catálogo de tamanhos; vazio, cada blueprint diz o seu.
	Sizes []Size `json:"sizes"`
	// AgentTokenTTL é quanto vale cada token do agentd: é o máximo que um token
	// copiado da sandbox serve a outra pessoa. Ele se renova antes de vencer.
	AgentTokenTTL int64 `json:"agentTokenTTL"`
	// PrintKeep é por quanto tempo ficam guardados os prints do navegador das sandboxes.
	PrintKeep int64 `json:"printKeep"`
	// NotesPerHour contém conversas em laço, como as de outra automação com a
	// conta do dono. Vale por tarefa.
	NotesPerHour int `json:"notesPerHour"`
	// EventsPerHour contém uma ferramenta que dispara alertas sem parar. Vale por gatilho.
	EventsPerHour int `json:"eventsPerHour"`
}

const day = int64(24 * time.Hour / time.Second)

// limitRange é o que um dos valores aceita.
type limitRange struct {
	field, name     string
	value, min, max int64
	off             bool // 0 tem sentido próprio: nunca, sem limite ou proibido
}

func (r limitRange) ok() bool {
	return r.value == 0 && r.off || r.value >= r.min && r.value <= r.max
}

func (r limitRange) refusal() error {
	return fmt.Errorf("%w: %s está fora do intervalo aceito", ErrInvalidInput, r.name)
}

// ranges são os valores com o que cada um aceita.
func (l Limits) ranges() []limitRange {
	return []limitRange{
		{"idleSuspend", "a suspensão por inatividade", l.IdleSuspend, 5 * 60, 30 * day, true},
		{"doneSuspend", "a suspensão da tarefa concluída", l.DoneSuspend, 60, day, false},
		{"doneKeep", "a limpeza da tarefa concluída", l.DoneKeep, day, 365 * day, true},
		// Menos que o aviso não teria efeito: ele sempre dá deletionNotice.
		{"keepSuspended", "a limpeza das suspensas", l.KeepSuspended, deletionNoticeSeconds, 365 * day, true},
		{"keepOnMax", "o prazo de manter ligada", l.KeepOnMax, 3600, 7 * day, true},
		{"sandboxesPerUser", "o limite de sandboxes por pessoa", int64(l.SandboxesPerUser), 1, 50, false},
		{"runningPerUser", "o limite de sandboxes ligadas por pessoa", int64(l.RunningPerUser), 1, 50, true},
		{"pinnedPerUser", "o limite de sandboxes fixadas por pessoa", int64(l.PinnedPerUser), 1, 50, true},
		{"agentTokenTTL", "a validade do acesso das sandboxes", l.AgentTokenTTL, 60, day, false},
		{"printKeep", "o prazo dos prints", l.PrintKeep, 3600, 30 * day, false},
		{"notesPerHour", "o limite de comentários por hora", int64(l.NotesPerHour), 1, 500, false},
		{"eventsPerHour", "o limite de eventos por hora", int64(l.EventsPerHour), 1, 100, false},
	}
}

// check recusa valores que travariam a plataforma ou apagariam trabalho recente.
func (l Limits) check() error {
	for _, r := range l.ranges() {
		if !r.ok() {
			return r.refusal()
		}
	}
	return checkSizes(l.Sizes)
}

// DefaultLimits são os da instalação, sem os ajustes do administrador.
func (s *Service) DefaultLimits() Limits {
	return Limits{
		IdleSuspend: int64(s.cfg.IdleTimeout / time.Second), DoneSuspend: 5 * 60, DoneKeep: 7 * day,
		KeepOnMax: 8 * 3600, AgentTokenTTL: int64(s.cfg.AgentTokenTTL / time.Second), PinnedPerUser: 3, Sizes: []Size{}, PrintKeep: 7 * day,
		SandboxesPerUser: s.cfg.MaxPerUser, NotesPerHour: 30, EventsPerHour: 10,
	}
}

// Limits devolve os valores que estão valendo. Uma falha não vira o padrão: ele
// poderia apagar o que o administrador mandou manter.
func (s *Service) Limits(ctx context.Context) (Limits, error) {
	l, err := s.store.Limits(ctx)
	if err != nil {
		return Limits{}, err
	}
	if l == nil {
		return s.DefaultLimits(), nil
	}
	return s.complete(*l), nil
}

// complete preenche o que os valores guardados não têm, por serem de antes.
func (s *Service) complete(l Limits) Limits {
	if l.Sizes == nil {
		l.Sizes = []Size{}
	}
	if l.AgentTokenTTL == 0 {
		l.AgentTokenTTL = s.DefaultLimits().AgentTokenTTL
	}
	if l.PrintKeep == 0 {
		l.PrintKeep = s.DefaultLimits().PrintKeep
	}
	return l
}

// SetLimits muda os tempos e limites; nil volta aos da instalação.
func (s *Service) SetLimits(ctx context.Context, user User, l *Limits) error {
	if err := Authorize(user, ManageLimits, OrgWide); err != nil {
		return err
	}
	detail := "padrão da instalação"
	if l != nil {
		if err := l.check(); err != nil {
			return err
		}
		detail = fmt.Sprintf("%+v", *l)
	}
	next, origin := s.DefaultLimits(), FromInstallation
	if l != nil {
		next, origin = *l, FromOrganization
	}
	policies, err := s.policiesWith(ctx, next, origin)
	if err != nil {
		return err
	}
	if err := s.followAll(ctx, policies); err != nil {
		return err
	}
	if err := s.store.SetLimits(ctx, l); err != nil {
		return err
	}
	s.Audit(ctx, user, "limits.update", "", detail)
	return nil
}
