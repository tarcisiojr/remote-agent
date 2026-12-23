package pgstore

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	cp "remote-agents/internal/controlplane"
)

const webLoginCols = "id, user_id::text, device, created_at, last_seen_at, expires_at"

func scanWebLogin(row pgx.CollectableRow) (cp.WebLogin, error) {
	var l cp.WebLogin
	err := row.Scan(&l.ID, &l.UserID, &l.Device, &l.CreatedAt, &l.LastSeenAt, &l.ExpiresAt)
	return l, err
}

// CreateWebLogin guarda o login, com o hash do cookie.
func (s *Store) CreateWebLogin(ctx context.Context, token string, l cp.WebLogin) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO web_sessions (token_hash, id, user_id, device, created_at, last_seen_at, expires_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)`, hashToken(token), l.ID, l.UserID, l.Device, l.CreatedAt, l.LastSeenAt, l.ExpiresAt)
	return mapErr(err)
}

// FindWebLogin acha o login pelo valor do cookie.
func (s *Store) FindWebLogin(ctx context.Context, token string) (cp.WebLogin, error) {
	rows, err := s.pool.Query(ctx, "SELECT "+webLoginCols+" FROM web_sessions WHERE token_hash = $1", hashToken(token))
	if err != nil {
		return cp.WebLogin{}, err
	}
	l, err := pgx.CollectExactlyOneRow(rows, scanWebLogin)
	return l, mapErr(err)
}

// ListWebLogins traz os da pessoa, do usado por último ao mais antigo.
func (s *Store) ListWebLogins(ctx context.Context, userID string) ([]cp.WebLogin, error) {
	rows, err := s.pool.Query(ctx, "SELECT "+webLoginCols+" FROM web_sessions WHERE user_id::text = $1 ORDER BY last_seen_at DESC, id", userID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanWebLogin)
}

// TouchWebLogin anota o uso.
func (s *Store) TouchWebLogin(ctx context.Context, id string, at time.Time) error {
	return s.changeOne(ctx, "UPDATE web_sessions SET last_seen_at = greatest(last_seen_at, $2) WHERE id = $1", id, at)
}

// DeleteWebLogins encerra os da pessoa que têm um dos ids.
func (s *Store) DeleteWebLogins(ctx context.Context, userID string, ids []string) (int, error) {
	tag, err := s.pool.Exec(ctx, "DELETE FROM web_sessions WHERE user_id::text = $1 AND id = ANY ($2)", userID, ids)
	return int(tag.RowsAffected()), err
}

// SweepWebLogins apaga os que não valem mais.
func (s *Store) SweepWebLogins(ctx context.Context, p cp.LoginPolicy, now time.Time) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM web_sessions WHERE expires_at <= $1 OR created_at + make_interval(secs => $2) <= $1
		OR $3 > 0 AND last_seen_at + make_interval(secs => $3) <= $1`, now, float64(p.MaxSeconds.Value), float64(p.IdleSeconds.Value))
	return err
}
