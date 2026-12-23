package pgstore

import (
	"context"
	"errors"
	"slices"

	"github.com/jackc/pgx/v5"

	cp "remote-agents/internal/controlplane"
)

// SetTriggerVariables troca a escolha do gatilho e a leva às sandboxes dele.
func (s *Store) SetTriggerVariables(ctx context.Context, id string, c cp.VariableChoice) error {
	return s.inTx(ctx, func(tx pgx.Tx) error { return followTrigger(ctx, tx, id, &c) })
}

// followTrigger grava a escolha nova, se houver, e leva a que vale às sandboxes do gatilho.
func followTrigger(ctx context.Context, tx pgx.Tx, id string, c *cp.VariableChoice) error {
	t, err := scanTrigger(tx.QueryRow(ctx, "SELECT "+triggerCols+" FROM triggers WHERE id = $1 FOR UPDATE", id))
	if err != nil {
		return err
	}
	from := t.OwnVariables
	if c != nil {
		t.OwnVariables = *c
		if _, err := tx.Exec(ctx, "UPDATE triggers SET own_variables = $2 WHERE id = $1", id, c); err != nil {
			return mapErr(err)
		}
	}
	return followVariables(ctx, tx, t, from, `origin_task IN (SELECT id FROM tasks WHERE trigger_id = $1)
		OR id IN (SELECT sandbox_id FROM tasks WHERE trigger_id = $1)`, id)
}

// followVariables leva a escolha do gatilho t, que era from, às sandboxes que where escolhe;
// where é sempre um texto fixo.
func followVariables(ctx context.Context, tx pgx.Tx, t cp.Trigger, from cp.VariableChoice, where, arg string) error {
	rows, err := tx.Query(ctx, "SELECT "+sandboxCols+" FROM sandboxes WHERE own_variables IS NOT NULL AND ("+where+") ORDER BY id FOR UPDATE", arg)
	if err != nil {
		return mapErr(err)
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (cp.Sandbox, error) { return scanSandbox(row) })
	if err != nil {
		return mapErr(err)
	}
	var current []string
	if t.Provider == cp.ProviderSchedule {
		err := tx.QueryRow(ctx, "SELECT coalesce(array_agg(sandbox_id), '{}') FROM tasks WHERE trigger_id = $1 AND branch = $2", t.ID, t.ScheduleBranch()).Scan(&current)
		if err != nil {
			return mapErr(err)
		}
	}
	for _, sb := range list {
		if !sb.FollowVariables(from, t.OwnVariables, slices.Contains(current, sb.ID)) {
			continue
		}
		if _, err := tx.Exec(ctx, "UPDATE sandboxes SET own_variables = $2, freed_variables = COALESCE($3::text[], '{}') WHERE id = $1", sb.ID, sb.OwnVariables, sb.FreedVariables); err != nil {
			return mapErr(err)
		}
	}
	return nil
}

// followLink leva a escolha do gatilho à sandbox que acaba de ser ligada à tarefa: o dono
// pode tê-la mudado enquanto ela nascia. A trava faz a mudança e a ligação esperarem uma
// pela outra.
func followLink(ctx context.Context, tx pgx.Tx, sandboxID, taskID string) error {
	t, err := scanTrigger(tx.QueryRow(ctx, "SELECT "+triggerCols+" FROM triggers WHERE id = (SELECT trigger_id FROM tasks WHERE id = $1) FOR SHARE", taskID))
	if errors.Is(err, cp.ErrNotFound) { // o gatilho foi apagado
		return nil
	}
	if err != nil {
		return err
	}
	return followVariables(ctx, tx, t, t.OwnVariables, "id = $1", sandboxID)
}

// ReleaseVariable libera uma variável da pessoa para a sandbox, ou desfaz.
func (s *Store) ReleaseVariable(ctx context.Context, sandboxID, name string, on bool) error {
	return s.inTx(ctx, func(tx pgx.Tx) error {
		sb, err := scanSandbox(tx.QueryRow(ctx, "SELECT "+sandboxCols+" FROM sandboxes WHERE id = $1 FOR UPDATE", sandboxID))
		if err != nil {
			return err
		}
		if err := sb.Free(name, on); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, "UPDATE sandboxes SET freed_variables = $2 WHERE id = $1", sandboxID, sb.FreedVariables)
		return mapErr(err)
	})
}
