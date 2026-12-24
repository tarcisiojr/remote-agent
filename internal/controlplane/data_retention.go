package controlplane

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// DataRetention é por quantos dias cada registro fica guardado; 0 guarda sempre.
// Conversas e anexos não estão aqui: eles vivem na sandbox e somem com ela, no
// prazo de Limits. O das gravações é uma regra de segurança, em RecordingRules.
type DataRetention struct {
	// AuditDays é o da auditoria e dos pedidos de rede respondidos. Abaixo do mínimo da instalação, vale o mínimo.
	AuditDays int `json:"auditDays"`
	// TaskDays é o das tarefas e das revisões que terminaram e já não têm sandbox.
	TaskDays int `json:"taskDays"`
	// UsageDays é o dos registros de execução: quando cada sandbox ficou ligada, e
	// as sessões e tarefas que abriram.
	UsageDays int `json:"usageDays"`
	// Revision muda a cada gravação: quem salva diz a que leu, e não desfaz a de
	// outra pessoa sem ver.
	Revision int64 `json:"revision"`
}

const (
	// DefaultAuditMinDays é o mínimo da auditoria, se a instalação não diz outro.
	DefaultAuditMinDays = 180
	// MaxRetentionDays é o maior prazo; para mais que isso, 0 guarda sempre.
	MaxRetentionDays = 3650
	// usageKeepDays é o padrão do uso: dá para comparar um mês com o mesmo mês do ano
	// anterior.
	usageKeepDays = 400
	// minTaskDays e minUsageDays evitam apagar o que a tela ainda mostra.
	minTaskDays  = 7
	minUsageDays = UsageMaxDays + 1

	// purgeBatch é quantos registros saem por transação, e purgeRounds, quantas
	// transações de cada tipo cabem numa rodada: a limpeza de anos de registros não
	// ocupa o banco de uma vez.
	purgeBatch  = 5000
	purgeRounds = 20
)

// ExpiredKind é um tipo de registro com prazo.
type ExpiredKind string

// Tipos de registro com prazo.
const (
	ExpiredAudit ExpiredKind = "audit"
	ExpiredTasks ExpiredKind = "tasks"
	ExpiredUsage ExpiredKind = "usage"
)

// ExpiredKinds são todos os tipos, na ordem em que são limpos.
var ExpiredKinds = []ExpiredKind{ExpiredUsage, ExpiredTasks, ExpiredAudit}

func (r DataRetention) days(kind ExpiredKind) int {
	switch kind {
	case ExpiredAudit:
		return r.AuditDays
	case ExpiredTasks:
		return r.TaskDays
	}
	return r.UsageDays
}

// before é o instante a partir do qual o registro fica; zero guarda todos. Ele só
// muda à meia-noite (UTC): a limpeza trabalha uma vez por dia, e não a cada rodada.
func (r DataRetention) before(kind ExpiredKind, now time.Time) time.Time {
	days := r.days(kind)
	if days == 0 {
		return time.Time{}
	}
	return now.UTC().Truncate(24*time.Hour).AddDate(0, 0, -days)
}

// shortens diz se algum registro passa a ficar menos tempo do que antes.
func (r DataRetention) shortens(old DataRetention) bool {
	for _, kind := range ExpiredKinds {
		if now := r.days(kind); now != 0 && (old.days(kind) == 0 || now < old.days(kind)) {
			return true
		}
	}
	return false
}

// RetentionStore guarda os prazos e apaga o que venceu.
type RetentionStore interface {
	// DataRetention devolve nil enquanto ninguém mudou os prazos.
	DataRetention(ctx context.Context) (*DataRetention, error)
	// SetDataRetention grava os prazos e o registro da mudança, juntos. Devolve
	// ErrConflict se r.Revision não é a que está valendo; 0 é a de antes da primeira
	// mudança.
	SetDataRetention(ctx context.Context, r DataRetention, change AuditEntry) error
	// CountExpired conta os registros de antes de before, por tipo; sem o tipo, 0.
	CountExpired(ctx context.Context, before map[ExpiredKind]time.Time) (map[ExpiredKind]int, error)
	// PurgeExpired apaga até limit registros de um tipo, dos mais antigos, e grava
	// note com quantos foram: ou os dois valem, ou nenhum. Devolve ErrConflict, sem
	// apagar, se os prazos não são mais os da revisão.
	PurgeExpired(ctx context.Context, kind ExpiredKind, before time.Time, limit int, revision int64, note func(n int) AuditEntry) (int, error)
}

func (s *Service) defaultRetention() DataRetention { return DataRetention{UsageDays: usageKeepDays} }

// retention são os prazos que valem. Uma falha não vira o padrão, que poderia
// apagar o que mandaram guardar.
func (s *Service) retention(ctx context.Context) (DataRetention, error) {
	r, err := s.store.DataRetention(ctx)
	if err != nil {
		return DataRetention{}, err
	}
	if r == nil {
		return s.defaultRetention(), nil
	}
	// O mínimo pode ter subido depois de os prazos serem salvos.
	if r.AuditDays != 0 {
		r.AuditDays = max(r.AuditDays, s.cfg.AuditMinDays)
	}
	return *r, nil
}

// checkRetention recusa o prazo curto demais. O da auditoria não se contorna pela
// tela: quem quer apagar o próprio rastro também administra.
func (s *Service) checkRetention(r DataRetention) error {
	for _, d := range []struct {
		name           string
		days, min, max int
	}{
		{"a auditoria", r.AuditDays, s.cfg.AuditMinDays, max(MaxRetentionDays, s.cfg.AuditMinDays)},
		{"as tarefas", r.TaskDays, minTaskDays, MaxRetentionDays},
		{"os registros de execução", r.UsageDays, minUsageDays, MaxRetentionDays},
	} {
		if d.days != 0 && (d.days < d.min || d.days > d.max) {
			return fmt.Errorf("%w: guarde %s de %d a %d dias, ou 0 para sempre", ErrInvalidInput, d.name, d.min, d.max)
		}
	}
	return nil
}

// RetentionView são os prazos para quem os define.
type RetentionView struct {
	Retention DataRetention `json:"retention"`
	Defaults  DataRetention `json:"defaults"`
	// AuditMinDays, TaskMinDays e UsageMinDays são os menores prazos aceitos.
	AuditMinDays int `json:"auditMinDays"`
	TaskMinDays  int `json:"taskMinDays"`
	UsageMinDays int `json:"usageMinDays"`
	MaxDays      int `json:"maxDays"`
}

// Retention mostra os prazos.
func (s *Service) Retention(ctx context.Context, user User) (RetentionView, error) {
	if err := Authorize(user, ManageRetention, OrgWide); err != nil {
		return RetentionView{}, err
	}
	r, err := s.retention(ctx)
	return RetentionView{
		Retention: r, Defaults: s.defaultRetention(), AuditMinDays: s.cfg.AuditMinDays, TaskMinDays: minTaskDays, UsageMinDays: minUsageDays,
		MaxDays: max(MaxRetentionDays, s.cfg.AuditMinDays),
	}, err
}

// RetentionEffect é quantos registros sairiam na próxima limpeza.
type RetentionEffect struct {
	Audit int `json:"audit"`
	Tasks int `json:"tasks"`
	Usage int `json:"usage"`
	// Shortens diz que algum prazo diminui: salvar exige confirmar.
	Shortens bool `json:"shortens"`
}

// PreviewRetention diz o que r apagaria. Não muda nada.
func (s *Service) PreviewRetention(ctx context.Context, user User, r DataRetention) (RetentionEffect, error) {
	if err := Authorize(user, ManageRetention, OrgWide); err != nil {
		return RetentionEffect{}, err
	}
	if err := s.checkRetention(r); err != nil {
		return RetentionEffect{}, err
	}
	old, err := s.retention(ctx)
	if err != nil {
		return RetentionEffect{}, err
	}
	before := map[ExpiredKind]time.Time{}
	for _, kind := range ExpiredKinds {
		if at := r.before(kind, s.now()); !at.IsZero() {
			before[kind] = at
		}
	}
	n, err := s.store.CountExpired(ctx, before)
	return RetentionEffect{Audit: n[ExpiredAudit], Tasks: n[ExpiredTasks], Usage: n[ExpiredUsage], Shortens: r.shortens(old)}, err
}

// SetRetention muda os prazos. Diminuir um deles apaga registros sem volta, e só
// vale com confirmed.
func (s *Service) SetRetention(ctx context.Context, user User, r DataRetention, confirmed bool) error {
	if err := Authorize(user, ManageRetention, OrgWide); err != nil {
		return err
	}
	if err := s.checkRetention(r); err != nil {
		return err
	}
	old, err := s.retention(ctx)
	if err != nil {
		return err
	}
	if old.Revision != r.Revision {
		return errRetentionChanged
	}
	if r.shortens(old) && !confirmed {
		return fmt.Errorf("%w: um prazo menor apaga registros sem volta; veja a prévia e envie confirm", ErrInvalidInput)
	}
	err = s.store.SetDataRetention(ctx, r, NewAudit(user, "retention.update", "", describeRetention(old)+" → "+describeRetention(r)))
	if errors.Is(err, ErrConflict) {
		return errRetentionChanged
	}
	return err
}

var errRetentionChanged = fmt.Errorf("%w: outra pessoa mudou os prazos; confira os de agora e salve de novo", ErrConflict)

func describeRetention(r DataRetention) string {
	return fmt.Sprintf("auditoria=%s tarefas=%s execução=%s", daysText(r.AuditDays), daysText(r.TaskDays), daysText(r.UsageDays))
}

func daysText(days int) string {
	if days == 0 {
		return "sempre"
	}
	return fmt.Sprintf("%dd", days)
}

var expiredNames = map[ExpiredKind]string{ExpiredAudit: "auditoria", ExpiredTasks: "tarefas e revisões", ExpiredUsage: "execução"}

// WatchRetention apaga a cada interval o que passou do prazo, até ctx terminar.
func (s *Service) WatchRetention(ctx context.Context, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		s.routineDone(ctx, RoutineRetention, "limpeza dos registros antigos falhou", s.PurgeExpired(ctx))
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// PurgeExpired faz uma rodada da limpeza. A falha de um tipo não segura os outros.
func (s *Service) PurgeExpired(ctx context.Context) error {
	r, err := s.retention(ctx)
	if err != nil {
		return err
	}
	var errs []error
	for _, kind := range ExpiredKinds {
		before := r.before(kind, s.now())
		if before.IsZero() {
			continue
		}
		note := func(n int) AuditEntry {
			return NewAudit(Platform, "retention.purge", "", fmt.Sprintf("%s: %d registros de antes de %s", expiredNames[kind], n, before.Format(time.DateOnly)))
		}
		for range purgeRounds {
			n, err := s.store.PurgeExpired(ctx, kind, before, purgeBatch, r.Revision, note)
			if errors.Is(err, ErrConflict) {
				return errors.Join(errs...) // os prazos mudaram: a próxima rodada usa os novos
			}
			if err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", expiredNames[kind], err))
			}
			if err != nil || n == 0 {
				break
			}
		}
	}
	return errors.Join(errs...)
}
