package pgstore

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	cp "remote-agents/internal/controlplane"
)

// DataRetention devolve nil quando ninguém mudou os prazos.
func (s *Store) DataRetention(ctx context.Context) (*cp.DataRetention, error) {
	var r cp.DataRetention
	err := s.pool.QueryRow(ctx, "SELECT audit_days, task_days, usage_days, revision FROM data_retention").Scan(&r.AuditDays, &r.TaskDays, &r.UsageDays, &r.Revision)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return &r, err
}

// SetDataRetention grava os prazos e o registro da mudança.
func (s *Store) SetDataRetention(ctx context.Context, r cp.DataRetention, change cp.AuditEntry) error {
	return s.inTx(ctx, func(tx pgx.Tx) error {
		sql := "UPDATE data_retention SET audit_days = $1, task_days = $2, usage_days = $3, revision = revision + 1, updated_at = now() WHERE revision = $4"
		if r.Revision == 0 {
			sql = "INSERT INTO data_retention (audit_days, task_days, usage_days, revision) VALUES ($1, $2, $3, $4 + 1) ON CONFLICT DO NOTHING"
		}
		tag, err := tx.Exec(ctx, sql, r.AuditDays, r.TaskDays, r.UsageDays, r.Revision)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return cp.ErrConflict
		}
		return s.appendAudit(ctx, tx, change)
	})
}

// endedTasks são as tarefas que não mudam mais sozinhas e já não têm sandbox. A
// que diz rodar sem ela está parada, como na lista. A que tem um MR aberto fica: sem
// ela, um comentário nele não acha o agente, e o merge não move o cartão. Só o quadro
// do gatilho e o acompanhamento do CI, enquanto dura, sabem disso: o vínculo com o MR some
// com a sandbox.
const endedTasks = `state NOT IN ('starting', 'waiting') AND NOT EXISTS (SELECT 1 FROM sandboxes s WHERE s.id = tasks.sandbox_id)
	AND NOT EXISTS (SELECT 1 FROM flow_cards c WHERE c.trigger_id = tasks.trigger_id AND c.issue_iid = tasks.issue_iid AND c.change)
	AND NOT EXISTS (SELECT 1 FROM change_fixes f WHERE f.task_id = tasks.id AND f.check_at IS NOT NULL)`

// expired são as partes de cada tipo: a tabela, a chave, a data e o que mais o
// registro precisa para sair. O que vive na sandbox some com ela e não está aqui: quem
// conduziu a sessão e os prints, que têm prazo próprio.
var expired = map[cp.ExpiredKind][]struct{ table, key, at, and string }{
	cp.ExpiredAudit: {
		{"audit_log", "id", "at", "true"},
		// Quem pediu um destino de rede, por quê e quem respondeu. O pendente fica.
		{"network_requests", "id", "decided_at", "status <> 'pending'"},
	},
	cp.ExpiredTasks: {
		{"tasks", "id", "updated_at", endedTasks},
		{"reviews", "id", "updated_at", "state IN ('done', 'failed') AND NOT EXISTS (SELECT 1 FROM sandboxes s WHERE s.id = reviews.sandbox_id)"},
	},
	// Um trecho aberto não tem fim, e fica.
	cp.ExpiredUsage: {{"usage_runs", "id", "ended_at", "true"}, {"usage_sessions", "id", "opened_at", "true"}, {"usage_tasks", "task_id", "created_at", "true"}},
}

// CountExpired conta o que é de antes de cada data.
func (s *Store) CountExpired(ctx context.Context, before map[cp.ExpiredKind]time.Time) (map[cp.ExpiredKind]int, error) {
	out := map[cp.ExpiredKind]int{}
	for kind, at := range before {
		for _, p := range expired[kind] {
			var n int
			if err := s.pool.QueryRow(ctx, "SELECT count(*) FROM "+p.table+" WHERE "+p.at+" < $1 AND "+p.and, at).Scan(&n); err != nil {
				return nil, err
			}
			out[kind] += n
		}
	}
	return out, nil
}

// PurgeExpired apaga um lote. O que alguém está mudando agora fica para o próximo:
// a limpeza não espera por ninguém, e uma tarefa que recomeça não some.
func (s *Store) PurgeExpired(ctx context.Context, kind cp.ExpiredKind, before time.Time, limit int, revision int64, note func(n int) cp.AuditEntry) (total int, err error) {
	err = s.inTx(ctx, func(tx pgx.Tx) error {
		total = 0
		var now int64
		// A trava segura quem muda os prazos até o lote acabar. É na tabela porque,
		// antes da primeira mudança, não há linha para travar.
		if _, err := tx.Exec(ctx, "LOCK TABLE data_retention IN SHARE MODE"); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, "SELECT revision FROM data_retention").Scan(&now); err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if now != revision {
			return cp.ErrConflict
		}
		for _, p := range expired[kind] {
			tag, err := tx.Exec(ctx, "DELETE FROM "+p.table+" WHERE "+p.key+" IN (SELECT "+p.key+" FROM "+p.table+
				" WHERE "+p.at+" < $1 AND "+p.and+" ORDER BY "+p.at+" LIMIT $2 FOR UPDATE SKIP LOCKED)", before, limit)
			if err != nil {
				return err
			}
			total += int(tag.RowsAffected())
		}
		if total == 0 {
			return nil
		}
		return s.appendAudit(ctx, tx, note(total))
	})
	if err != nil {
		return 0, err
	}
	return total, nil
}
