package pgstore

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	cp "remote-agents/internal/controlplane"
)

const (
	suggestionCols = "g.id, g.share_id, g.session_created_at, g.text, g.digest, g.state, g.delivery, g.created_at, g.expires_at, g.answered_at"
	expirePending  = "UPDATE session_suggestions SET state = 'expired', answered_at = expires_at WHERE state = 'pending' AND expires_at <= $1"
)

// PutSuggestion grava uma sugestão nova.
func (s *Store) PutSuggestion(ctx context.Context, n cp.Suggestion, limits cp.SuggestionLimits) error {
	return s.inTx(ctx, func(tx pgx.Tx) error {
		// A trava na sandbox, a mesma dos convites, põe em fila as sugestões da sessão e
		// a mudança do convite; a da pessoa, as que ela faz em outras sessões.
		var sandbox, session, user string
		if err := tx.QueryRow(ctx, `SELECT b.id FROM sandboxes b JOIN session_shares h ON h.sandbox_id = b.id WHERE h.id = $1 FOR UPDATE OF b`, n.ShareID).Scan(&sandbox); err != nil {
			return mapErr(err)
		}
		err := tx.QueryRow(ctx, "SELECT session, user_id::text FROM session_shares WHERE id = $1 AND level = $2 AND session_created_at = $3 FOR KEY SHARE",
			n.ShareID, string(cp.ShareSuggest), n.SessionCreatedAt).Scan(&session, &user)
		if err != nil {
			return mapErr(err)
		}
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1, 0))", "sugestoes:"+user); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, expirePending+" AND share_id IN (SELECT id FROM session_shares WHERE sandbox_id = $2)", n.CreatedAt, sandbox); err != nil {
			return err
		}
		var repeated bool
		var ofShare, ofSession, inHour int
		err = tx.QueryRow(ctx, `SELECT
				count(*) FILTER (WHERE g.share_id = $1 AND g.digest = $2 AND (g.state = 'pending' OR g.delivery = 'sending')) > 0,
				count(*) FILTER (WHERE g.share_id = $1 AND g.state = 'pending'),
				count(*) FILTER (WHERE h.sandbox_id = $3 AND h.session = $4 AND g.state = 'pending'),
				count(*) FILTER (WHERE h.user_id::text = $5 AND g.created_at > $6)
			FROM session_suggestions g JOIN session_shares h ON h.id = g.share_id
			WHERE h.user_id::text = $5 OR h.sandbox_id = $3`,
			n.ShareID, n.Digest, sandbox, session, user, n.CreatedAt.Add(-time.Hour)).Scan(&repeated, &ofShare, &ofSession, &inHour)
		switch {
		case err != nil:
			return err
		case repeated:
			return cp.ErrSuggestionRepeated
		case ofShare >= limits.PendingPerShare || ofSession >= limits.PendingPerSession || inHour >= limits.PerHour:
			return cp.ErrTooManySuggestions
		}
		_, err = tx.Exec(ctx, `INSERT INTO session_suggestions (id, share_id, session_created_at, text, digest, state, delivery, created_at, expires_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`,
			n.ID, n.ShareID, n.SessionCreatedAt, n.Text, n.Digest, string(n.State), string(n.Delivery), n.CreatedAt, n.ExpiresAt)
		return mapErr(err)
	})
}

// Suggestions traz as sugestões.
func (s *Store) Suggestions(ctx context.Context, f cp.SuggestionFilter) ([]cp.Suggestion, error) {
	rows, err := s.pool.Query(ctx, "SELECT "+suggestionCols+` FROM session_suggestions g JOIN session_shares h ON h.id = g.share_id
		WHERE ($1 = '' OR g.id = $1) AND ($2 = '' OR h.id = $2) AND ($3 = '' OR h.sandbox_id = $3) AND ($4 = '' OR h.session = $4)
		ORDER BY g.created_at, g.id`, f.ID, f.ShareID, f.SandboxID, f.Session)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[cp.Suggestion])
}

// PendingSuggestions conta as que esperam resposta.
func (s *Store) PendingSuggestions(ctx context.Context, sandboxIDs []string, now time.Time) (map[[2]string]int, error) {
	rows, err := s.pool.Query(ctx, `SELECT h.sandbox_id, h.session, count(*) FROM session_suggestions g JOIN session_shares h ON h.id = g.share_id
		WHERE h.sandbox_id = ANY($1) AND g.state = 'pending' AND g.expires_at > $2 GROUP BY 1, 2`, sandboxIDs, now)
	if err != nil {
		return nil, err
	}
	out := map[[2]string]int{}
	var sandbox, session string
	var count int
	_, err = pgx.ForEachRow(rows, []any{&sandbox, &session, &count}, func() error {
		out[[2]string{sandbox, session}] = count
		return nil
	})
	return out, err
}

// MoveSuggestion leva a sugestão de um estado a outro.
func (s *Store) MoveSuggestion(ctx context.Context, id, digest string, from, to cp.SuggestionStatus, now time.Time) (cp.Suggestion, error) {
	rows, err := s.pool.Query(ctx, `UPDATE session_suggestions g SET state = $5, delivery = $6, answered_at = CASE WHEN $5 = 'pending' THEN NULL ELSE $7::timestamptz END
		WHERE id = $1 AND ($2 = '' OR digest = $2) AND state = $3 AND delivery = $4 AND (state <> 'pending' OR expires_at > $7)
		RETURNING `+suggestionCols, id, digest, string(from.State), string(from.Delivery), string(to.State), string(to.Delivery), now)
	if err != nil {
		return cp.Suggestion{}, err
	}
	moved, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[cp.Suggestion])
	if errors.Is(err, pgx.ErrNoRows) {
		return cp.Suggestion{}, cp.ErrConflict
	}
	return moved, err
}

// SweepSuggestions arruma o que o tempo mudou.
func (s *Store) SweepSuggestions(ctx context.Context, now, stuck, old time.Time) error {
	return s.inTx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, expirePending, now); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE session_suggestions SET delivery = 'unknown' WHERE delivery = 'sending' AND answered_at < $1", stuck); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, "DELETE FROM session_suggestions WHERE answered_at < $1", old)
		return err
	})
}
