package pgstore

import (
	"context"

	"github.com/jackc/pgx/v5"

	cp "remote-agents/internal/controlplane"
)

// PutSessionMark grava a autoria de uma sessão que abriu. A de mesmo nome que
// existia antes já terminou. A abertura conta no uso.
func (s *Store) PutSessionMark(ctx context.Context, m cp.SessionMark) error {
	return s.inTx(ctx, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `INSERT INTO session_marks (sandbox_id, session, agent, mode, trigger_kind, task_id, authorized_by)
		SELECT id, $2, $3, $4, $5, $6, $7 FROM sandboxes WHERE id = $1
		ON CONFLICT (sandbox_id, session) DO UPDATE SET agent = $3, mode = $4, trigger_kind = $5, task_id = $6, authorized_by = $7, created_at = now()`,
			m.SandboxID, m.Session, m.Agent, m.Mode, m.Trigger, m.TaskID, m.AuthorizedBy)
		if err == nil && tag.RowsAffected() == 0 {
			return cp.ErrNotFound
		}
		if err != nil {
			return mapErr(err)
		}
		return countSession(ctx, tx, m)
	})
}

// SessionMarks traz a autoria das sessões destas sandboxes.
func (s *Store) SessionMarks(ctx context.Context, sandboxIDs []string) ([]cp.SessionMark, error) {
	rows, err := s.pool.Query(ctx, `SELECT sandbox_id, session, agent, mode, trigger_kind, task_id, authorized_by
		FROM session_marks WHERE sandbox_id = ANY($1) ORDER BY sandbox_id, session`, sandboxIDs)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (cp.SessionMark, error) {
		var m cp.SessionMark
		err := row.Scan(&m.SandboxID, &m.Session, &m.Agent, &m.Mode, &m.Trigger, &m.TaskID, &m.AuthorizedBy)
		return m, err
	})
}
