package memstore

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"strings"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/ids"
)

// delivery é a entrega com o prazo de quem a pegou.
type delivery struct {
	cp.Delivery
	lease time.Time
}

// lastTeam é o time que algo apagado tinha.
type lastTeam struct {
	id string
	at time.Time
}

// WebhookPolicy devolve as regras dos webhooks.
func (s *Store) WebhookPolicy(context.Context) (cp.WebhookPolicy, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return cp.WebhookPolicy{Enabled: s.webhookPolicy.Enabled, Hosts: append([]string{}, s.webhookPolicy.Hosts...)}, nil
}

// SetWebhookPolicy troca as regras; ao desligar, descarta a fila.
func (s *Store) SetWebhookPolicy(_ context.Context, p cp.WebhookPolicy, e cp.AuditEntry) (cp.WebhookChange, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.changeWebhooks(e, func() {
		s.webhookPolicy = cp.WebhookPolicy{Enabled: p.Enabled, Hosts: slices.Clone(p.Hosts)}
		if !p.Enabled {
			s.discardQueue("")
		}
	}), nil
}

// discardQueue tira da fila o que espera, de um webhook ou de todos (vazio), menos a
// auditoria.
func (s *Store) discardQueue(webhookID string) {
	for i := range s.deliveries {
		d := &s.deliveries[i]
		if d.Status == cp.DeliveryPending && (webhookID == "" || d.WebhookID == webhookID) && !d.KeepsAudit() && !d.Parting() {
			d.discard()
		}
	}
}

func (s *Store) auditCopies() cp.AuditCopies {
	out := cp.AuditCopies{Policy: s.webhookPolicy, Webhooks: map[string]cp.Webhook{}}
	for id := range s.webhooks {
		if w, _ := s.webhook(id); !w.Removed {
			out.Webhooks[id] = w
		}
	}
	return out
}

// changeWebhooks faz a mudança e o registro dela, como no Postgres.
func (s *Store) changeWebhooks(e cp.AuditEntry, change func()) cp.WebhookChange {
	before := s.auditCopies()
	s.appendAudit(e)
	change()
	now := time.Now().UTC()
	stopped, moved, back := before.Compare(s.auditCopies())
	for _, w := range stopped {
		for i := range s.deliveries {
			if d := &s.deliveries[i]; d.WebhookID == w.ID && d.KeepsAudit() && !d.Parting() {
				d.LastURL, d.LastHost = w.URL, w.Host
			}
		}
		s.setAuditGap(w.ID, w.AuditGap.Open(now))
	}
	for _, w := range moved {
		for _, d := range slices.Clone(s.deliveries) {
			if d.WebhookID == w.ID && d.KeepsAudit() && !d.Parting() {
				s.deliveries = append(s.deliveries, delivery{Delivery: cp.Delivery{
					ID: ids.New("whd-"), WebhookID: w.ID, EventID: d.EventID, Type: d.Type, Status: cp.DeliveryPending, Manual: true, Body: d.Body,
					CreatedAt: d.CreatedAt, NextAttemptAt: now, OwnerID: d.OwnerID, LastURL: w.URL, LastHost: w.Host,
				}})
			}
		}
	}
	for _, w := range back {
		if w.AuditGap.Since.IsZero() || !w.AuditGap.Until.IsZero() {
			continue
		}
		s.appendAudit(cp.ResumeEntry(w, now))
		w.AuditGap.Until = now
		s.setAuditGap(w.ID, w.AuditGap)
	}
	return cp.WebhookChange{Left: append(stopped, moved...)}
}

func (s *Store) setAuditGap(id string, g cp.AuditGap) {
	if w, ok := s.webhooks[id]; ok {
		w.AuditGap = g
		s.webhooks[id] = w
	}
}

func (d *delivery) discard() {
	d.Status, d.NextAttemptAt, d.lease = cp.DeliveryDiscarded, time.Time{}, time.Time{}
	if d.LastAttemptAt.IsZero() {
		d.Body = ""
	}
}

// CreateWebhook guarda o webhook.
func (s *Store) CreateWebhook(_ context.Context, w cp.Webhook, limit int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	mine := 0
	for _, o := range s.webhooks {
		if o.OwnerID == w.OwnerID && !o.Removed {
			mine++
		}
	}
	if mine >= limit {
		return cp.ErrConflict
	}
	s.webhooks[w.ID] = w
	return nil
}

func (s *Store) webhook(id string) (cp.Webhook, bool) {
	w, ok := s.webhooks[id]
	w.Owner, w.Events = s.users[w.OwnerID].Name, slices.Clone(w.Events)
	if _, team := s.teams[w.TeamID]; !team {
		w.TeamID = "" // o time foi apagado
	}
	return w, ok
}

// GetWebhook devolve um webhook.
func (s *Store) GetWebhook(_ context.Context, id string) (cp.Webhook, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	w, ok := s.webhook(id)
	if !ok || w.Removed {
		return cp.Webhook{}, cp.ErrNotFound
	}
	return w, nil
}

// ListWebhooks traz os mais novos primeiro.
func (s *Store) ListWebhooks(_ context.Context, reach cp.Reach) ([]cp.Webhook, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []cp.Webhook{}
	for id := range s.webhooks {
		if w, _ := s.webhook(id); !w.Removed && reach.Includes(w.Resource()) {
			out = append(out, w)
		}
	}
	slices.SortFunc(out, func(a, b cp.Webhook) int {
		return cmp.Or(b.CreatedAt.Compare(a.CreatedAt), strings.Compare(b.ID, a.ID))
	})
	return out, nil
}

// UpdateWebhook grava o que a pessoa edita.
func (s *Store) UpdateWebhook(_ context.Context, w cp.Webhook, e cp.AuditEntry) (cp.WebhookChange, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if old, ok := s.webhooks[w.ID]; !ok || old.Removed {
		return cp.WebhookChange{}, cp.ErrNotFound
	}
	return s.changeWebhooks(e, func() {
		old := s.webhooks[w.ID]
		if old.State != cp.WebhookActive {
			old.FailingSince = time.Time{}
		}
		old.Name, old.URL, old.Host, old.Events, old.State = w.Name, w.URL, w.Host, slices.Clone(w.Events), w.State
		s.webhooks[w.ID] = old
		if w.State != cp.WebhookActive {
			s.discardQueue(w.ID)
		}
	}), nil
}

// DeleteWebhook apaga o webhook, a fila e o histórico dele, ou o esconde até a auditoria
// na fila sair.
func (s *Store) DeleteWebhook(_ context.Context, id string, e cp.AuditEntry) (cp.WebhookChange, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if w, ok := s.webhooks[id]; !ok || w.Removed {
		return cp.WebhookChange{}, cp.ErrNotFound
	}
	draining := false
	out := s.changeWebhooks(e, func() {
		s.deliveries = slices.DeleteFunc(s.deliveries, func(d delivery) bool { return d.WebhookID == id && !d.KeepsAudit() && !d.Parting() })
		w := s.webhooks[id]
		w.Removed, w.State = true, cp.WebhookPaused
		s.webhooks[id] = w
		draining = len(s.endRemoved()) == 0
	})
	out.Draining = draining
	return out, nil
}

// endRemoved apaga os webhooks removidos que não têm mais o que entregar.
func (s *Store) endRemoved() []string {
	ended := []string{}
	for id, w := range s.webhooks {
		if !w.Removed || slices.ContainsFunc(s.deliveries, func(d delivery) bool { return d.WebhookID == id && d.Status == cp.DeliveryPending }) {
			continue
		}
		delete(s.webhooks, id)
		s.deliveries = slices.DeleteFunc(s.deliveries, func(d delivery) bool { return d.WebhookID == id })
		ended = append(ended, id)
	}
	return ended
}

// EmitEvents põe na fila os eventos dos fatos.
func (s *Store) EmitEvents(_ context.Context, facts ...cp.Fact) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.emit(facts)
	return nil
}

// emit grava os eventos junto da mudança que os causou.
func (s *Store) emit(facts []cp.Fact) {
	if !s.webhookPolicy.Enabled {
		return
	}
	for _, f := range facts {
		if f.IsTask() {
			t := s.triggers[f.Task.TriggerID]
			f.Source, f.TeamID = t.Provider, t.TeamID
		}
		var team *cp.EventTeam
		if f.TeamID != "" {
			team = &cp.EventTeam{ID: f.TeamID, Name: s.teams[f.TeamID].Name}
		}
		body := f.Body(s.PublicURL, cp.EventPerson{ID: f.OwnerID, Name: s.users[f.OwnerID].Name}, team)
		for id := range s.webhooks {
			w, _ := s.webhook(id)
			again := slices.ContainsFunc(s.deliveries, func(d delivery) bool { return d.WebhookID == id && d.EventID == body.ID })
			if again || !w.Wants(f) || f.Audit != nil && !s.webhookPolicy.Allows(w.Host) {
				continue
			}
			now := time.Now().UTC()
			s.deliveries = append(s.deliveries, delivery{Delivery: cp.Delivery{
				ID: ids.New("whd-"), WebhookID: id, EventID: body.ID, Type: f.Type, Status: cp.DeliveryPending, Body: string(body.For(w.Scope)),
				CreatedAt: now, NextAttemptAt: now, OwnerID: f.OwnerID, TeamID: f.TeamID, SandboxID: f.SandboxID(), TriggerID: f.TriggerID(),
			}})
		}
	}
}

// AddDelivery põe na fila um ping ou um reenvio.
func (s *Store) AddDelivery(_ context.Context, d cp.Delivery, limit int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.webhooks[d.WebhookID]; !ok {
		return cp.ErrNotFound
	}
	waiting := 0
	for _, o := range s.deliveries {
		if o.WebhookID == d.WebhookID && o.Manual && !o.Parting() && o.Status == cp.DeliveryPending {
			waiting++
		}
	}
	if waiting >= limit {
		return cp.ErrConflict
	}
	d.Manual, d.Status, d.NextAttemptAt = true, cp.DeliveryPending, d.CreatedAt
	s.deliveries = append(s.deliveries, delivery{Delivery: d})
	return nil
}

// GetDelivery devolve uma entrega do webhook.
func (s *Store) GetDelivery(_ context.Context, webhookID, id string) (cp.Delivery, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, d := range s.deliveries {
		if d.ID == id && d.WebhookID == webhookID {
			return d.Delivery, nil
		}
	}
	return cp.Delivery{}, cp.ErrNotFound
}

// PageDeliveries traz um trecho do histórico do webhook.
func (s *Store) PageDeliveries(_ context.Context, webhookID string, q cp.PageQuery) ([]cp.Delivery, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	mine := []cp.Delivery{}
	for _, d := range s.deliveries {
		if d.WebhookID == webhookID {
			mine = append(mine, d.Delivery)
		}
	}
	return page(mine, q, func(d cp.Delivery, name string) any {
		return map[string]any{"status": string(d.Status), "type": string(d.Type), "eventId": d.EventID, "createdAt": d.CreatedAt}[name]
	}, func(d cp.Delivery) cp.Position { return cp.Position{At: d.CreatedAt, ID: d.ID} }, strings.Compare), nil
}

// ClaimDeliveries pega as entregas vencidas, dentro das cotas e em rodízio entre
// os donos.
func (s *Store) ClaimDeliveries(_ context.Context, now time.Time, lease time.Duration, limits cp.DeliveryLimits) ([]cp.ClaimedDelivery, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	hosts, owners := map[string]int{}, map[string]int{}
	due := []*delivery{}
	for i := range s.deliveries {
		d := &s.deliveries[i]
		w := s.webhooks[d.WebhookID]
		switch {
		case d.Status != cp.DeliveryPending:
		case d.lease.After(now):
			hosts[w.Host]++
			owners[w.OwnerID]++
		case (w.State == cp.WebhookActive || d.Parting() || d.KeepsAudit() && (w.State == cp.WebhookPaused || d.CreatedAt.Before(now.Add(-cp.AuditPatience)))) && !d.NextAttemptAt.After(now):
			due = append(due, d)
		}
	}
	out := []cp.ClaimedDelivery{}
	for len(out) < limits.Total {
		due = slices.DeleteFunc(due, func(d *delivery) bool {
			w := s.webhooks[d.WebhookID]
			return d.lease.After(now) || hosts[w.Host] >= limits.PerHost || owners[w.OwnerID] >= limits.PerOwner
		})
		if len(due) == 0 {
			break
		}
		d := slices.MinFunc(due, func(a, b *delivery) int {
			return cmp.Or(owners[s.webhooks[a.WebhookID].OwnerID]-owners[s.webhooks[b.WebhookID].OwnerID],
				a.NextAttemptAt.Compare(b.NextAttemptAt), strings.Compare(a.ID, b.ID))
		})
		w, _ := s.webhook(d.WebhookID)
		hosts[w.Host]++
		owners[w.OwnerID]++
		d.lease = now.Add(lease)
		d.Attempts++
		out = append(out, cp.ClaimedDelivery{Delivery: d.Delivery, Webhook: w})
	}
	return out, nil
}

// FinishDelivery grava o fim de uma tentativa.
func (s *Store) FinishDelivery(_ context.Context, done cp.Delivery, r cp.DeliveryResult) (end cp.DeliveryEnd, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.IndexFunc(s.deliveries, func(d delivery) bool {
		return d.ID == done.ID && d.Attempts == done.Attempts && d.Status == cp.DeliveryPending
	})
	if i < 0 {
		return end, nil
	}
	d := &s.deliveries[i]
	d.StatusCode, d.DurationMs, d.Error = r.StatusCode, int(r.Duration.Milliseconds()), r.Error
	if r.Status == cp.DeliveryDiscarded {
		d.discard()
	} else {
		d.Status, d.LastAttemptAt, d.NextAttemptAt, d.lease = r.Status, r.At, r.NextAttemptAt, time.Time{}
	}
	w := s.webhooks[d.WebhookID]
	switch {
	case r.Status == cp.DeliveryDelivered && !d.Parting():
		w.FailingSince, w.LastDeliveredAt = time.Time{}, r.At
	case r.Blames && w.FailingSince.IsZero():
		w.FailingSince = r.At
	}
	end.Stopped = r.StopAs != "" && w.State == cp.WebhookActive
	var notes []cp.AuditEntry
	w.AuditGap, notes, end.Told = r.Aftermath(w, d.Delivery, end.Stopped, time.Now().UTC())
	for _, e := range notes {
		s.appendAudit(e)
	}
	if end.Stopped {
		w.State = r.StopAs
	}
	s.webhooks[w.ID] = w
	if end.Stopped {
		s.discardQueue(w.ID)
	}
	return end, nil
}

// PurgeDeliveries apaga o que ficou velho e os webhooks apagados que já entregaram tudo.
func (s *Store) PurgeDeliveries(_ context.Context, before time.Time) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.deliveries = slices.DeleteFunc(s.deliveries, func(d delivery) bool { return d.CreatedAt.Before(before) && !d.KeepsAudit() })
	maps.DeleteFunc(s.lastTeams, func(_ string, t lastTeam) bool { return t.at.Before(before) })
	return s.endRemoved(), nil
}

// keepTeam guarda o time do que está sendo apagado, se há webhooks para usá-lo.
func (s *Store) keepTeam(id, teamID string) {
	if s.webhookPolicy.Enabled {
		s.lastTeams[id] = lastTeam{teamID, time.Now()}
	}
}

// LastTeam devolve o time que o recurso apagado tinha.
func (s *Store) LastTeam(_ context.Context, id string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.lastTeams[id]
	if !ok {
		return "", cp.ErrNotFound
	}
	return t.id, nil
}
