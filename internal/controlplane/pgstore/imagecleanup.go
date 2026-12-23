package pgstore

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	cp "remote-agents/internal/controlplane"
)

const cleanupCols = "mode, last_run_at, last_error, compact_hour, time_zone, compact_at, stopped_at, compacted_at, compact_error, pending, pending_bytes, probe, compact_doubt, compact_tries"

func scanCleanup(row pgx.Row) (c cp.ImageCleanup, err error) {
	err = row.Scan(&c.Mode, &c.LastRunAt, &c.LastError, &c.CompactHour, &c.TimeZone, &c.CompactAt, &c.StoppedAt, &c.CompactedAt, &c.CompactError, &c.Pending, &c.PendingBytes, &c.Probe, &c.CompactDoubt, &c.CompactTries)
	return c, err
}

func (s *Store) ImageCleanup(ctx context.Context) (cp.ImageCleanup, error) {
	return scanCleanup(s.pool.QueryRow(ctx, "SELECT "+cleanupCols+" FROM image_cleanup"))
}

func (s *Store) UpdateImageCleanup(ctx context.Context, change func(*cp.ImageCleanup) error) (out cp.ImageCleanup, err error) {
	err = s.inTx(ctx, func(tx pgx.Tx) error {
		c, err := scanCleanup(tx.QueryRow(ctx, "SELECT "+cleanupCols+" FROM image_cleanup FOR UPDATE"))
		if err != nil {
			return err
		}
		if err := change(&c); err != nil {
			return err
		}
		out = c
		_, err = tx.Exec(ctx, `UPDATE image_cleanup SET mode = $1, last_run_at = $2, last_error = $3, compact_hour = $4, time_zone = $5, compact_at = $6,
			stopped_at = $7, compacted_at = $8, compact_error = $9, pending = $10, pending_bytes = $11, probe = $12, compact_doubt = $13, compact_tries = $14`,
			c.Mode, c.LastRunAt, c.LastError, c.CompactHour, c.TimeZone, c.CompactAt, c.StoppedAt, c.CompactedAt, c.CompactError, c.Pending, c.PendingBytes, c.Probe, c.CompactDoubt, c.CompactTries)
		return err
	})
	return out, err
}

func (s *Store) ImageLeftovers(ctx context.Context) ([]cp.ImageLeftover, error) {
	rows, err := s.pool.Query(ctx, `SELECT ref, digest, bytes, layer, first_seen, last_seen FROM image_leftovers ORDER BY ref COLLATE "C"`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (l cp.ImageLeftover, err error) {
		err = row.Scan(&l.Ref, &l.Digest, &l.Bytes, &l.Layer, &l.FirstSeen, &l.LastSeen)
		return l, err
	})
}

func (s *Store) SyncImageLeftovers(ctx context.Context, found []cp.ImageLeftover, at time.Time) error {
	return s.inTx(ctx, func(tx pgx.Tx) error {
		batch, refs := &pgx.Batch{}, []string{}
		for _, l := range found {
			refs = append(refs, l.Ref)
			batch.Queue(`INSERT INTO image_leftovers AS old (ref, digest, bytes, layer, first_seen, last_seen) VALUES ($1, $2, $3, $4, $5, $5)
				ON CONFLICT (ref) DO UPDATE SET digest = $2, bytes = $3, layer = $4, last_seen = $5,
					first_seen = CASE WHEN old.digest = $2 THEN old.first_seen ELSE $5 END`, l.Ref, l.Digest, l.Bytes, l.Layer, at)
		}
		batch.Queue("DELETE FROM image_leftovers WHERE ref <> ALL ($1)", refs)
		return tx.SendBatch(ctx, batch).Close()
	})
}

func (s *Store) DeleteImageLeftover(ctx context.Context, ref string) error {
	_, err := s.pool.Exec(ctx, "DELETE FROM image_leftovers WHERE ref = $1", ref)
	return err
}
