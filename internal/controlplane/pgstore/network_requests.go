package pgstore

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	cp "remote-agents/internal/controlplane"
)

const networkRequestCols = `r.id, coalesce(r.blueprint_id, ''), coalesce(r.team_id, ''), r.host, r.reason, r.internal, r.requested_by::text, u.name, r.status, r.decided_by,
	coalesce(r.decided_at, '0001-01-01T00:00:00Z'), r.note, r.created_at, r.expires_at`

func scanNetworkRequest(row pgx.CollectableRow) (r cp.NetworkRequest, err error) {
	err = row.Scan(&r.ID, &r.BlueprintID, &r.TeamID, &r.Host, &r.Reason, &r.Internal, &r.RequestedBy, &r.RequestedByName, &r.Status, &r.DecidedBy,
		&r.DecidedAt, &r.Note, &r.CreatedAt, &r.ExpiresAt)
	return r, err
}

// oneNetworkRequest lê o pedido com o nome de quem pediu; where usa r, e o ID é $1.
func oneNetworkRequest(ctx context.Context, tx pgx.Tx, where string, args ...any) (cp.NetworkRequest, error) {
	rows, err := tx.Query(ctx, "SELECT "+networkRequestCols+" FROM network_requests r JOIN users u ON u.id = r.requested_by WHERE "+where, args...)
	if err != nil {
		return cp.NetworkRequest{}, err
	}
	r, err := pgx.CollectExactlyOneRow(rows, scanNetworkRequest)
	return r, mapErr(err)
}

func (s *Store) CreateNetworkRequest(ctx context.Context, r cp.NetworkRequest, maxPending int) (out cp.NetworkRequest, err error) {
	err = s.inTx(ctx, func(tx pgx.Tx) error {
		// A trava na pessoa faz os pedidos dela entrarem um de cada vez: o limite vale.
		var name string
		if err := tx.QueryRow(ctx, "SELECT name FROM users WHERE id::text = $1 FOR UPDATE", r.RequestedBy).Scan(&name); err != nil {
			return mapErr(err)
		}
		// Quem já está no limite não grava nada, mas o que se soube do nome vale para o pedido
		// que existe.
		if r.Internal {
			if _, err := tx.Exec(ctx, `UPDATE network_requests SET internal = true WHERE status = 'pending' AND NOT internal
				AND coalesce(blueprint_id, '') = $1 AND coalesce(team_id, '') = $2 AND host = $3
				AND ($2 = '' OR EXISTS (SELECT 1 FROM team_members WHERE team_id = $2 AND user_id = $4))`, r.BlueprintID, r.TeamID, r.Host, r.RequestedBy); err != nil {
				return mapErr(err)
			}
		}
		tag, err := tx.Exec(ctx, `INSERT INTO network_requests AS r (id, blueprint_id, host, reason, requested_by, status, created_at, expires_at, team_id, internal)
			SELECT $1, nullif($2, ''), $3, $4, $5, 'pending', $6, $7, nullif($9, ''), $10
			WHERE (SELECT count(*) FROM network_requests WHERE requested_by = $5 AND status = 'pending') < $8
			ON CONFLICT (blueprint_id, team_id, host) WHERE status = 'pending' DO UPDATE SET internal = r.internal OR excluded.internal`,
			r.ID, r.BlueprintID, r.Host, r.Reason, r.RequestedBy, r.CreatedAt, r.ExpiresAt, maxPending, r.TeamID, r.Internal)
		if err != nil {
			return mapErr(err)
		}
		out, err = oneNetworkRequest(ctx, tx, "coalesce(r.blueprint_id, '') = $1 AND coalesce(r.team_id, '') = $2 AND r.host = $3 AND r.status = 'pending'", r.BlueprintID, r.TeamID, r.Host)
		if tag.RowsAffected() == 0 && err != nil {
			return cp.ErrTooManyRequests
		}
		return err
	})
	return out, err
}

func (s *Store) NetworkRequests(ctx context.Context, f cp.NetworkRequestFilter) ([]cp.NetworkRequest, error) {
	rows, err := s.pool.Query(ctx, "SELECT "+networkRequestCols+` FROM network_requests r JOIN users u ON u.id = r.requested_by
		WHERE ($1 = '' OR r.id = $1) AND ($2 = '' OR r.requested_by::text = $2) AND ($3 = '' OR r.blueprint_id = $3) AND ($4 = '' OR r.status = $4) AND ($5 = '' OR r.team_id = $5)
			AND ($6::timestamptz IS NULL OR r.status = 'pending' OR r.decided_at >= $6)
		ORDER BY r.created_at DESC, r.id`, f.ID, f.RequestedBy, f.BlueprintID, f.Status, f.TeamID, orNull(f.Since))
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanNetworkRequest)
}

func (s *Store) DecideNetworkRequest(ctx context.Context, id string, d cp.NetworkDecision) (out cp.NetworkRequest, err error) {
	err = s.inTx(ctx, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE network_requests SET status = $2, decided_by = $3, decided_at = $4, note = $5
			WHERE id = $1 AND status = 'pending'`, id, d.Status, d.By, d.At, d.Note)
		if err != nil {
			return err
		}
		if out, err = oneNetworkRequest(ctx, tx, "r.id = $1", id); err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return cp.ErrConflict
		}
		if d.Grant == nil {
			return nil
		}
		g := d.Grant
		_, err = tx.Exec(ctx, `INSERT INTO network_grants (blueprint_id, host, reason, requested_by, created_by, created_at, expires_at, team_id)
			VALUES (nullif($1, ''), $2, $3, $4, $5, $6, $7, nullif($8, ''))
			ON CONFLICT (blueprint_id, team_id, host) DO UPDATE SET reason = $3, requested_by = $4, created_by = $5, created_at = $6, expires_at = $7, noticed = false`,
			g.BlueprintID, g.Host, g.Reason, g.RequestedBy, g.CreatedBy, g.CreatedAt, orNull(g.ExpiresAt), g.TeamID)
		return err
	})
	return out, err
}

func (s *Store) DeleteNetworkRequest(ctx context.Context, id, requestedBy string) error {
	tag, err := s.pool.Exec(ctx, "DELETE FROM network_requests WHERE id = $1 AND requested_by::text = $2 AND status = 'pending'", id, requestedBy)
	if err == nil && tag.RowsAffected() == 0 {
		return cp.ErrNotFound
	}
	return err
}

func (s *Store) SweepNetworkRequests(ctx context.Context, now time.Time) (expired []cp.NetworkRequest, err error) {
	err = s.inTx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM network_requests r USING users u WHERE u.id = r.requested_by AND r.status = 'pending' AND u.disabled`); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `UPDATE network_requests r SET status = 'expired', decided_at = $1 FROM users u
			WHERE u.id = r.requested_by AND r.status = 'pending' AND r.expires_at <= $1 RETURNING `+networkRequestCols, now)
		if err != nil {
			return err
		}
		expired, err = pgx.CollectRows(rows, scanNetworkRequest)
		return err
	})
	return expired, err
}

const networkGrantCols = `coalesce(blueprint_id, ''), coalesce(team_id, ''), host, reason, coalesce(requested_by::text, ''), created_by, created_at,
	coalesce(expires_at, '0001-01-01T00:00:00Z'), noticed`

// oneGrant acha uma liberação pelo blueprint ou time dela e pelo destino.
const oneGrant = "coalesce(blueprint_id, '') = $1 AND coalesce(team_id, '') = $2 AND host = $3"

func scanNetworkGrant(row pgx.CollectableRow) (g cp.NetworkGrant, err error) {
	err = row.Scan(&g.BlueprintID, &g.TeamID, &g.Host, &g.Reason, &g.RequestedBy, &g.CreatedBy, &g.CreatedAt, &g.ExpiresAt, &g.Noticed)
	return g, err
}

func (s *Store) CloseNetworkHost(ctx context.Context, host string, rule *cp.NetworkRule) (ended []cp.NetworkGrant, err error) {
	err = s.inTx(ctx, func(tx pgx.Tx) error {
		ended = nil // a transação pode repetir
		if rule != nil {
			if err := putNetworkRule(ctx, tx, *rule); err != nil {
				return err
			}
		} else if tag, err := tx.Exec(ctx, "DELETE FROM network_rules WHERE host = $1", host); err != nil {
			return err
		} else if tag.RowsAffected() == 0 {
			return cp.ErrNotFound
		}
		rows, err := tx.Query(ctx, "SELECT "+networkGrantCols+" FROM network_grants ORDER BY 1, 2, 3 FOR UPDATE")
		if err != nil {
			return err
		}
		all, err := pgx.CollectRows(rows, scanNetworkGrant)
		if err != nil {
			return err
		}
		for _, g := range all {
			if len(cp.IntersectHosts([]string{host}, []string{g.Host})) == 0 {
				continue
			}
			if _, err := tx.Exec(ctx, "DELETE FROM network_grants WHERE "+oneGrant, g.BlueprintID, g.TeamID, g.Host); err != nil {
				return err
			}
			ended = append(ended, g)
		}
		return nil
	})
	return ended, err
}

func (s *Store) NetworkGrants(ctx context.Context, of cp.NetworkTarget) ([]cp.NetworkGrant, error) {
	rows, err := s.pool.Query(ctx, "SELECT "+networkGrantCols+" FROM network_grants WHERE ($1 = '' AND $2 = '') OR blueprint_id = $1 OR team_id = $2 ORDER BY 1, 2, 3", of.BlueprintID, of.TeamID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanNetworkGrant)
}

func (s *Store) DeleteNetworkGrant(ctx context.Context, of cp.NetworkTarget, host string) error {
	tag, err := s.pool.Exec(ctx, "DELETE FROM network_grants WHERE "+oneGrant, of.BlueprintID, of.TeamID, host)
	if err == nil && tag.RowsAffected() == 0 {
		return cp.ErrNotFound
	}
	return err
}

func (s *Store) NoticeNetworkGrant(ctx context.Context, of cp.NetworkTarget, host string) (bool, error) {
	tag, err := s.pool.Exec(ctx, "UPDATE network_grants SET noticed = true WHERE NOT noticed AND "+oneGrant, of.BlueprintID, of.TeamID, host)
	return tag.RowsAffected() == 1, err
}

func (s *Store) SweepNetworkGrants(ctx context.Context, now time.Time) ([]cp.NetworkGrant, error) {
	rows, err := s.pool.Query(ctx, "DELETE FROM network_grants WHERE expires_at <= $1 RETURNING "+networkGrantCols, now)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanNetworkGrant)
}

func (s *Store) RecordSandboxBlocks(ctx context.Context, blocks []cp.SandboxBlock, since time.Time, max int) error {
	return s.inTx(ctx, func(tx pgx.Tx) error {
		for _, b := range blocks {
			// A trava segura a sandbox: apagada no meio, a chave estrangeira falharia.
			if _, err := tx.Exec(ctx, `INSERT INTO sandbox_network_blocks (sandbox_id, host, cause, count, last_at)
				SELECT id, $2, $3, $4, $5 FROM sandboxes WHERE id = $1 FOR KEY SHARE
				ON CONFLICT (sandbox_id, host) DO UPDATE SET count = sandbox_network_blocks.count + $4, last_at = greatest(sandbox_network_blocks.last_at, $5),
				cause = CASE WHEN $5 >= sandbox_network_blocks.last_at THEN $3 ELSE sandbox_network_blocks.cause END`,
				b.SandboxID, b.Host, b.Cause, b.Count, b.LastAt); err != nil {
				return err
			}
		}
		_, err := tx.Exec(ctx, `DELETE FROM sandbox_network_blocks b USING
			(SELECT sandbox_id, host, row_number() OVER (PARTITION BY sandbox_id ORDER BY last_at DESC, host) AS n FROM sandbox_network_blocks) o
			WHERE b.sandbox_id = o.sandbox_id AND b.host = o.host AND (o.n > $1 OR b.last_at < $2)`, max, since)
		return err
	})
}

func (s *Store) SandboxBlocks(ctx context.Context, sandboxID string) ([]cp.SandboxBlock, error) {
	rows, err := s.pool.Query(ctx, "SELECT sandbox_id, host, cause, count, last_at FROM sandbox_network_blocks WHERE sandbox_id = $1 ORDER BY last_at DESC, host", sandboxID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[cp.SandboxBlock])
}

func (s *Store) BlockedBlueprints(ctx context.Context) (map[string][]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT b.host, array_agg(DISTINCT s.blueprint ORDER BY s.blueprint)
		FROM sandbox_network_blocks b JOIN sandboxes s ON s.id = b.sandbox_id WHERE b.cause = 'organization' GROUP BY b.host`)
	if err != nil {
		return nil, err
	}
	out := map[string][]string{}
	var host string
	var blueprints []string
	_, err = pgx.ForEachRow(rows, []any{&host, &blueprints}, func() error {
		out[host] = append([]string{}, blueprints...)
		return nil
	})
	return out, err
}
