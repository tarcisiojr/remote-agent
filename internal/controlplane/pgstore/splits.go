package pgstore

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	cp "remote-agents/internal/controlplane"
)

const splitCols = "id, owner_id::text, team_id, state, held, created_at, updated_at, version, data"

// execQuerier é o pool ou uma transação.
type execQuerier interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

func putSplit(ctx context.Context, db execQuerier, s cp.Split) (int, error) {
	if s.Version == 0 {
		_, err := db.Exec(ctx, "INSERT INTO splits (id, owner_id, team_id, state, open, held, version, data) VALUES ($1, $2, $3, $4, $5, $6, 1, $7)",
			s.ID, s.OwnerID, s.TeamID, s.State, s.Open(), s.Held, s.SplitData)
		return 1, mapErr(err)
	}
	tag, err := db.Exec(ctx, `UPDATE splits SET state = $2, open = $3, held = $4, data = $5, version = version + 1, updated_at = now()
		WHERE id = $1 AND version = $6`, s.ID, s.State, s.Open(), s.Held, s.SplitData, s.Version)
	if err != nil {
		return 0, mapErr(err)
	}
	if tag.RowsAffected() == 1 {
		return s.Version + 1, nil
	}
	var there bool
	if err := db.QueryRow(ctx, "SELECT true FROM splits WHERE id = $1", s.ID).Scan(&there); err != nil {
		return 0, mapErr(err)
	}
	return 0, cp.ErrSplitChanged
}

// PutSplit grava a divisão se ninguém a mudou desde que foi lida.
func (s *Store) PutSplit(ctx context.Context, sp cp.Split) (int, error) {
	return putSplit(ctx, s.pool, sp)
}

// StartPart grava a divisão e cria a sandbox da parte. A divisão vai primeiro: quem a
// cancela espera por esta transação, e então vê a sandbox, ou a faz desistir.
func (s *Store) StartPart(ctx context.Context, sp cp.Split, sb cp.Sandbox, quota cp.Quota) error {
	return s.inTx(ctx, func(tx pgx.Tx) error {
		if _, err := putSplit(ctx, tx, sp); err != nil {
			return err
		}
		return s.createSandbox(ctx, tx, sb, quota)
	})
}

func (s *Store) splits(ctx context.Context, where string, args ...any) ([]cp.Split, error) {
	rows, err := s.pool.Query(ctx, "SELECT "+splitCols+" FROM splits WHERE "+where, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (cp.Split, error) {
		var sp cp.Split
		err := row.Scan(&sp.ID, &sp.OwnerID, &sp.TeamID, &sp.State, &sp.Held, &sp.CreatedAt, &sp.UpdatedAt, &sp.Version, &sp.SplitData)
		return sp, err
	})
}

// GetSplit devolve uma divisão.
func (s *Store) GetSplit(ctx context.Context, id string) (cp.Split, error) {
	list, err := s.splits(ctx, "id = $1", id)
	if err == nil && len(list) == 0 {
		err = cp.ErrNotFound
	}
	if err != nil {
		return cp.Split{}, err
	}
	return list[0], nil
}

// ListSplits traz as da pessoa.
func (s *Store) ListSplits(ctx context.Context, ownerID string) ([]cp.Split, error) {
	return s.splits(ctx, "owner_id::text = $1 ORDER BY created_at DESC, id", ownerID)
}

// OpenSplits traz as que a plataforma leva.
func (s *Store) OpenSplits(ctx context.Context) ([]cp.Split, error) {
	return s.splits(ctx, "open AND NOT held ORDER BY updated_at, id")
}

// DeleteSplit apaga o registro.
func (s *Store) DeleteSplit(ctx context.Context, id string) error {
	return s.changeOne(ctx, "DELETE FROM splits WHERE id = $1", id)
}
