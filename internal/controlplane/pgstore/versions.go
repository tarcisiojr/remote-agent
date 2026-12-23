package pgstore

import (
	"context"

	"github.com/jackc/pgx/v5/pgconn"

	cp "remote-agents/internal/controlplane"
)

func (s *Store) CreateBlueprintVersion(ctx context.Context, v cp.BlueprintVersion) error {
	return createVersion(ctx, s.pool, v)
}

// execer é a conexão ou uma transação.
type execer interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

func createVersion(ctx context.Context, db execer, v cp.BlueprintVersion) error {
	_, err := db.Exec(ctx, `INSERT INTO blueprint_versions
		(blueprint_id, version, devcontainer, dockerfile, image, status, log, author, digest, signature, adoptable, needs_test, automatic, workspace)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)`,
		v.BlueprintID, v.Version, v.Devcontainer, v.Dockerfile, v.Image, v.Status, v.Log, v.Author, v.Proof.Digest, v.Proof.Signature, v.Proof.Adoptable, v.NeedsTest, v.Automatic, v.Workspace)
	return mapErr(err)
}

// versionCols são as colunas que versions lê; log é a da saída, ou um texto vazio.
func versionCols(log string) string {
	return "blueprint_id, version, devcontainer, dockerfile, image, status, " + log + ", author, created_at, digest, signature, adoptable, needs_test, automatic, workspace"
}

func (s *Store) ListBlueprintVersions(ctx context.Context, blueprintID string) ([]cp.BlueprintVersion, error) {
	return s.versions(ctx, "SELECT "+versionCols("''")+" FROM blueprint_versions WHERE blueprint_id = $1 ORDER BY version DESC", blueprintID)
}

func (s *Store) BlueprintVersionLog(ctx context.Context, blueprintID string, version int) (log string, err error) {
	err = s.pool.QueryRow(ctx, "SELECT coalesce((SELECT log FROM blueprint_versions WHERE blueprint_id = $1 AND version = $2), '')", blueprintID, version).Scan(&log)
	return log, err
}

func (s *Store) ReadyBlueprintVersions(ctx context.Context) ([]cp.BlueprintVersion, error) {
	return s.versions(ctx, "SELECT DISTINCT ON (blueprint_id) "+versionCols("''")+" FROM blueprint_versions WHERE status = $1 ORDER BY blueprint_id, version DESC", cp.VersionReady)
}

func (s *Store) ImageVersions(ctx context.Context) ([]cp.BlueprintVersion, error) {
	return s.versions(ctx, "SELECT "+versionCols("''")+" FROM blueprint_versions WHERE image <> '' ORDER BY blueprint_id, version DESC")
}

func (s *Store) SetBlueprintProof(ctx context.Context, blueprintID string, version int, p cp.ImageProof) error {
	sql, args := "UPDATE blueprints SET digest = $2, signature = $3, adoptable = $4 WHERE id = $1", []any{blueprintID, p.Digest, p.Signature, p.Adoptable}
	if version > 0 {
		sql, args = "UPDATE blueprint_versions SET digest = $2, signature = $3, adoptable = $4 WHERE blueprint_id = $1 AND version = $5", append(args, version)
	}
	tag, err := s.pool.Exec(ctx, sql, args...)
	if err == nil && tag.RowsAffected() == 0 {
		return cp.ErrNotFound
	}
	return err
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
			&v.Author, &v.CreatedAt, &v.Proof.Digest, &v.Proof.Signature, &v.Proof.Adoptable, &v.NeedsTest, &v.Automatic, &v.Workspace); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func (s *Store) SaveBuild(ctx context.Context, v cp.BlueprintVersion) (bool, error) {
	tag, err := s.pool.Exec(ctx, `UPDATE blueprint_versions SET status = $4, log = $5, digest = $6, signature = $7, adoptable = $8
		WHERE blueprint_id = $1 AND version = $2 AND image = $3 AND status = $9`,
		v.BlueprintID, v.Version, v.Image, v.Status, v.Log, v.Proof.Digest, v.Proof.Signature, v.Proof.Adoptable, cp.VersionBuilding)
	return err == nil && tag.RowsAffected() > 0, err
}

func (s *Store) DeleteAutomaticVersions(ctx context.Context, blueprintID string, versions []int) error {
	_, err := s.pool.Exec(ctx, "DELETE FROM blueprint_versions WHERE blueprint_id = $1 AND version = ANY($2) AND automatic", blueprintID, versions)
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
