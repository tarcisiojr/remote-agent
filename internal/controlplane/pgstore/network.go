package pgstore

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	cp "remote-agents/internal/controlplane"
)

// ListNetworkRules traz as regras em ordem de domínio.
func (s *Store) ListNetworkRules(ctx context.Context) ([]cp.NetworkRule, error) {
	rows, err := s.pool.Query(ctx, "SELECT host, allowed, created_by, created_at FROM network_rules ORDER BY host")
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (cp.NetworkRule, error) {
		var r cp.NetworkRule
		err := row.Scan(&r.Host, &r.Allowed, &r.CreatedBy, &r.CreatedAt)
		return r, err
	})
}

// PutNetworkRule cria ou substitui a regra do host.
func (s *Store) PutNetworkRule(ctx context.Context, r cp.NetworkRule) error {
	return putNetworkRule(ctx, s.pool, r)
}

// putNetworkRule grava a regra dentro ou fora de uma transação.
func putNetworkRule(ctx context.Context, db interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}, r cp.NetworkRule) error {
	_, err := db.Exec(ctx, `INSERT INTO network_rules (host, allowed, created_by, created_at) VALUES ($1, $2, $3, $4)
		ON CONFLICT (host) DO UPDATE SET allowed = $2, created_by = $3, created_at = $4`,
		r.Host, r.Allowed, r.CreatedBy, r.CreatedAt)
	return err
}

// DeleteNetworkRule devolve ErrNotFound se o host não tiver regra.
func (s *Store) DeleteNetworkRule(ctx context.Context, host string) error {
	tag, err := s.pool.Exec(ctx, "DELETE FROM network_rules WHERE host = $1", host)
	if err == nil && tag.RowsAffected() == 0 {
		return cp.ErrNotFound
	}
	return err
}

// RecordNetworkBlocks soma as tentativas e poda os antigos e os excedentes.
func (s *Store) RecordNetworkBlocks(ctx context.Context, blocks []cp.NetworkBlock, since time.Time, max int) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		for _, b := range blocks {
			if _, err := tx.Exec(ctx, `INSERT INTO network_blocks (host, count, last_at) VALUES ($1, $2, $3)
				ON CONFLICT (host) DO UPDATE SET count = network_blocks.count + $2,
				last_at = GREATEST(network_blocks.last_at, $3)`, b.Host, b.Count, b.LastAt); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, "DELETE FROM network_blocks WHERE last_at < $1", since); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `DELETE FROM network_blocks WHERE host NOT IN
			(SELECT host FROM network_blocks ORDER BY last_at DESC, host LIMIT $1)`, max)
		return err
	})
}

// ListNetworkBlocks traz os bloqueios, o mais recente primeiro.
func (s *Store) ListNetworkBlocks(ctx context.Context) ([]cp.NetworkBlock, error) {
	rows, err := s.pool.Query(ctx, "SELECT host, count, last_at FROM network_blocks ORDER BY last_at DESC, host")
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (cp.NetworkBlock, error) {
		var b cp.NetworkBlock
		err := row.Scan(&b.Host, &b.Count, &b.LastAt)
		return b, err
	})
}
