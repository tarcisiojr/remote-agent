package pgstore

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	cp "remote-agents/internal/controlplane"
)

func (s *Store) SetVersionStatus(ctx context.Context, blueprintID string, version int, from, to string) (bool, error) {
	tag, err := s.pool.Exec(ctx, "UPDATE blueprint_versions SET status = $4 WHERE blueprint_id = $1 AND version = $2 AND status = $3",
		blueprintID, version, from, to)
	return err == nil && tag.RowsAffected() > 0, err
}

func (s *Store) ImageScans(ctx context.Context) ([]cp.ImageScan, error) {
	rows, err := s.pool.Query(ctx, "SELECT digest, base, requested_at, scan FROM image_scans ORDER BY digest")
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (cp.ImageScan, error) {
		var digest, base string
		var requested *time.Time
		var scan cp.ImageScan
		err := row.Scan(&digest, &base, &requested, &scan)
		scan.Digest, scan.Base, scan.RequestedAt = digest, base, requested
		return scan, err
	})
}

func (s *Store) ImageFindings(ctx context.Context, digest string) ([]cp.ImageFinding, error) {
	var out []cp.ImageFinding
	err := mapErr(s.pool.QueryRow(ctx, "SELECT coalesce((SELECT findings FROM image_scans WHERE digest = $1), '[]')", digest).Scan(&out))
	return out, err
}

func (s *Store) SaveImageScan(ctx context.Context, scan cp.ImageScan) error {
	findings := scan.Findings
	if findings == nil {
		findings = []cp.ImageFinding{}
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO image_scans (digest, base, scan, findings) VALUES ($1, $2, $3, $4)
		ON CONFLICT (digest) DO UPDATE SET base = $2, scan = $3, findings = $4, requested_at = NULL`, scan.Digest, scan.Base, scan, findings)
	return err
}

func (s *Store) RequestImageScan(ctx context.Context, digest string, at time.Time) error {
	tag, err := s.pool.Exec(ctx, "UPDATE image_scans SET requested_at = $2 WHERE digest = $1", digest, at)
	if err == nil && tag.RowsAffected() == 0 {
		return cp.ErrNotFound
	}
	return err
}

func (s *Store) DeleteImageScan(ctx context.Context, digest string) error {
	_, err := s.pool.Exec(ctx, "DELETE FROM image_scans WHERE digest = $1", digest)
	return err
}

func (s *Store) CreateImageException(ctx context.Context, e cp.ImageException) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO image_exceptions
		(id, scope, target_id, kind, vuln_id, package, reason, author, author_id, created_at, expires_at) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)`,
		e.ID, e.Scope, e.TargetID, e.Kind, e.VulnID, e.Package, e.Reason, e.Author, e.AuthorID, e.CreatedAt, e.ExpiresAt)
	return mapErr(err)
}

func (s *Store) ImageExceptions(ctx context.Context) ([]cp.ImageException, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, scope, target_id, kind, vuln_id, package, reason, author, author_id, created_at, expires_at, revoked_by, revoked_at, noticed, closed
		FROM image_exceptions ORDER BY created_at DESC, id DESC`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (e cp.ImageException, err error) {
		err = row.Scan(&e.ID, &e.Scope, &e.TargetID, &e.Kind, &e.VulnID, &e.Package, &e.Reason, &e.Author, &e.AuthorID, &e.CreatedAt, &e.ExpiresAt, &e.RevokedBy, &e.RevokedAt, &e.Noticed, &e.Closed)
		return e, err
	})
}

func (s *Store) RevokeImageException(ctx context.Context, id, by string, at time.Time) error {
	tag, err := s.pool.Exec(ctx, "UPDATE image_exceptions SET revoked_by = $2, revoked_at = $3 WHERE id = $1 AND revoked_at IS NULL AND expires_at > $3", id, by, at)
	if err == nil && tag.RowsAffected() == 0 {
		return cp.ErrNotFound
	}
	return err
}

func (s *Store) MarkImageException(ctx context.Context, id string, closed bool) (bool, error) {
	column := "noticed"
	if closed {
		column = "closed"
	}
	tag, err := s.pool.Exec(ctx, "UPDATE image_exceptions SET "+column+" = true WHERE id = $1 AND NOT "+column, id)
	return err == nil && tag.RowsAffected() > 0, err
}
