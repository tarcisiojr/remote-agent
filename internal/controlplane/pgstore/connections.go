package pgstore

import (
	"cmp"
	"context"

	"github.com/jackc/pgx/v5"

	cp "remote-agents/internal/controlplane"
)

const connectionCols = "id, coalesce(owner_id::text, ''), coalesce(team_id, ''), coalesce(created_by::text, ''), provider, name, base_url, username, scopes, repositories, is_default, created_at, updated_at, auth, app_id, reconnect, installation_id, repo_ids"

func scanConnection(row pgx.CollectableRow) (cp.Connection, error) {
	var c cp.Connection
	err := row.Scan(&c.ID, &c.OwnerID, &c.TeamID, &c.CreatedBy, &c.Provider, &c.Name, &c.BaseURL, &c.Username, &c.Scopes, &c.Repositories, &c.Default, &c.CreatedAt, &c.UpdatedAt, &c.Auth, &c.AppID, &c.Reconnect, &c.InstallationID, &c.RepoIDs)
	return c, err
}

func (s *Store) ListConnections(ctx context.Context, ownerID string) ([]cp.Connection, error) {
	rows, err := s.pool.Query(ctx, "SELECT "+connectionCols+" FROM git_connections WHERE owner_id::text = $1 ORDER BY lower(name), id", ownerID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanConnection)
}

func (s *Store) TeamConnections(ctx context.Context, teamID string) ([]cp.Connection, error) {
	rows, err := s.pool.Query(ctx, "SELECT "+connectionCols+" FROM git_connections WHERE team_id = $1 ORDER BY lower(name), id", teamID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanConnection)
}

func (s *Store) PersonalConnectionExists(ctx context.Context, baseURL, username string) (found bool, err error) {
	err = s.pool.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM git_connections WHERE owner_id IS NOT NULL AND base_url = $1 AND lower(username) = lower($2))", baseURL, username).Scan(&found)
	return found, err
}

func (s *Store) GetConnection(ctx context.Context, id string) (cp.Connection, error) {
	rows, err := s.pool.Query(ctx, "SELECT "+connectionCols+" FROM git_connections WHERE id = $1", id)
	if err != nil {
		return cp.Connection{}, err
	}
	c, err := pgx.CollectExactlyOneRow(rows, scanConnection)
	return c, mapErr(err)
}

// lockOwner põe em fila as operações da pessoa que contam o que ela tem, como
// contas e sandboxes.
func lockOwner(ctx context.Context, tx pgx.Tx, ownerID string) error {
	_, err := tx.Exec(ctx, "SELECT 1 FROM users WHERE id::text = $1 FOR NO KEY UPDATE", ownerID)
	return err
}

// lockHolder põe em fila as mudanças nas contas da pessoa ou do time.
func lockHolder(ctx context.Context, tx pgx.Tx, c cp.Connection) error {
	if c.TeamID == "" {
		return lockOwner(ctx, tx, c.OwnerID)
	}
	tag, err := tx.Exec(ctx, "SELECT 1 FROM teams WHERE id = $1 FOR NO KEY UPDATE", c.TeamID)
	if err == nil && tag.RowsAffected() == 0 {
		return cp.ErrNotFound
	}
	return err
}

// others conta as outras contas de quem é titular de c; com base, só as desse servidor.
func others(ctx context.Context, tx pgx.Tx, c cp.Connection, base string) (n int, err error) {
	err = tx.QueryRow(ctx, "SELECT count(*) FROM git_connections WHERE coalesce(team_id, owner_id::text) = $1 AND id <> $2 AND ($3 = '' OR base_url = $3)", c.Holder(), c.ID, base).Scan(&n)
	return n, err
}

// clearDefault tira a padrão do servidor de c, se c vai tomar o lugar dela.
func clearDefault(ctx context.Context, tx pgx.Tx, c cp.Connection) error {
	if !c.Default {
		return nil
	}
	_, err := tx.Exec(ctx, "UPDATE git_connections SET is_default = false, updated_at = now() WHERE coalesce(team_id, owner_id::text) = $1 AND base_url = $2 AND id <> $3 AND is_default", c.Holder(), c.BaseURL, c.ID)
	return err
}

func (s *Store) CreateConnection(ctx context.Context, c cp.Connection, limit int) error {
	return s.inTx(ctx, func(tx pgx.Tx) error {
		c := c // a transação pode recomeçar
		if err := lockHolder(ctx, tx, c); err != nil {
			return err
		}
		total, err := others(ctx, tx, c, "")
		if err != nil {
			return err
		}
		if limit > 0 && total >= limit {
			return cp.ConnectionLimitError(c, limit)
		}
		here, err := others(ctx, tx, c, c.BaseURL)
		if err != nil {
			return err
		}
		c.Default = c.Default || here == 0
		if err := clearDefault(ctx, tx, c); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO git_connections (id, owner_id, provider, name, base_url, username, scopes, is_default, repositories, team_id, created_by, auth, app_id, installation_id, repo_ids)
			VALUES ($1, NULLIF($2, '')::uuid, $3, $4, $5, $6, COALESCE($7::text[], '{}'), $8, $9, NULLIF($10, ''), NULLIF($11, '')::uuid, COALESCE(NULLIF($12, ''), 'token'), $13, $14, COALESCE($15::jsonb, '{}'))`, c.ID, c.OwnerID, c.Provider, c.Name, c.BaseURL, c.Username, c.Scopes, c.Default, c.Repositories, c.TeamID, c.CreatedBy, c.Auth, c.AppID, c.InstallationID, c.RepoIDs)
		return mapErr(err)
	})
}

func (s *Store) UpdateConnection(ctx context.Context, old, c cp.Connection) error {
	return s.inTx(ctx, func(tx pgx.Tx) error {
		c := c
		if err := lockHolder(ctx, tx, c); err != nil {
			return err
		}
		if c.BaseURL != old.BaseURL {
			here, err := others(ctx, tx, c, c.BaseURL)
			if err != nil {
				return err
			}
			c.Default = here == 0 || c.Default && !old.Default
		}
		if err := clearDefault(ctx, tx, c); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `UPDATE git_connections SET name = $2, base_url = $3, username = $4, scopes = COALESCE($5::text[], '{}'), is_default = $6, repositories = $8, auth = $9, app_id = $10, reconnect = $11, installation_id = $12, repo_ids = COALESCE($13::jsonb, '{}'), updated_at = clock_timestamp()
			WHERE id = $1 AND updated_at = $7`, c.ID, c.Name, c.BaseURL, c.Username, c.Scopes, c.Default, old.UpdatedAt, c.Repositories, cmp.Or(c.Auth, cp.AuthToken), c.AppID, c.Reconnect, c.InstallationID, c.RepoIDs)
		if err != nil {
			return mapErr(err)
		}
		return s.changedFrom(ctx, tx, tag.RowsAffected(), "git_connections", c.ID)
	})
}

// changedFrom explica por que uma troca condicionada não mudou nada: o registro
// não existe ou não é mais o que se leu. table é sempre um texto fixo.
func (s *Store) changedFrom(ctx context.Context, tx pgx.Tx, changed int64, table, id string) error {
	if changed > 0 {
		return nil
	}
	var exists bool
	if err := tx.QueryRow(ctx, "SELECT true FROM "+table+" WHERE id = $1", id).Scan(&exists); err != nil {
		return mapErr(err)
	}
	return cp.ErrConflict
}

func (s *Store) DeleteConnection(ctx context.Context, id string) error {
	return s.changeOne(ctx, "DELETE FROM git_connections WHERE id = $1", id)
}

func (s *Store) PendingImports(ctx context.Context) ([]string, error) {
	rows, err := s.pool.Query(ctx, "SELECT id::text FROM users WHERE git_import_pending ORDER BY id")
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

func (s *Store) FinishImport(ctx context.Context, userID string) error {
	return s.changeOne(ctx, "UPDATE users SET git_import_pending = false WHERE id::text = $1", userID)
}

func (s *Store) SetSandboxConnection(ctx context.Context, id, from, to string) error {
	return s.inTx(ctx, func(tx pgx.Tx) error {
		sb, err := scanSandbox(tx.QueryRow(ctx, "SELECT "+sandboxCols+" FROM sandboxes WHERE id = $1 FOR UPDATE", id))
		if err != nil {
			return err
		}
		if sb.ConnectionID != from {
			return cp.ErrConflict
		}
		var team string
		err = tx.QueryRow(ctx, "SELECT coalesce((SELECT team_id FROM git_connections WHERE id = $1), '')", to).Scan(&team)
		if err != nil {
			return err
		}
		sb.ReadWith(team)
		_, err = tx.Exec(ctx, "UPDATE sandboxes SET connection_id = $2, origin_team = $3, account_team = $4 WHERE id = $1", id, to, sb.OriginTeam, sb.AccountTeam)
		return err
	})
}

func (s *Store) SetTriggerConnection(ctx context.Context, id, from, to string) error {
	return s.inTx(ctx, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, "UPDATE triggers SET connection_id = $3 WHERE id = $1 AND connection_id = $2", id, from, to)
		if err != nil {
			return err
		}
		if err := s.changedFrom(ctx, tx, tag.RowsAffected(), "triggers", id); err != nil {
			return err
		}
		return followConnection(ctx, tx, id, from, to)
	})
}

// followConnection leva à conta nova do gatilho as reservas e as sandboxes das
// tarefas que usavam a anterior no mesmo repositório. A da tarefa em que a
// pessoa trocou a conta à mão fica como está. A reserva sem conta também:
// nasceu sem o git da plataforma. E a reserva lida ou a ler com a conta de um
// time: o conteúdo é dele. A automação refaz as duas.
func followConnection(ctx context.Context, tx pgx.Tx, triggerID, from, to string) error {
	// O mesmo que Sandbox.ReadWith, para todas de uma vez.
	_, err := tx.Exec(ctx, `WITH account AS (SELECT coalesce((SELECT team_id FROM git_connections WHERE id = $3), '') AS team)
		UPDATE sandboxes s SET connection_id = $3,
			origin_team = CASE WHEN a.team = '' THEN s.origin_team WHEN s.origin_team IN ('', a.team) THEN a.team ELSE $4 END,
			account_team = CASE WHEN a.team = '' THEN s.account_team WHEN s.account_team IN ('', a.team) THEN a.team ELSE $4 END
		FROM triggers t, account a
		WHERE t.id = $1 AND s.owner_id = t.owner_id AND s.repo_url = t.repo_url AND s.connection_id = $2
			AND (s.pool = t.id AND $2 <> '' AND a.team = '' AND s.account_team = '' OR s.id IN (SELECT sandbox_id FROM tasks WHERE trigger_id = $1))`, triggerID, from, to, cp.ManyTeams)
	return err
}
