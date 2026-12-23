package pgstore

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/ids"
)

// WebhookPolicy devolve as regras dos webhooks.
func (s *Store) WebhookPolicy(ctx context.Context) (cp.WebhookPolicy, error) {
	p := cp.WebhookPolicy{Hosts: []string{}}
	err := s.pool.QueryRow(ctx, "SELECT enabled, hosts FROM webhook_policy").Scan(&p.Enabled, &p.Hosts)
	if errors.Is(err, pgx.ErrNoRows) {
		return p, nil
	}
	return p, mapErr(err)
}

// SetWebhookPolicy troca as regras; ao desligar, descarta a fila.
func (s *Store) SetWebhookPolicy(ctx context.Context, p cp.WebhookPolicy, e cp.AuditEntry) (cp.WebhookChange, error) {
	return s.changeWebhooks(ctx, e, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO webhook_policy (enabled, hosts) VALUES ($1, COALESCE($2::text[], '{}'))
			ON CONFLICT (id) DO UPDATE SET enabled = $1, hosts = COALESCE($2::text[], '{}')`, p.Enabled, p.Hosts); err != nil {
			return err
		}
		if p.Enabled {
			return nil
		}
		return discardQueue(ctx, tx, "")
	})
}

// keptAudit são os registros da auditoria à espera: como em Delivery.KeepsAudit.
const keptAudit = "(type = 'audit.recorded' AND NOT manual AND status = 'pending')"

// discardQueue tira da fila o que espera, de um webhook ou de todos (vazio). O
// que nunca saiu perde o corpo. A auditoria fica: ela só sai entregue ou contada como
// perda. A cópia dela para um endereço antigo também.
func discardQueue(ctx context.Context, tx pgx.Tx, webhookID string) error {
	_, err := tx.Exec(ctx, `UPDATE webhook_deliveries SET status = 'discarded', lease_until = NULL,
		body = CASE WHEN last_attempt_at IS NULL THEN '' ELSE body END
		WHERE status = 'pending' AND $1 IN ('', webhook_id) AND last_url = '' AND NOT `+keptAudit, webhookID)
	return err
}

// auditCopies lê os webhooks da organização e as regras, e os trava até a transação
// acabar.
func (s *Store) auditCopies(ctx context.Context, tx pgx.Tx) (cp.AuditCopies, error) {
	out := cp.AuditCopies{Webhooks: map[string]cp.Webhook{}}
	err := tx.QueryRow(ctx, "SELECT enabled, hosts FROM webhook_policy").Scan(&out.Policy.Enabled, &out.Policy.Hosts)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return out, err
	}
	rows, err := tx.Query(ctx, "SELECT "+webhookCols+" FROM webhooks w JOIN users u ON u.id = w.owner_id WHERE w.scope = 'organization' AND NOT w.removed ORDER BY w.id FOR NO KEY UPDATE OF w")
	if err != nil {
		return out, err
	}
	list, err := pgx.CollectRows(rows, scanWebhook)
	for _, w := range list {
		out.Webhooks[w.ID] = w
	}
	return out, err
}

// changeWebhooks faz a mudança e o registro dela juntos. O registro vem antes: quem
// deixa de receber a auditoria ainda o recebe.
func (s *Store) changeWebhooks(ctx context.Context, e cp.AuditEntry, change func(pgx.Tx) error) (out cp.WebhookChange, err error) {
	err = s.inTx(ctx, func(tx pgx.Tx) error {
		out = cp.WebhookChange{}
		// Uma mudança por vez: a comparação abaixo precisa ver a anterior inteira.
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended('webhooks', 0))"); err != nil {
			return err
		}
		before, err := s.auditCopies(ctx, tx)
		if err != nil {
			return err
		}
		if err := s.appendAudit(ctx, tx, e); err != nil {
			return err
		}
		if err := change(tx); err != nil {
			return err
		}
		after, err := s.auditCopies(ctx, tx)
		if err != nil {
			return err
		}
		now := time.Now().UTC()
		stopped, moved, back := before.Compare(after)
		for _, w := range stopped {
			if _, err := tx.Exec(ctx, "UPDATE webhook_deliveries SET last_url = $2, last_host = $3 WHERE webhook_id = $1 AND last_url = '' AND "+keptAudit, w.ID, w.URL, w.Host); err != nil {
				return err
			}
			if err := setAuditGap(ctx, tx, w.ID, w.AuditGap.Open(now)); err != nil {
				return err
			}
		}
		// O endereço novo segue com a fila, e o antigo recebe uma cópia dela, com o
		// registro da troca no fim.
		for _, w := range moved {
			if _, err := tx.Exec(ctx, `INSERT INTO webhook_deliveries (id, webhook_id, event_id, type, body, owner_id, team_id, sandbox_id, trigger_id, manual, created_at, next_attempt_at, last_url, last_host)
				SELECT 'whd-' || replace(gen_random_uuid()::text, '-', ''), webhook_id, event_id, type, body, owner_id, team_id, sandbox_id, trigger_id, true, created_at, $4, $2, $3
				FROM webhook_deliveries WHERE webhook_id = $1 AND last_url = '' AND `+keptAudit, w.ID, w.URL, w.Host, now); err != nil {
				return err
			}
		}
		for _, w := range back {
			if w.AuditGap.Since.IsZero() || !w.AuditGap.Until.IsZero() {
				continue // nunca levou a auditoria, ou o buraco já foi contado
			}
			if err := s.appendAudit(ctx, tx, cp.ResumeEntry(w, now)); err != nil {
				return err
			}
			w.AuditGap.Until = now
			if err := setAuditGap(ctx, tx, w.ID, w.AuditGap); err != nil {
				return err
			}
		}
		out.Left = append(stopped, moved...)
		return nil
	})
	return out, err
}

func setAuditGap(ctx context.Context, tx pgx.Tx, webhookID string, g cp.AuditGap) error {
	_, err := tx.Exec(ctx, "UPDATE webhooks SET audit_gap_since = $2, audit_gap_until = $3, audit_told_at = $4 WHERE id = $1", webhookID, orNull(g.Since), orNull(g.Until), orNull(g.ToldAt))
	return err
}

// CreateWebhook guarda o webhook.
func (s *Store) CreateWebhook(ctx context.Context, w cp.Webhook, limit int) error {
	return s.inTx(ctx, func(tx pgx.Tx) error {
		// A trava na pessoa põe em fila as criações simultâneas dela.
		if _, err := tx.Exec(ctx, "SELECT 1 FROM users WHERE id::text = $1 FOR UPDATE", w.OwnerID); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `INSERT INTO webhooks (id, owner_id, scope, team_id, name, url, host, events, state, created_at)
			SELECT $1, $2::uuid, $3, NULLIF($4, ''), $5, $6, $7, $8::text[], $9, $10::timestamptz WHERE (SELECT count(*) FROM webhooks WHERE owner_id = $2::uuid AND NOT removed) < $11`,
			w.ID, w.OwnerID, string(w.Scope), w.TeamID, w.Name, w.URL, w.Host, w.Events, string(w.State), w.CreatedAt, limit)
		if err == nil && tag.RowsAffected() == 0 {
			return cp.ErrConflict
		}
		return mapErr(err)
	})
}

const webhookCols = `w.id, w.owner_id::text, u.name, w.scope, coalesce(w.team_id, ''), w.name, w.url, w.host, w.events, w.state,
	w.failing_since, w.last_delivered_at, w.created_at, w.audit_gap_since, w.audit_gap_until, w.audit_told_at`

// webhookDest são os destinos das colunas de webhookCols; done passa os que
// podem ser nulos.
func webhookDest(w *cp.Webhook) (dest []any, done func()) {
	var failing, delivered, since, until, told *time.Time
	dest = []any{&w.ID, &w.OwnerID, &w.Owner, &w.Scope, &w.TeamID, &w.Name, &w.URL, &w.Host, &w.Events, &w.State, &failing, &delivered, &w.CreatedAt, &since, &until, &told}
	return dest, func() {
		w.FailingSince, w.LastDeliveredAt = orZero(failing), orZero(delivered)
		w.AuditGap = cp.AuditGap{Since: orZero(since), Until: orZero(until), ToldAt: orZero(told)}
	}
}

func orZero(at *time.Time) time.Time {
	if at == nil {
		return time.Time{}
	}
	return *at
}

func orNull(at time.Time) *time.Time {
	if at.IsZero() {
		return nil
	}
	return &at
}

// webhooks lista os webhooks. rest é o resto da consulta, sem valores de fora.
func (s *Store) webhooks(ctx context.Context, rest string, args ...any) ([]cp.Webhook, error) {
	rows, err := s.pool.Query(ctx, "SELECT "+webhookCols+" FROM webhooks w JOIN users u ON u.id = w.owner_id WHERE NOT w.removed AND "+rest, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanWebhook)
}

func scanWebhook(row pgx.CollectableRow) (cp.Webhook, error) {
	var w cp.Webhook
	dest, done := webhookDest(&w)
	err := row.Scan(dest...)
	done()
	return w, err
}

// GetWebhook devolve um webhook.
func (s *Store) GetWebhook(ctx context.Context, id string) (cp.Webhook, error) {
	list, err := s.webhooks(ctx, "w.id = $1", id)
	if err != nil {
		return cp.Webhook{}, err
	}
	if len(list) == 0 {
		return cp.Webhook{}, cp.ErrNotFound
	}
	return list[0], nil
}

// ListWebhooks traz os mais novos primeiro.
func (s *Store) ListWebhooks(ctx context.Context, reach cp.Reach) ([]cp.Webhook, error) {
	return s.webhooks(ctx, "($1 OR w.owner_id::text = $2 OR w.team_id = ANY($3::text[])) ORDER BY w.created_at DESC, w.id DESC", reachArgs(reach)...)
}

// UpdateWebhook grava o que a pessoa edita.
func (s *Store) UpdateWebhook(ctx context.Context, w cp.Webhook, e cp.AuditEntry) (cp.WebhookChange, error) {
	return s.changeWebhooks(ctx, e, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE webhooks SET name = $2, url = $3, host = $4, events = $5::text[], state = $6,
			failing_since = CASE WHEN state = 'active' THEN failing_since END WHERE id = $1 AND NOT removed`,
			w.ID, w.Name, w.URL, w.Host, w.Events, string(w.State))
		switch {
		case err != nil:
			return err
		case tag.RowsAffected() == 0:
			return cp.ErrNotFound
		case w.State == cp.WebhookActive:
			return nil
		}
		return discardQueue(ctx, tx, w.ID)
	})
}

// DeleteWebhook apaga o webhook, a fila e o histórico dele. Com a auditoria na fila, ele
// some da tela já, e do banco quando ela sair.
func (s *Store) DeleteWebhook(ctx context.Context, id string, e cp.AuditEntry) (cp.WebhookChange, error) {
	draining := false
	out, err := s.changeWebhooks(ctx, e, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "DELETE FROM webhook_deliveries WHERE webhook_id = $1 AND last_url = '' AND NOT "+keptAudit, id); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, "UPDATE webhooks SET removed = true, state = 'paused' WHERE id = $1 AND NOT removed", id)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return cp.ErrNotFound
		}
		tag, err = tx.Exec(ctx, "DELETE FROM webhooks WHERE id = $1 AND "+drained, id)
		draining = tag.RowsAffected() == 0
		return err
	})
	out.Draining = draining && err == nil
	return out, err
}

// drained vale para o webhook apagado que já não tem o que entregar.
const drained = "removed AND NOT EXISTS (SELECT 1 FROM webhook_deliveries d WHERE d.webhook_id = webhooks.id AND d.status = 'pending')"

// EmitEvents põe na fila os eventos dos fatos.
func (s *Store) EmitEvents(ctx context.Context, facts ...cp.Fact) error {
	return s.inTx(ctx, func(tx pgx.Tx) error { return s.emit(ctx, tx, facts) })
}

// emit grava os eventos na transação da mudança que os causou: ou os dois
// valem, ou nenhum. Com os webhooks desligados, custa uma consulta.
func (s *Store) emit(ctx context.Context, tx pgx.Tx, facts []cp.Fact) error {
	for _, f := range facts {
		if err := s.emitOne(ctx, tx, f); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) emitOne(ctx context.Context, tx pgx.Tx, f cp.Fact) error {
	if f.IsTask() {
		err := tx.QueryRow(ctx, "SELECT provider, coalesce(team_id, '') FROM triggers WHERE id = $1", f.Task.TriggerID).Scan(&f.Source, &f.TeamID)
		if err != nil {
			return mapErr(err)
		}
	}
	// O registro da auditoria acabou de nascer. A hora dele é a do banco, que pode
	// estar um pouco atrás da que o webhook guardou ao ser criado.
	since := f.At
	if f.Audit != nil {
		since = time.Time{}
	}
	// A trava impede que um webhook sumido no meio derrube a mudança, pela chave
	// estrangeira, e não segura quem só o edita.
	rows, err := tx.Query(ctx, `SELECT w.id, w.scope, w.host, (SELECT hosts FROM webhook_policy) FROM webhooks w WHERE w.state = 'active' AND $1 = ANY(w.events)
			AND EXISTS (SELECT 1 FROM webhook_policy WHERE enabled)
			AND ($1 <> 'audit.recorded' OR w.scope = 'organization')
			AND CASE w.scope WHEN 'personal' THEN w.owner_id::text = $2 WHEN 'team' THEN w.team_id = $3 ELSE true END
			AND ($4::timestamptz IS NULL OR w.created_at <= $4)
		ORDER BY w.id FOR KEY SHARE OF w`, string(f.Type), f.OwnerID, f.TeamID, orNull(since))
	if err != nil {
		return err
	}
	targets, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (t target, err error) {
		return t, row.Scan(&t.id, &t.scope, &t.host, &t.hosts)
	})
	if f.Audit != nil {
		// O destino fora da lista já conta o que falta desde que saiu dela.
		targets = slices.DeleteFunc(targets, func(t target) bool { return !cp.WebhookPolicy{Hosts: t.hosts}.Allows(t.host) })
	}
	if err != nil || len(targets) == 0 {
		return err
	}
	owner, teamName := cp.EventPerson{ID: f.OwnerID}, ""
	// Quem fez a ação já vem no registro da auditoria, e pode ser a plataforma.
	if f.Audit != nil {
		return s.enqueue(ctx, tx, f, f.Body(s.PublicURL, owner, nil), targets)
	}
	if err := tx.QueryRow(ctx, "SELECT name, coalesce((SELECT name FROM teams WHERE id = $2), '') FROM users WHERE id::text = $1", f.OwnerID, f.TeamID).
		Scan(&owner.Name, &teamName); err != nil {
		return mapErr(err)
	}
	var team *cp.EventTeam
	if f.TeamID != "" {
		team = &cp.EventTeam{ID: f.TeamID, Name: teamName}
	}
	return s.enqueue(ctx, tx, f, f.Body(s.PublicURL, owner, team), targets)
}

// target é um webhook que quer o evento.
type target struct {
	id    string
	scope cp.WebhookScope
	host  string
	hosts []string // os que a organização aceita
}

// enqueue põe o evento na fila de cada webhook, uma vez só.
func (s *Store) enqueue(ctx context.Context, tx pgx.Tx, f cp.Fact, body cp.EventBody, targets []target) error {
	for _, t := range targets {
		if _, err := tx.Exec(ctx, insertDelivery+" ON CONFLICT (webhook_id, event_id) WHERE NOT manual DO NOTHING",
			ids.New("whd-"), t.id, body.ID, string(f.Type), string(body.For(t.scope)), f.OwnerID, f.TeamID, f.SandboxID(), f.TriggerID(), false, time.Now().UTC()); err != nil {
			return err
		}
	}
	return nil
}

const insertDelivery = `INSERT INTO webhook_deliveries (id, webhook_id, event_id, type, body, owner_id, team_id, sandbox_id, trigger_id, manual, created_at, next_attempt_at)
	VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $11)`

// AddDelivery põe na fila um ping ou um reenvio.
func (s *Store) AddDelivery(ctx context.Context, d cp.Delivery, limit int) error {
	return s.inTx(ctx, func(tx pgx.Tx) error {
		// A trava no webhook põe em fila os pedidos simultâneos.
		if err := tx.QueryRow(ctx, "SELECT id FROM webhooks WHERE id = $1 FOR NO KEY UPDATE", d.WebhookID).Scan(&d.WebhookID); err != nil {
			return mapErr(err)
		}
		var waiting int
		if err := tx.QueryRow(ctx, "SELECT count(*) FROM webhook_deliveries WHERE webhook_id = $1 AND manual AND last_url = '' AND status = 'pending'", d.WebhookID).Scan(&waiting); err != nil {
			return err
		}
		if waiting >= limit {
			return cp.ErrConflict
		}
		_, err := tx.Exec(ctx, insertDelivery, d.ID, d.WebhookID, d.EventID, string(d.Type), d.Body, d.OwnerID, d.TeamID, d.SandboxID, d.TriggerID, true, d.CreatedAt)
		return mapErr(err)
	})
}

const deliveryCols = `d.id, d.webhook_id, d.event_id, d.type, d.status, d.manual, d.attempts, d.last_attempt_at, d.status_code, d.duration_ms,
	d.error, d.next_attempt_at, d.body, d.created_at, d.owner_id, d.team_id, d.sandbox_id, d.trigger_id, d.last_url, d.last_host`

// deliveryDest são os destinos das colunas de deliveryCols, como em webhookDest.
func deliveryDest(d *cp.Delivery) (dest []any, done func()) {
	var last *time.Time
	dest = []any{&d.ID, &d.WebhookID, &d.EventID, &d.Type, &d.Status, &d.Manual, &d.Attempts, &last, &d.StatusCode, &d.DurationMs,
		&d.Error, &d.NextAttemptAt, &d.Body, &d.CreatedAt, &d.OwnerID, &d.TeamID, &d.SandboxID, &d.TriggerID, &d.LastURL, &d.LastHost}
	return dest, func() {
		d.LastAttemptAt = orZero(last)
		if d.Status != cp.DeliveryPending {
			d.NextAttemptAt = time.Time{}
		}
	}
}

func (s *Store) deliveries(ctx context.Context, rest string, args ...any) ([]cp.Delivery, error) {
	rows, err := s.pool.Query(ctx, "SELECT "+deliveryCols+" FROM webhook_deliveries d WHERE "+rest, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (cp.Delivery, error) {
		var d cp.Delivery
		dest, done := deliveryDest(&d)
		err := row.Scan(dest...)
		done()
		return d, err
	})
}

// GetDelivery devolve uma entrega do webhook.
func (s *Store) GetDelivery(ctx context.Context, webhookID, id string) (cp.Delivery, error) {
	list, err := s.deliveries(ctx, "d.webhook_id = $1 AND d.id = $2", webhookID, id)
	if err != nil {
		return cp.Delivery{}, err
	}
	if len(list) == 0 {
		return cp.Delivery{}, cp.ErrNotFound
	}
	return list[0], nil
}

var deliveryPages = pageTable{
	columns: map[string]string{"status": "d.status", "type": "d.type", "eventId": "d.event_id", "createdAt": "d.created_at"},
	at:      "d.created_at", id: "d.id",
}

// PageDeliveries traz um trecho do histórico do webhook.
func (s *Store) PageDeliveries(ctx context.Context, webhookID string, q cp.PageQuery) ([]cp.Delivery, error) {
	rest, args, err := deliveryPages.build(q, []any{webhookID})
	if err != nil {
		return nil, err
	}
	out, err := s.deliveries(ctx, "d.webhook_id = $1 AND "+rest, args...)
	return out, mapErr(err)
}

// ClaimDeliveries pega as entregas vencidas, em rodízio entre os donos: turn é a
// vez da entrega entre as do dono, contando as que ele já tem no ar. As cotas por
// destino e por dono também contam essas; dois processos ao mesmo tempo podem
// passar um pouco delas, e nunca pegam a mesma entrega.
func (s *Store) ClaimDeliveries(ctx context.Context, now time.Time, lease time.Duration, limits cp.DeliveryLimits) ([]cp.ClaimedDelivery, error) {
	rows, err := s.pool.Query(ctx, `
		WITH flying AS (
			SELECT w.host, w.owner_id FROM webhook_deliveries d JOIN webhooks w ON w.id = d.webhook_id
			WHERE d.status = 'pending' AND d.lease_until > $1
		), ready AS (
			SELECT d.id, d.next_attempt_at, w.host, w.owner_id,
				row_number() OVER (PARTITION BY w.host, w.owner_id ORDER BY d.next_attempt_at, d.id) + (SELECT count(*) FROM flying f WHERE f.owner_id = w.owner_id) AS turn
			FROM webhook_deliveries d JOIN webhooks w ON w.id = d.webhook_id
				-- A auditoria sai também do webhook pausado; a de um desligado por falhas espera, e volta aqui
				-- quando vence, para a perda ser contada.
				AND (w.state = 'active' OR d.last_url <> '' OR d.type = 'audit.recorded' AND NOT d.manual AND (w.state = 'paused' OR d.created_at < $6))
			WHERE d.status = 'pending' AND d.next_attempt_at <= $1 AND (d.lease_until IS NULL OR d.lease_until <= $1)
		), due AS (
			-- Num destino que várias pessoas usam, as vagas também se revezam.
			SELECT d.id, d.next_attempt_at, d.owner_id,
				row_number() OVER (PARTITION BY d.host ORDER BY d.turn, d.next_attempt_at, d.id) + (SELECT count(*) FROM flying f WHERE f.host = d.host) AS on_host
			FROM ready d
		), turns AS (
			SELECT d.id, row_number() OVER (PARTITION BY d.owner_id ORDER BY d.next_attempt_at, d.id) + (SELECT count(*) FROM flying f WHERE f.owner_id = d.owner_id) AS turn
			FROM due d WHERE d.on_host <= $3
		), mine AS (
			SELECT d.id FROM webhook_deliveries d JOIN turns t ON t.id = d.id AND t.turn <= $4
			-- De novo: outro processo pode ter reagendado a entrega depois da leitura.
			WHERE d.status = 'pending' AND d.next_attempt_at <= $1 AND (d.lease_until IS NULL OR d.lease_until <= $1)
			ORDER BY t.turn, d.next_attempt_at, d.id LIMIT $5 FOR UPDATE OF d SKIP LOCKED
		)
		UPDATE webhook_deliveries d SET lease_until = $2, attempts = d.attempts + 1
		FROM mine, webhooks w, users u WHERE d.id = mine.id AND w.id = d.webhook_id AND u.id = w.owner_id
		RETURNING `+deliveryCols+", "+webhookCols, now, now.Add(lease), limits.PerHost, limits.PerOwner, limits.Total, now.Add(-cp.AuditPatience))
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (cp.ClaimedDelivery, error) {
		var c cp.ClaimedDelivery
		delivery, done := deliveryDest(&c.Delivery)
		webhook, ready := webhookDest(&c.Webhook)
		err := row.Scan(append(delivery, webhook...)...)
		done()
		ready()
		return c, err
	})
}

// FinishDelivery grava o fim de uma tentativa.
func (s *Store) FinishDelivery(ctx context.Context, d cp.Delivery, r cp.DeliveryResult) (end cp.DeliveryEnd, err error) {
	err = s.inTx(ctx, func(tx pgx.Tx) error {
		end = cp.DeliveryEnd{}
		// Primeiro o webhook, na ordem de quem o edita: sem isso, os dois se
		// esperariam.
		rows, err := tx.Query(ctx, "SELECT "+webhookCols+" FROM webhooks w JOIN users u ON u.id = w.owner_id WHERE w.id = $1 FOR NO KEY UPDATE OF w", d.WebhookID)
		if err != nil {
			return err
		}
		w, err := pgx.CollectOneRow(rows, scanWebhook)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil // apagado no meio, com a fila
		}
		if err != nil {
			return err
		}
		next := r.NextAttemptAt
		if next.IsZero() {
			next = r.At
		}
		tag, err := tx.Exec(ctx, `UPDATE webhook_deliveries SET status = $3, lease_until = NULL, next_attempt_at = $4,
				last_attempt_at = CASE WHEN $3 = 'discarded' THEN last_attempt_at ELSE $5 END,
				status_code = $6, duration_ms = $7, error = $8,
				body = CASE WHEN $3 = 'discarded' AND last_attempt_at IS NULL THEN '' ELSE body END
			WHERE id = $1 AND attempts = $2 AND status = 'pending'`,
			d.ID, d.Attempts, string(r.Status), next, r.At, r.StatusCode, r.Duration.Milliseconds(), string(r.Error))
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		if r.Status == cp.DeliveryDelivered && !d.Parting() {
			_, err = tx.Exec(ctx, "UPDATE webhooks SET failing_since = NULL, last_delivered_at = $2 WHERE id = $1", d.WebhookID, r.At)
		} else if r.Blames {
			_, err = tx.Exec(ctx, "UPDATE webhooks SET failing_since = coalesce(failing_since, $2) WHERE id = $1", d.WebhookID, r.At)
		}
		if err != nil {
			return err
		}
		end.Stopped = r.StopAs != "" && w.State == cp.WebhookActive
		var notes []cp.AuditEntry
		w.AuditGap, notes, end.Told = r.Aftermath(w, d, end.Stopped, time.Now().UTC())
		// O registro entra com o webhook ainda ligado: se ele leva a auditoria, o
		// destino o recebe quando voltar.
		for _, e := range notes {
			if err := s.appendAudit(ctx, tx, e); err != nil {
				return err
			}
		}
		if err := setAuditGap(ctx, tx, w.ID, w.AuditGap); err != nil || !end.Stopped {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE webhooks SET state = $2 WHERE id = $1", w.ID, string(r.StopAs)); err != nil {
			return err
		}
		return discardQueue(ctx, tx, w.ID)
	})
	if err != nil {
		return cp.DeliveryEnd{}, err
	}
	return end, nil
}

// PurgeDeliveries apaga o que ficou velho e os webhooks apagados que já entregaram tudo.
func (s *Store) PurgeDeliveries(ctx context.Context, before time.Time) ([]string, error) {
	_, err := s.pool.Exec(ctx, "DELETE FROM webhook_deliveries WHERE created_at < $1 AND NOT "+keptAudit, before)
	if err == nil {
		_, err = s.pool.Exec(ctx, "DELETE FROM webhook_last_teams WHERE gone_at < $1", before)
	}
	if err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, "DELETE FROM webhooks WHERE "+drained+" RETURNING id")
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// keepTeam guarda o time do que está sendo apagado, se há webhooks para usá-lo.
func keepTeam(ctx context.Context, tx pgx.Tx, id, teamID string) error {
	_, err := tx.Exec(ctx, `INSERT INTO webhook_last_teams (id, team_id) SELECT $1, $2 WHERE EXISTS (SELECT 1 FROM webhook_policy WHERE enabled)
		ON CONFLICT (id) DO UPDATE SET team_id = $2, gone_at = now()`, id, teamID)
	return err
}

// LastTeam devolve o time que o recurso apagado tinha.
func (s *Store) LastTeam(ctx context.Context, id string) (string, error) {
	var teamID string
	err := s.pool.QueryRow(ctx, "SELECT team_id FROM webhook_last_teams WHERE id = $1", id).Scan(&teamID)
	return teamID, mapErr(err)
}
