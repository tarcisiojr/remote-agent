package pgstore

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	cp "remote-agents/internal/controlplane"
)

const variableCols = "id, coalesce(owner_id::text, ''), coalesce(team_id, ''), repo, name, has_value, coalesce(saved_by::text, ''), created_at, updated_at"

func scanVariable(row pgx.CollectableRow) (cp.Variable, error) {
	var v cp.Variable
	err := row.Scan(&v.ID, &v.OwnerID, &v.TeamID, &v.Repo, &v.Name, &v.HasValue, &v.SavedBy, &v.CreatedAt, &v.UpdatedAt)
	return v, err
}

// variables lista as que where escolhe; where é sempre um texto fixo.
func (s *Store) variables(ctx context.Context, where, holder string) ([]cp.Variable, error) {
	rows, err := s.pool.Query(ctx, "SELECT "+variableCols+" FROM variables WHERE "+where+" ORDER BY name, repo", holder)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanVariable)
}

// OwnVariables são as da pessoa, cada uma num repositório.
func (s *Store) OwnVariables(ctx context.Context, ownerID string) ([]cp.Variable, error) {
	return s.variables(ctx, "owner_id::text = $1", ownerID)
}

// TeamVariables são as do time.
func (s *Store) TeamVariables(ctx context.Context, teamID string) ([]cp.Variable, error) {
	return s.variables(ctx, "team_id = $1", teamID)
}

// GetVariable devolve uma variável.
func (s *Store) GetVariable(ctx context.Context, id string) (cp.Variable, error) {
	rows, err := s.pool.Query(ctx, "SELECT "+variableCols+" FROM variables WHERE id = $1", id)
	if err != nil {
		return cp.Variable{}, err
	}
	v, err := pgx.CollectExactlyOneRow(rows, scanVariable)
	return v, mapErr(err)
}

// PutVariable cria a variável, ou fica com a que o titular já tem com o nome.
func (s *Store) PutVariable(ctx context.Context, v cp.Variable, limit int) (saved cp.Variable, created bool, err error) {
	one := func(tx pgx.Tx, sql string, args ...any) error {
		rows, err := tx.Query(ctx, sql, args...)
		if err != nil {
			return err
		}
		saved, err = pgx.CollectExactlyOneRow(rows, scanVariable)
		return err
	}
	err = s.inTx(ctx, func(tx pgx.Tx) error {
		created = false
		if err := lockHolder(ctx, tx, cp.Connection{OwnerID: v.OwnerID, TeamID: v.TeamID}); err != nil {
			return err
		}
		err := one(tx, "SELECT "+variableCols+" FROM variables WHERE coalesce(team_id, owner_id::text) = $1 AND repo = $2 AND name = $3",
			v.Holder(), v.Repo, v.Name)
		if !errors.Is(err, pgx.ErrNoRows) {
			return mapErr(err)
		}
		var total int
		if err := tx.QueryRow(ctx, "SELECT count(*) FROM variables WHERE coalesce(team_id, owner_id::text) = $1", v.Holder()).Scan(&total); err != nil {
			return err
		}
		if total >= limit {
			return cp.ErrVariableLimit
		}
		created = true
		return mapErr(one(tx, `INSERT INTO variables (id, owner_id, team_id, repo, name)
			VALUES ($1, NULLIF($2, '')::uuid, NULLIF($3, ''), $4, $5) RETURNING `+variableCols, v.ID, v.OwnerID, v.TeamID, v.Repo, v.Name))
	})
	return saved, created && err == nil, err
}

// ConfirmVariable diz que o cofre tem o valor, e quem o guardou.
func (s *Store) ConfirmVariable(ctx context.Context, id, savedBy string) (cp.Variable, error) {
	rows, err := s.pool.Query(ctx, `UPDATE variables SET has_value = true, saved_by = NULLIF($2, '')::uuid, updated_at = clock_timestamp()
		WHERE id = $1 RETURNING `+variableCols, id, savedBy)
	if err != nil {
		return cp.Variable{}, err
	}
	v, err := pgx.CollectExactlyOneRow(rows, scanVariable)
	return v, mapErr(err)
}

// EmptyVariable diz que ela está sem valor.
func (s *Store) EmptyVariable(ctx context.Context, id string) error {
	return s.changeOne(ctx, "UPDATE variables SET has_value = false WHERE id = $1", id)
}

// DeleteVariable apaga o registro; o valor é do cofre.
func (s *Store) DeleteVariable(ctx context.Context, id string) error {
	return s.changeOne(ctx, "DELETE FROM variables WHERE id = $1", id)
}
