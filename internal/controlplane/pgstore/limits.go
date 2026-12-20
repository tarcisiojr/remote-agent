package pgstore

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	cp "remote-agents/internal/controlplane"
)

// Limits devolve nil quando o administrador não mudou nada.
func (s *Store) Limits(ctx context.Context) (*cp.Limits, error) {
	var l cp.Limits
	err := s.pool.QueryRow(ctx, "SELECT limits FROM platform_limits").Scan(&l)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return &l, err
}

// SetLimits guarda os valores; nil volta aos padrões.
func (s *Store) SetLimits(ctx context.Context, l *cp.Limits) error {
	if l == nil {
		_, err := s.pool.Exec(ctx, "DELETE FROM platform_limits")
		return err
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO platform_limits (limits) VALUES ($1)
		ON CONFLICT (id) DO UPDATE SET limits = $1, updated_at = now()`, l)
	return err
}
