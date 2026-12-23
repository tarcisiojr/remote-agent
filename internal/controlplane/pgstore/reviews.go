package pgstore

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	cp "remote-agents/internal/controlplane"
)

// SetTriggerReview liga, muda ou desliga o revisor do gatilho.
func (s *Store) SetTriggerReview(ctx context.Context, id string, r *cp.TriggerReview) error {
	return s.changeOne(ctx, "UPDATE triggers SET review = $2 WHERE id = $1", id, r)
}

const reviewCols = "id, repo, iid, trigger_id, state, head, reviewed, sandbox_id, deadline, created_at, updated_at, version, data"

// PutReview grava a revisão se ninguém a mudou desde que foi lida.
func (s *Store) PutReview(ctx context.Context, r cp.Review) (int, error) {
	args := []any{r.ID, r.TriggerID, r.State, r.Head, r.Reviewed, r.SandboxID, r.Deadline, r.ReviewData, r.Version}
	if r.Version == 0 {
		_, err := s.pool.Exec(ctx, `INSERT INTO reviews (id, trigger_id, state, head, reviewed, sandbox_id, deadline, data, version, repo, iid)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9::integer + 1, $10, $11)`, append(args, r.Repo, r.IID)...)
		if missingParent(err) {
			return 0, cp.ErrNotFound
		}
		return 1, mapErr(err)
	}
	tag, err := s.pool.Exec(ctx, `UPDATE reviews SET trigger_id = $2, state = $3, head = $4, reviewed = $5, sandbox_id = $6, deadline = $7, data = $8,
		version = version + 1, updated_at = now() WHERE id = $1 AND version = $9`, args...)
	switch {
	case missingParent(err):
		return 0, cp.ErrNotFound
	case err != nil:
		return 0, mapErr(err)
	case tag.RowsAffected() == 1:
		return r.Version + 1, nil
	}
	if _, err := s.GetReview(ctx, r.ID); err != nil {
		return 0, err
	}
	return 0, cp.ErrConflict
}

// missingParent diz se o gatilho, ou a tarefa, de que a linha depende foi apagado.
func missingParent(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.SQLState() == "23503"
}

func (s *Store) reviews(ctx context.Context, where string, args ...any) ([]cp.Review, error) {
	rows, err := s.pool.Query(ctx, "SELECT "+reviewCols+" FROM reviews WHERE "+where, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (cp.Review, error) {
		var r cp.Review
		err := row.Scan(&r.ID, &r.Repo, &r.IID, &r.TriggerID, &r.State, &r.Head, &r.Reviewed, &r.SandboxID, &r.Deadline, &r.CreatedAt, &r.UpdatedAt, &r.Version, &r.ReviewData)
		return r, err
	})
}

func (s *Store) oneReview(ctx context.Context, where string, args ...any) (cp.Review, error) {
	list, err := s.reviews(ctx, where, args...)
	if err == nil && len(list) == 0 {
		err = cp.ErrNotFound
	}
	if err != nil {
		return cp.Review{}, err
	}
	return list[0], nil
}

// FindReview acha a revisão de um MR.
func (s *Store) FindReview(ctx context.Context, repo string, iid int) (cp.Review, error) {
	return s.oneReview(ctx, "repo = $1 AND iid = $2", repo, iid)
}

// GetReview devolve uma revisão.
func (s *Store) GetReview(ctx context.Context, id string) (cp.Review, error) {
	return s.oneReview(ctx, "id = $1", id)
}

// OpenReviews traz as que não terminaram.
func (s *Store) OpenReviews(ctx context.Context) ([]cp.Review, error) {
	return s.reviews(ctx, "state NOT IN ('done', 'failed') ORDER BY created_at, id")
}

// TriggerReviews traz as de um gatilho.
func (s *Store) TriggerReviews(ctx context.Context, triggerID string, since time.Time, limit int) ([]cp.Review, error) {
	return s.reviews(ctx, "trigger_id = $1 AND updated_at > $2 ORDER BY updated_at DESC, id LIMIT $3", triggerID, since, limit)
}
