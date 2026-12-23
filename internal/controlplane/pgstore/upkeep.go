package pgstore

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	cp "remote-agents/internal/controlplane"
)

const upkeepCols = `blueprint_id, test, refresh, cron, time_zone, next_run_at, on_fix, coalesce(responsible_id::text, ''),
	approved_source, repo_url, repo_branch, connection_id, paused_reason, updated_at`

func (s *Store) upkeep(ctx context.Context, rest string, args ...any) ([]cp.Upkeep, error) {
	rows, err := s.pool.Query(ctx, "SELECT "+upkeepCols+" FROM blueprint_upkeep "+rest, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (u cp.Upkeep, err error) {
		return u, row.Scan(&u.BlueprintID, &u.Test, &u.Refresh, &u.Cron, &u.TimeZone, &u.NextRunAt, &u.OnFix, &u.ResponsibleID,
			&u.Approved, &u.RepoURL, &u.RepoBranch, &u.ConnectionID, &u.PausedReason, &u.UpdatedAt)
	})
}

func (s *Store) Upkeep(ctx context.Context, blueprintID string) (cp.Upkeep, error) {
	list, err := s.upkeep(ctx, "WHERE blueprint_id = $1", blueprintID)
	if err != nil || len(list) == 0 {
		return cp.Upkeep{BlueprintID: blueprintID}, err
	}
	return list[0], nil
}

func (s *Store) ListUpkeep(ctx context.Context) ([]cp.Upkeep, error) {
	return s.upkeep(ctx, "ORDER BY next_run_at NULLS LAST, blueprint_id")
}

func (s *Store) SaveUpkeep(ctx context.Context, u cp.Upkeep) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO blueprint_upkeep (blueprint_id, test, refresh, cron, time_zone, next_run_at, on_fix, responsible_id,
			approved_source, repo_url, repo_branch, connection_id, paused_reason, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, nullif($8, '')::uuid, $9, $10, $11, $12, $13, $14)
		ON CONFLICT (blueprint_id) DO UPDATE SET test = $2, refresh = $3, cron = $4, time_zone = $5, next_run_at = $6, on_fix = $7,
			responsible_id = nullif($8, '')::uuid, approved_source = $9, repo_url = $10, repo_branch = $11, connection_id = $12, paused_reason = $13, updated_at = $14`,
		u.BlueprintID, u.Test, u.Refresh, u.Cron, u.TimeZone, u.NextRunAt, u.OnFix, u.ResponsibleID,
		u.Approved, u.RepoURL, u.RepoBranch, u.ConnectionID, u.PausedReason, u.UpdatedAt)
	return mapErr(err)
}

func (s *Store) AdvanceUpkeep(ctx context.Context, blueprintID string, from *time.Time, next time.Time) (bool, error) {
	tag, err := s.pool.Exec(ctx, "UPDATE blueprint_upkeep SET next_run_at = $3 WHERE blueprint_id = $1 AND next_run_at IS NOT DISTINCT FROM $2::timestamptz AND refresh AND paused_reason = ''",
		blueprintID, from, next)
	return err == nil && tag.RowsAffected() > 0, err
}

func (s *Store) PauseUpkeep(ctx context.Context, blueprintID, reason string) (bool, error) {
	tag, err := s.pool.Exec(ctx, "UPDATE blueprint_upkeep SET paused_reason = $2 WHERE blueprint_id = $1 AND refresh AND paused_reason = ''", blueprintID, reason)
	return err == nil && tag.RowsAffected() > 0, err
}

func (s *Store) StartRun(ctx context.Context, r cp.BlueprintRun, v *cp.BlueprintVersion) error {
	return s.inTx(ctx, func(tx pgx.Tx) error {
		if v != nil {
			if err := createVersion(ctx, tx, *v); err != nil {
				return err
			}
		}
		_, err := tx.Exec(ctx, `INSERT INTO blueprint_runs (id, blueprint_id, kind, reason, fix_digest, state, state_at, version, responsible_id, created_at, repo_url, repo_branch, connection_id)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $7, $10, $11, $12)`,
			r.ID, r.BlueprintID, r.Kind, r.Reason, r.FixDigest, r.State, r.CreatedAt, r.Version, r.ResponsibleID, r.RepoURL, r.RepoBranch, r.ConnectionID)
		return mapErr(err)
	})
}

func (s *Store) MoveRun(ctx context.Context, r cp.BlueprintRun, from string) (bool, error) {
	tag, err := s.pool.Exec(ctx, `UPDATE blueprint_runs SET state = $3, state_at = $4, sandbox_id = $5, attempts = $6, started_at = $7, error = $8
		WHERE id = $1 AND state = $2 AND finished_at IS NULL`, r.ID, from, r.State, r.StateAt, r.SandboxID, r.Attempts, r.StartedAt, r.Error)
	return err == nil && tag.RowsAffected() > 0, err
}

func (s *Store) FinishRun(ctx context.Context, r cp.BlueprintRun, end cp.RunEnd) (finished bool, err error) {
	err = s.inTx(ctx, func(tx pgx.Tx) error {
		finished = false
		tag, err := tx.Exec(ctx, `UPDATE blueprint_runs SET state = $2, state_at = $3, finished_at = $3, commit_sha = $4, error = $5, log = $6
			WHERE id = $1 AND finished_at IS NULL`, r.ID, r.State, r.FinishedAt, r.Commit, r.Error, r.Log)
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		if end.Version != "" {
			if _, err := tx.Exec(ctx, `UPDATE blueprint_versions SET status = $3, log = log || $4
				WHERE blueprint_id = $1 AND version = $2 AND status IN ($5, $6, $7)`,
				r.BlueprintID, r.Version, end.Version, end.Note, cp.VersionBuilding, cp.VersionScanning, cp.VersionTesting); err != nil {
				return err
			}
		}
		if end.Approved != "" {
			if _, err := tx.Exec(ctx, "UPDATE blueprint_upkeep SET approved_source = $3 WHERE blueprint_id = $1 AND responsible_id::text = $2",
				r.BlueprintID, r.ResponsibleID, end.Approved); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `DELETE FROM blueprint_runs WHERE blueprint_id = $1 AND finished_at IS NOT NULL AND id NOT IN
			(SELECT id FROM blueprint_runs WHERE blueprint_id = $1 AND finished_at IS NOT NULL ORDER BY created_at DESC, id DESC LIMIT $2)`,
			r.BlueprintID, cp.RunsKept); err != nil {
			return err
		}
		finished = true
		return s.emit(ctx, tx, end.Facts)
	})
	return finished && err == nil, err
}

func (s *Store) runs(ctx context.Context, log, rest string, args ...any) ([]cp.BlueprintRun, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, blueprint_id, kind, reason, fix_digest, state, state_at, version, responsible_id, repo_url, repo_branch, connection_id, sandbox_id, attempts,
		commit_sha, error, `+log+`, created_at, started_at, finished_at FROM blueprint_runs WHERE `+rest, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (r cp.BlueprintRun, err error) {
		return r, row.Scan(&r.ID, &r.BlueprintID, &r.Kind, &r.Reason, &r.FixDigest, &r.State, &r.StateAt, &r.Version, &r.ResponsibleID, &r.RepoURL, &r.RepoBranch, &r.ConnectionID, &r.SandboxID, &r.Attempts,
			&r.Commit, &r.Error, &r.Log, &r.CreatedAt, &r.StartedAt, &r.FinishedAt)
	})
}

func (s *Store) ActiveRuns(ctx context.Context) ([]cp.BlueprintRun, error) {
	return s.runs(ctx, "''", "finished_at IS NULL ORDER BY created_at, id")
}

func (s *Store) ListRuns(ctx context.Context, blueprintID string) ([]cp.BlueprintRun, error) {
	return s.runs(ctx, "''", "blueprint_id = $1 ORDER BY created_at DESC, id DESC", blueprintID)
}

func (s *Store) GetRun(ctx context.Context, blueprintID, id string) (cp.BlueprintRun, error) {
	list, err := s.runs(ctx, "log", "blueprint_id = $1 AND id = $2", blueprintID, id)
	if err == nil && len(list) == 0 {
		err = cp.ErrNotFound
	}
	if err != nil {
		return cp.BlueprintRun{}, err
	}
	return list[0], nil
}

func (s *Store) UntestedVersions(ctx context.Context) ([]cp.BlueprintVersion, error) {
	return s.versions(ctx, "SELECT "+versionCols("''")+` FROM blueprint_versions v WHERE status = $1
		AND NOT EXISTS (SELECT 1 FROM blueprint_runs r WHERE r.blueprint_id = v.blueprint_id AND r.finished_at IS NULL) ORDER BY blueprint_id, version`, cp.VersionTesting)
}

func (s *Store) RejectedBlueprints(ctx context.Context) ([]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT blueprint_id FROM blueprint_versions v WHERE status = $1
		AND NOT EXISTS (SELECT 1 FROM blueprint_versions n WHERE n.blueprint_id = v.blueprint_id AND n.version > v.version) ORDER BY blueprint_id`, cp.VersionRejected)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// dropUpkeep apaga a manutenção e o histórico do blueprint que sai.
func dropUpkeep(ctx context.Context, tx pgx.Tx, blueprintID string) error {
	_, err := tx.Exec(ctx, "DELETE FROM blueprint_upkeep WHERE blueprint_id = $1", blueprintID)
	_, runs := tx.Exec(ctx, "DELETE FROM blueprint_runs WHERE blueprint_id = $1", blueprintID)
	return errors.Join(err, runs)
}
