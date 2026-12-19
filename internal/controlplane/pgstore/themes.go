package pgstore

import (
	"context"

	"github.com/jackc/pgx/v5"

	cp "remote-agents/internal/controlplane"
)

const themeColumns = "id, name, title, version, product_name, manifest, active, created_by, created_at"

func scanTheme(row pgx.Row) (cp.Theme, error) {
	var t cp.Theme
	err := row.Scan(&t.ID, &t.Name, &t.Title, &t.Version, &t.ProductName, &t.Manifest, &t.Active, &t.CreatedBy, &t.CreatedAt)
	return t, mapErr(err)
}

func (s *Store) CreateTheme(ctx context.Context, t cp.Theme) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO themes (id, name, title, version, product_name, manifest, created_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7)`, t.ID, t.Name, t.Title, t.Version, t.ProductName, t.Manifest, t.CreatedBy)
	return mapErr(err)
}

func (s *Store) GetTheme(ctx context.Context, id string) (cp.Theme, error) {
	return scanTheme(s.pool.QueryRow(ctx, "SELECT "+themeColumns+" FROM themes WHERE id = $1", id))
}

func (s *Store) ActiveTheme(ctx context.Context) (cp.Theme, error) {
	return scanTheme(s.pool.QueryRow(ctx, "SELECT "+themeColumns+" FROM themes WHERE active"))
}

func (s *Store) ListThemes(ctx context.Context) ([]cp.Theme, error) {
	rows, err := s.pool.Query(ctx, "SELECT "+themeColumns+" FROM themes ORDER BY created_at DESC, id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []cp.Theme{}
	for rows.Next() {
		t, err := scanTheme(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Store) ActivateTheme(ctx context.Context, id string) error {
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "UPDATE themes SET active = false WHERE active"); err != nil {
			return err
		}
		if id == "" {
			return nil
		}
		tag, err := tx.Exec(ctx, "UPDATE themes SET active = true WHERE id = $1", id)
		if err == nil && tag.RowsAffected() == 0 {
			return cp.ErrNotFound
		}
		return err
	})
	return mapErr(err)
}

func (s *Store) DeleteTheme(ctx context.Context, id string) error {
	tag, err := s.pool.Exec(ctx, "DELETE FROM themes WHERE id = $1 AND NOT active", id)
	if err != nil || tag.RowsAffected() > 0 {
		return mapErr(err)
	}
	if _, err := s.GetTheme(ctx, id); err != nil {
		return err
	}
	return cp.ErrConflict
}
