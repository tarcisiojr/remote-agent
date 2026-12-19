package pgstore

import (
	"context"

	cp "remote-agents/internal/controlplane"
)

func (s *Store) CreateBlueprintVersion(ctx context.Context, v cp.BlueprintVersion) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO blueprint_versions
		(blueprint_id, version, devcontainer, dockerfile, image, status, log, author) VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
		v.BlueprintID, v.Version, v.Devcontainer, v.Dockerfile, v.Image, v.Status, v.Log, v.Author)
	return mapErr(err)
}

func (s *Store) ListBlueprintVersions(ctx context.Context, blueprintID string) ([]cp.BlueprintVersion, error) {
	return s.versions(ctx, `SELECT blueprint_id, version, devcontainer, dockerfile, image, status, log, author, created_at
		FROM blueprint_versions WHERE blueprint_id = $1 ORDER BY version DESC`, blueprintID)
}

func (s *Store) ReadyBlueprintVersions(ctx context.Context) ([]cp.BlueprintVersion, error) {
	return s.versions(ctx, `SELECT DISTINCT ON (blueprint_id)
		blueprint_id, version, devcontainer, dockerfile, image, status, '', author, created_at
		FROM blueprint_versions WHERE status = $1 ORDER BY blueprint_id, version DESC`, cp.VersionReady)
}

func (s *Store) versions(ctx context.Context, sql string, args ...any) ([]cp.BlueprintVersion, error) {
	rows, err := s.pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []cp.BlueprintVersion{}
	for rows.Next() {
		var v cp.BlueprintVersion
		if err := rows.Scan(&v.BlueprintID, &v.Version, &v.Devcontainer, &v.Dockerfile, &v.Image, &v.Status, &v.Log,
			&v.Author, &v.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func (s *Store) UpdateBlueprintVersion(ctx context.Context, blueprintID string, version int, status, log string) error {
	tag, err := s.pool.Exec(ctx, "UPDATE blueprint_versions SET status = $3, log = $4 WHERE blueprint_id = $1 AND version = $2",
		blueprintID, version, status, log)
	if err == nil && tag.RowsAffected() == 0 {
		return cp.ErrNotFound
	}
	return err
}

func (s *Store) DeleteBlueprintVersions(ctx context.Context, blueprintID string) error {
	_, err := s.pool.Exec(ctx, "DELETE FROM blueprint_versions WHERE blueprint_id = $1", blueprintID)
	return err
}

func (s *Store) FailBuildingVersions(ctx context.Context, log string) error {
	_, err := s.pool.Exec(ctx, "UPDATE blueprint_versions SET status = $1, log = log || $2 WHERE status = $3",
		cp.VersionFailed, log, cp.VersionBuilding)
	return err
}
