package pgstore

import (
	"context"

	"github.com/jackc/pgx/v5"

	cp "remote-agents/internal/controlplane"
)

// ListLinks traz os vínculos da sandbox, os mais antigos primeiro.
func (s *Store) ListLinks(ctx context.Context, sandboxID string) ([]cp.Link, error) {
	rows, err := s.pool.Query(ctx, `SELECT kind, source, ref, title, url, state, created_at
		FROM sandbox_links WHERE sandbox_id = $1 ORDER BY created_at, url`, sandboxID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (cp.Link, error) {
		var l cp.Link
		err := row.Scan(&l.Kind, &l.Source, &l.Ref, &l.Title, &l.URL, &l.State, &l.CreatedAt)
		return l, err
	})
}

// PutLink cria ou atualiza o vínculo; sem estado novo, mantém o atual.
func (s *Store) PutLink(ctx context.Context, sandboxID string, l cp.Link) error {
	return s.inTx(ctx, func(tx pgx.Tx) error {
		var created bool
		// Só a linha nova nasce sem xmax.
		err := tx.QueryRow(ctx, `INSERT INTO sandbox_links (sandbox_id, url, kind, source, ref, title, state)
			VALUES ($1, $2, $3, $4, $5, $6, $7)
			ON CONFLICT (sandbox_id, url) DO UPDATE SET kind = $3, source = $4, ref = $5, title = $6,
				state = COALESCE(NULLIF($7, ''), sandbox_links.state), updated_at = now()
			RETURNING xmax = 0`,
			sandboxID, l.URL, l.Kind, l.Source, l.Ref, l.Title, l.State).Scan(&created)
		if err != nil || !created {
			return mapErr(err)
		}
		sb, err := scanSandbox(tx.QueryRow(ctx, "SELECT "+sandboxCols+" FROM sandboxes WHERE id = $1", sandboxID))
		if err != nil {
			return err
		}
		return s.emit(ctx, tx, cp.ChangeFacts(sb, l))
	})
}

// SetLinkState muda o estado do endereço em todas as sandboxes da pessoa.
func (s *Store) SetLinkState(ctx context.Context, ownerID, url, state string) error {
	_, err := s.pool.Exec(ctx, `UPDATE sandbox_links SET state = $3, updated_at = now()
		WHERE url = $2 AND sandbox_id IN (SELECT id FROM sandboxes WHERE owner_id::text = $1)`, ownerID, url, state)
	return err
}

// TargetAudit traz o que aconteceu com os alvos, o mais recente primeiro.
func (s *Store) TargetAudit(ctx context.Context, targets []string, limit int) ([]cp.AuditEntry, error) {
	return s.audit(ctx, "target = ANY($1) ORDER BY id DESC LIMIT $2", targets, limit)
}
