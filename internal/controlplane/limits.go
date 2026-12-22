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
	// SandboxesPerUser é quantas sandboxes cada pessoa pode ter.
	SandboxesPerUser int `json:"sandboxesPerUser"`
	// NotesPerHour contém conversas em laço, como as de outra automação com a
	// conta do dono. Vale por tarefa.
	NotesPerHour int `json:"notesPerHour"`
	// EventsPerHour contém uma ferramenta que dispara alertas sem parar. Vale por gatilho.
	EventsPerHour int `json:"eventsPerHour"`
}

const day = int64(24 * time.Hour / time.Second)

// check recusa valores que travariam a plataforma ou apagariam trabalho recente.
func (l Limits) check() error {
	for _, c := range []struct {
		name            string
		value, min, max int64
		off             bool // 0 desliga
	}{
		{"a suspensão por inatividade", l.IdleSuspend, 5 * 60, 30 * day, true},
		{"a suspensão da tarefa concluída", l.DoneSuspend, 60, day, false},
		{"a limpeza da tarefa concluída", l.DoneKeep, day, 365 * day, true},
		{"o limite de sandboxes por pessoa", int64(l.SandboxesPerUser), 1, 50, false},
		{"o limite de comentários por hora", int64(l.NotesPerHour), 1, 500, false},
		{"o limite de eventos por hora", int64(l.EventsPerHour), 1, 100, false},
	} {
		if (c.value != 0 || !c.off) && (c.value < c.min || c.value > c.max) {
			return fmt.Errorf("%w: %s está fora do intervalo aceito", ErrInvalidInput, c.name)
		}
	}
	return nil
}

// PageAudit devolve um trecho da auditoria. Quem chama confere se é administrador.
func (s *Service) PageAudit(ctx context.Context, q PageQuery) ([]AuditEntry, error) {
	return s.store.PageAudit(ctx, q)
}

// DefaultLimits são os da instalação, sem os ajustes do administrador.
func (s *Service) DefaultLimits() Limits {
	return Limits{
		IdleSuspend: int64(s.cfg.IdleTimeout / time.Second), DoneSuspend: 5 * 60, DoneKeep: 7 * day,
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
	return *l, nil
}

// SetLimits muda os tempos e limites; nil volta aos da instalação.
func (s *Service) SetLimits(ctx context.Context, user User, l *Limits) error {
	if err := Authorize(user, ManageLimits, Organization); err != nil {
		return err
	}
	detail := "padrão da instalação"
	if l != nil {
		if err := l.check(); err != nil {
			return err
		}
		detail = fmt.Sprintf("%+v", *l)
	}
	if err := s.store.SetLimits(ctx, l); err != nil {
		return err
	}
	s.Audit(ctx, user, "limits.update", "", detail)
	return nil
}
