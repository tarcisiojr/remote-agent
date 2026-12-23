package pgstore

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	cp "remote-agents/internal/controlplane"
)

const networkListCols = "target_id, hosts, revision, updated_by, updated_at"

func scanNetworkList(row pgx.Row) (l cp.NetworkList, err error) {
	err = row.Scan(&l.BlueprintID, &l.Hosts, &l.Revision, &l.UpdatedBy, &l.UpdatedAt)
	return l, err
}

func (s *Store) NetworkList(ctx context.Context, blueprintID string) (*cp.NetworkList, error) {
	l, err := scanNetworkList(s.pool.QueryRow(ctx, "SELECT "+networkListCols+" FROM network_lists WHERE scope = 'blueprint' AND target_id = $1", blueprintID))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return &l, err
}

func (s *Store) NetworkLists(ctx context.Context) ([]cp.NetworkList, error) {
	rows, err := s.pool.Query(ctx, "SELECT "+networkListCols+" FROM network_lists WHERE scope = 'blueprint'")
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (cp.NetworkList, error) { return scanNetworkList(row) })
}

func (s *Store) PutNetworkList(ctx context.Context, l cp.NetworkList) (saved cp.NetworkList, err error) {
	hosts := append([]string{}, l.Hosts...) // nil seria NULL
	err = s.inTx(ctx, func(tx pgx.Tx) error {
		var row pgx.Row
		if l.Revision == 0 {
			if !l.Catalog {
				// A trava segura o blueprint: apagado no meio, a lista ficaria sem dono.
				var one int
				if err := tx.QueryRow(ctx, "SELECT 1 FROM blueprints WHERE id = $1 FOR KEY SHARE", l.BlueprintID).Scan(&one); err != nil {
					return err
				}
			}
			row = tx.QueryRow(ctx, `INSERT INTO network_lists (scope, target_id, hosts, updated_by, updated_at) VALUES ('blueprint', $1, $2, $3, $4)
				ON CONFLICT DO NOTHING RETURNING `+networkListCols, l.BlueprintID, hosts, l.UpdatedBy, l.UpdatedAt)
		} else {
			row = tx.QueryRow(ctx, `UPDATE network_lists SET hosts = $2, updated_by = $3, updated_at = $4, revision = DEFAULT
				WHERE scope = 'blueprint' AND target_id = $1 AND revision = $5 RETURNING `+networkListCols, l.BlueprintID, hosts, l.UpdatedBy, l.UpdatedAt, l.Revision)
		}
		var err error
		if saved, err = scanNetworkList(row); errors.Is(err, pgx.ErrNoRows) {
			return cp.ErrConflict
		}
		return err
	})
	return saved, mapErr(err)
}

func (s *Store) DeleteNetworkList(ctx context.Context, blueprintID string, revision int) error {
	tag, err := s.pool.Exec(ctx, "DELETE FROM network_lists WHERE scope = 'blueprint' AND target_id = $1 AND revision = $2", blueprintID, revision)
	if err == nil && tag.RowsAffected() == 0 {
		return cp.ErrConflict
	}
	return err
}

func (s *Store) NetworkNarrowed(ctx context.Context, now time.Time) (narrowed bool, err error) {
	err = s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM network_lists) OR EXISTS (SELECT 1 FROM sandboxes WHERE network_limit IS NOT NULL)
		OR EXISTS (SELECT 1 FROM network_grants WHERE expires_at IS NULL OR expires_at > $1)`, now).Scan(&narrowed)
	return narrowed, err
}

func (s *Store) NetworkIdentity(ctx context.Context) (cp.NetworkIdentity, error) {
	i := cp.NetworkIdentity{State: cp.IdentityUnknown}
	err := s.pool.QueryRow(ctx, "SELECT state, checked_at FROM network_identity").Scan(&i.State, &i.CheckedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		err = nil
	}
	return i, err
}

func (s *Store) SetNetworkIdentity(ctx context.Context, i cp.NetworkIdentity) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO network_identity (state, checked_at) VALUES ($1, $2)
		ON CONFLICT (only_row) DO UPDATE SET state = $1, checked_at = $2`, i.State, i.CheckedAt)
	return err
}

// DeleteBlueprint apaga também a rede dele. As sandboxes que ainda existirem ficam com a
// lista como limite: sem isso, passariam aos destinos da organização.
func (s *Store) DeleteBlueprint(ctx context.Context, id string) error {
	return s.inTx(ctx, func(tx pgx.Tx) error {
		var workspace string // o de agora: uma atualização pode tê-lo trocado neste instante
		err := tx.QueryRow(ctx, "DELETE FROM blueprints WHERE id = $1 RETURNING template_volume", id).Scan(&workspace)
		if errors.Is(err, pgx.ErrNoRows) {
			return cp.ErrNotFound
		}
		if err != nil {
			return err
		}
		if err := addOldWorkspace(ctx, tx, workspace, time.Now().UTC()); err != nil {
			return err
		}
		if err := dropUpkeep(ctx, tx, id); err != nil {
			return err
		}
		// Os pedidos primeiro: uma aprovação em curso segura o dela, e a liberação que ela
		// grava é apagada em seguida.
		for _, table := range []string{"network_requests", "network_grants"} {
			if _, err := tx.Exec(ctx, "DELETE FROM "+table+" WHERE blueprint_id = $1", id); err != nil {
				return err
			}
		}
		var hosts []string
		err = tx.QueryRow(ctx, "DELETE FROM network_lists WHERE scope = 'blueprint' AND target_id = $1 RETURNING hosts", id).Scan(&hosts)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		rows, err := tx.Query(ctx, "SELECT "+sandboxCols+" FROM sandboxes WHERE blueprint = $1 ORDER BY id FOR UPDATE", id)
		if err != nil {
			return err
		}
		left, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (cp.Sandbox, error) { return scanSandbox(row) })
		if err != nil {
			return err
		}
		rows, err = tx.Query(ctx, "SELECT "+networkGrantCols+" FROM network_grants WHERE team_id IN (SELECT team_id FROM sandboxes WHERE blueprint = $1)", id)
		if err != nil {
			return err
		}
		grants, err := pgx.CollectRows(rows, scanNetworkGrant)
		if err != nil {
			return err
		}
		for _, sb := range left {
			limit := cp.LimitWithoutBlueprint(sb, hosts, grants)
			if _, err := tx.Exec(ctx, "UPDATE sandboxes SET network_limit = $2, network_limit_exact = $3 WHERE id = $1", sb.ID, limit.Hosts, limit.Exact); err != nil {
				return err
			}
		}
		return nil
	})
}

// createNetworkList dá ao blueprint que nasce a lista dele, na mesma transação.
func createNetworkList(ctx context.Context, tx pgx.Tx, b cp.Blueprint) error {
	if b.Network == nil {
		return nil
	}
	_, err := tx.Exec(ctx, "INSERT INTO network_lists (scope, target_id, hosts, updated_by) VALUES ('blueprint', $1, $2, $3)", b.ID, b.Network, b.CreatedBy)
	return mapErr(err)
}
