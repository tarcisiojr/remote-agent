package pgstore

import (
	"context"

	"github.com/jackc/pgx/v5"

	cp "remote-agents/internal/controlplane"
)

const (
	shareCols = "id, sandbox_id, session, owner_id::text, user_id::text, coalesce(team_id, ''), level, created_at, expires_at, session_created_at, by_name"
	// shareMatch é o cp.ShareFilter; os valores são os de shareArgs.
	shareMatch = "($1 = '' OR id = $1) AND ($2 = '' OR sandbox_id = $2) AND ($3 = '' OR session = $3) AND ($4 = '' OR user_id::text = $4)"
)

func shareArgs(f cp.ShareFilter) []any { return []any{f.ID, f.SandboxID, f.Session, f.UserID} }

func collectShares(rows pgx.Rows, err error) ([]cp.SessionShare, error) {
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[cp.SessionShare])
}

// PutSessionShares grava os convites de uma sessão.
func (s *Store) PutSessionShares(ctx context.Context, shares []cp.SessionShare, limit int) ([]cp.SessionShare, error) {
	var out []cp.SessionShare
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		out = make([]cp.SessionShare, 0, len(shares))
		for _, n := range shares {
			// A trava na sandbox põe em fila os convites simultâneos: o limite é dela.
			var found string
			if err := tx.QueryRow(ctx, "SELECT id FROM sandboxes WHERE id = $1 FOR UPDATE", n.SandboxID).Scan(&found); err != nil {
				return mapErr(err)
			}
			saved, err := collectShares(tx.Query(ctx, `INSERT INTO session_shares (id, sandbox_id, session, owner_id, user_id, team_id, level, created_at, expires_at, session_created_at, by_name)
				VALUES ($1, $2, $3, $4, $5, nullif($6, ''), $7, $8, $9, $10, $11)
				ON CONFLICT (sandbox_id, session, user_id) DO UPDATE SET owner_id = $4, team_id = nullif($6, ''), level = $7, created_at = $8, expires_at = $9, session_created_at = $10,
					by_name = $11 OR session_shares.by_name AND session_shares.session_created_at = $10
				RETURNING `+shareCols, n.ID, n.SandboxID, n.Session, n.OwnerID, n.UserID, n.TeamID, string(n.Level), n.CreatedAt, n.ExpiresAt, n.SessionCreatedAt, n.ByName))
			if err != nil {
				return mapErr(err)
			}
			out = append(out, saved...)
			var count int
			if err := tx.QueryRow(ctx, "SELECT count(*) FROM session_shares WHERE sandbox_id = $1 AND session = $2", n.SandboxID, n.Session).Scan(&count); err != nil {
				return err
			}
			if count > limit {
				return cp.ErrConflict
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// SessionShares traz os convites.
func (s *Store) SessionShares(ctx context.Context, f cp.ShareFilter) ([]cp.SessionShare, error) {
	return collectShares(s.pool.Query(ctx, "SELECT "+shareCols+" FROM session_shares WHERE "+shareMatch+" ORDER BY created_at, id", shareArgs(f)...))
}

// DeleteSessionShares apaga e devolve os convites.
func (s *Store) DeleteSessionShares(ctx context.Context, f cp.ShareFilter) ([]cp.SessionShare, error) {
	if f == (cp.ShareFilter{}) {
		return []cp.SessionShare{}, nil
	}
	return collectShares(s.pool.Query(ctx, "DELETE FROM session_shares WHERE "+shareMatch+" RETURNING "+shareCols, shareArgs(f)...))
}
