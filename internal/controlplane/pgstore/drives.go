package pgstore

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	cp "remote-agents/internal/controlplane"
)

const (
	driveCols = "id, sandbox_id, session, share_id, user_id::text, created_at, expires_at, typed_at, ended_at, reason"
	// driveMatch é o cp.DriveFilter sobre os que ainda não acabaram.
	driveMatch = "ended_at IS NULL AND ($1 = '' OR id = $1) AND ($2 = '' OR sandbox_id = $2) AND ($3 = '' OR share_id = $3)"
)

func collectDrives(rows pgx.Rows, err error) ([]cp.SessionDrive, error) {
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[cp.SessionDrive])
}

// PutSessionDrive dá o controle, ou troca o prazo do que o mesmo convite já tem.
func (s *Store) PutSessionDrive(ctx context.Context, d cp.SessionDrive) (cp.SessionDrive, error) {
	rows, err := s.pool.Query(ctx, `INSERT INTO session_drives (id, sandbox_id, session, share_id, user_id, created_at, expires_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		ON CONFLICT (sandbox_id) WHERE ended_at IS NULL DO UPDATE SET expires_at = excluded.expires_at
			WHERE session_drives.share_id = excluded.share_id
		RETURNING `+driveCols, d.ID, d.SandboxID, d.Session, d.ShareID, d.UserID, d.CreatedAt, d.ExpiresAt)
	if err != nil {
		return cp.SessionDrive{}, mapErr(err)
	}
	out, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[cp.SessionDrive])
	if errors.Is(err, pgx.ErrNoRows) { // o que já existe é de outro convite
		return cp.SessionDrive{}, cp.ErrConflict
	}
	if e, ok := errors.AsType[*pgconn.PgError](err); ok && e.ConstraintName == "session_drives_sandbox_id_fkey" {
		return cp.SessionDrive{}, cp.ErrNotFound
	}
	return out, mapErr(err)
}

// SessionDrives traz os controles que ainda não acabaram.
func (s *Store) SessionDrives(ctx context.Context, f cp.DriveFilter) ([]cp.SessionDrive, error) {
	return collectDrives(s.pool.Query(ctx, "SELECT "+driveCols+" FROM session_drives WHERE "+driveMatch+" ORDER BY created_at, id", f.ID, f.SandboxID, f.ShareID))
}

// MarkDriveTyped anota a primeira tecla.
func (s *Store) MarkDriveTyped(ctx context.Context, id string, at time.Time) error {
	tag, err := s.pool.Exec(ctx, "UPDATE session_drives SET typed_at = coalesce(typed_at, $2) WHERE id = $1 AND ended_at IS NULL", id, at)
	if err == nil && tag.RowsAffected() == 0 {
		return cp.ErrNotFound
	}
	return err
}

// EndSessionDrives encerra os controles escolhidos.
func (s *Store) EndSessionDrives(ctx context.Context, f cp.DriveFilter, at time.Time, reason string) ([]cp.SessionDrive, error) {
	return collectDrives(s.pool.Query(ctx, "UPDATE session_drives SET ended_at = $4, reason = $5 WHERE "+driveMatch+" RETURNING "+driveCols, f.ID, f.SandboxID, f.ShareID, at, reason))
}

// SandboxDrivers são as pessoas que já digitaram na sandbox.
func (s *Store) SandboxDrivers(ctx context.Context, sandboxID string) ([]cp.User, error) {
	rows, err := s.pool.Query(ctx, `SELECT u.id::text, u.name, u.email FROM session_drives d JOIN users u ON u.id = d.user_id
		WHERE d.sandbox_id = $1 AND d.typed_at IS NOT NULL GROUP BY u.id ORDER BY min(d.typed_at), u.id`, sandboxID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (cp.User, error) {
		var u cp.User
		err := row.Scan(&u.ID, &u.Name, &u.Email)
		return u, err
	})
}

// CopySandboxDrivers leva o registro de quem digitou para a sandbox que continua o trabalho.
func (s *Store) CopySandboxDrivers(ctx context.Context, from, to string, at time.Time) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO session_drives (id, sandbox_id, session, share_id, user_id, created_at, expires_at, typed_at, ended_at, reason)
		SELECT 'drv-' || md5($2 || id), $2, session, share_id, user_id, created_at, expires_at, typed_at, coalesce(ended_at, $3), CASE WHEN reason = '' THEN 'sandbox trocada' ELSE reason END
		FROM session_drives WHERE sandbox_id = $1 AND typed_at IS NOT NULL
		ON CONFLICT (id) DO NOTHING`, from, to, at)
	return mapErr(err)
}
