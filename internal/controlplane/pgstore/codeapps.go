package pgstore

import (
	"context"

	"github.com/jackc/pgx/v5"

	cp "remote-agents/internal/controlplane"
)

func (s *Store) CodeApps(ctx context.Context) ([]cp.CodeApp, error) {
	rows, err := s.pool.Query(ctx, "SELECT id, provider, base_url, client_id, slug, has_key, created_at, updated_at FROM code_apps ORDER BY base_url")
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (cp.CodeApp, error) {
		var a cp.CodeApp
		err := row.Scan(&a.ID, &a.Provider, &a.BaseURL, &a.ClientID, &a.Slug, &a.HasKey, &a.CreatedAt, &a.UpdatedAt)
		return a, err
	})
}

func (s *Store) CreateCodeApp(ctx context.Context, a cp.CodeApp) error {
	_, err := s.pool.Exec(ctx, "INSERT INTO code_apps (id, provider, base_url, client_id, slug, has_key) VALUES ($1, $2, $3, $4, $5, $6)", a.ID, a.Provider, a.BaseURL, a.ClientID, a.Slug, a.HasKey)
	return mapErr(err)
}

func (s *Store) SetCodeAppSlug(ctx context.Context, id, slug string) error {
	return s.changeOne(ctx, "UPDATE code_apps SET slug = $2, updated_at = now() WHERE id = $1", id, slug)
}

func (s *Store) SetCodeAppKey(ctx context.Context, id, slug string) error {
	return s.changeOne(ctx, "UPDATE code_apps SET has_key = true, slug = $2, updated_at = now() WHERE id = $1", id, slug)
}

func (s *Store) AppRobots(ctx context.Context) ([]cp.Connection, error) {
	rows, err := s.pool.Query(ctx, "SELECT "+connectionCols+" FROM git_connections WHERE auth = 'installation' ORDER BY id")
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanConnection)
}

func (s *Store) DeleteCodeApp(ctx context.Context, id string) (conns []cp.Connection, err error) {
	err = s.inTx(ctx, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, "DELETE FROM code_apps WHERE id = $1", id)
		if err == nil && tag.RowsAffected() == 0 {
			return cp.ErrNotFound
		}
		if err != nil {
			return err
		}
		rows, err := tx.Query(ctx, "UPDATE git_connections SET reconnect = $2, updated_at = clock_timestamp() WHERE app_id = $1 RETURNING "+connectionCols, id, cp.ReconnectAppGone)
		if err != nil {
			return err
		}
		conns, err = pgx.CollectRows(rows, scanConnection)
		return err
	})
	return conns, err
}

func (s *Store) CodeAppUses(ctx context.Context) (map[string]int, error) {
	rows, err := s.pool.Query(ctx, "SELECT app_id, count(*) FROM git_connections WHERE app_id <> '' GROUP BY app_id")
	if err != nil {
		return nil, err
	}
	out := map[string]int{}
	var id string
	var n int
	_, err = pgx.ForEachRow(rows, []any{&id, &n}, func() error { out[id] = n; return nil })
	return out, err
}

func (s *Store) SetReconnect(ctx context.Context, connectionID, appID, reason string) (bool, error) {
	tag, err := s.pool.Exec(ctx, "UPDATE git_connections SET reconnect = $3, updated_at = clock_timestamp() WHERE id = $1 AND app_id = $2 AND reconnect = ''", connectionID, appID, reason)
	return tag.RowsAffected() > 0, err
}

func (s *Store) GrantInUse(ctx context.Context, appID, username string) (used bool, err error) {
	err = s.pool.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM git_connections WHERE app_id = $1 AND lower(username) = lower($2))", appID, username).Scan(&used)
	return used, err
}
