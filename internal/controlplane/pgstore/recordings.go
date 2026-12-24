package pgstore

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	cp "remote-agents/internal/controlplane"
)

const recordingCols = "id, owner_id::text, sandbox_id, sandbox_title, session, teams, session_created_at, started_at, keep_until, ended_at, end_reason, bytes, duration_ms, chunks, key"

// CreateRecording começa uma gravação.
func (s *Store) CreateRecording(ctx context.Context, r cp.Recording) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO session_recordings (id, owner_id, sandbox_id, sandbox_title, session, teams, session_created_at, started_at, keep_until, key)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`,
		r.ID, r.OwnerID, r.SandboxID, r.SandboxTitle, r.Session, append([]string{}, r.Teams...), r.SessionCreatedAt, r.StartedAt, r.KeepUntil, r.Key)
	return mapErr(err)
}

// AppendRecording guarda o próximo pedaço. A linha da gravação fica travada até o fim: um
// pedaço nunca entra numa gravação que acabou de parar.
func (s *Store) AppendRecording(ctx context.Context, id string, seq int, data []byte, bytes, durationMS int64) error {
	return s.inTx(ctx, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE session_recordings SET chunks = chunks + 1, bytes = bytes + $3, duration_ms = greatest(duration_ms, $4)
			WHERE id = $1 AND chunks = $2 AND ended_at IS NULL`, id, seq, bytes, durationMS)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return cp.ErrConflict
		}
		_, err = tx.Exec(ctx, "INSERT INTO session_recording_chunks (recording_id, seq, data) VALUES ($1, $2, $3)", id, seq, data)
		return err
	})
}

// EndRecording para a gravação.
func (s *Store) EndRecording(ctx context.Context, id string, at time.Time, why cp.RecordingEnd) (bool, error) {
	tag, err := s.pool.Exec(ctx, "UPDATE session_recordings SET ended_at = $2, end_reason = $3 WHERE id = $1 AND ended_at IS NULL", id, at, string(why))
	return tag.RowsAffected() > 0, err
}

// Recordings traz as gravações, da mais nova para a mais antiga.
func (s *Store) Recordings(ctx context.Context, f cp.RecordingFilter) ([]cp.Recording, error) {
	rows, err := s.pool.Query(ctx, "SELECT "+recordingCols+` FROM session_recordings
		WHERE ($1 = '' OR id = $1) AND ($2 = '' OR owner_id::text = $2) AND ($3 = '' OR sandbox_id = $3) AND ($4 = '' OR session = $4) AND (NOT $5 OR ended_at IS NULL)
		ORDER BY started_at DESC, id DESC`, f.ID, f.OwnerID, f.SandboxID, f.Session, f.Open)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (cp.Recording, error) {
		var r cp.Recording
		err := row.Scan(&r.ID, &r.OwnerID, &r.SandboxID, &r.SandboxTitle, &r.Session, &r.Teams, &r.SessionCreatedAt, &r.StartedAt, &r.KeepUntil,
			&r.EndedAt, &r.End, &r.Bytes, &r.DurationMS, &r.Chunks, &r.Key)
		return r, err
	})
}

// RecordingChunk traz um pedaço.
func (s *Store) RecordingChunk(ctx context.Context, id string, seq int) ([]byte, error) {
	var data []byte
	err := s.pool.QueryRow(ctx, "SELECT data FROM session_recording_chunks WHERE recording_id = $1 AND seq = $2", id, seq).Scan(&data)
	return data, mapErr(err)
}

// RecordingBytes soma o tamanho das gravações da pessoa e o de todas.
func (s *Store) RecordingBytes(ctx context.Context, ownerID string) (person, all int64, err error) {
	err = s.pool.QueryRow(ctx, "SELECT coalesce(sum(bytes) FILTER (WHERE owner_id::text = $1), 0)::bigint, coalesce(sum(bytes), 0)::bigint FROM session_recordings", ownerID).Scan(&person, &all)
	return person, all, err
}

// DeleteRecording apaga a gravação e o conteúdo.
func (s *Store) DeleteRecording(ctx context.Context, id string) (bool, error) {
	tag, err := s.pool.Exec(ctx, "DELETE FROM session_recordings WHERE id = $1", id)
	return tag.RowsAffected() > 0, err
}
