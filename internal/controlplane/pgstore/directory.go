package pgstore

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	cp "remote-agents/internal/controlplane"
)

// Directory devolve o SCIM de um provedor.
func (s *Store) Directory(ctx context.Context, provider string) (cp.Directory, error) {
	return s.directory(ctx, s.pool, provider, "")
}

// directory lê o SCIM de um provedor, travado por lock, se houver uma.
func (s *Store) directory(ctx context.Context, db querier, provider, lock string) (cp.Directory, error) {
	d := cp.NewDirectory(provider)
	err := db.QueryRow(ctx, "SELECT enabled, claim, max_blocks, issuer, last_change_at, problem, problem_at FROM directories WHERE provider = $1 "+lock, provider).
		Scan(&d.Enabled, &d.Claim, &d.MaxBlocks, &d.Issuer, &d.LastChangeAt, &d.Problem, &d.ProblemAt)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return d, err
	}
	issuer := s.SSOIssuer
	if provider != cp.SSOProvider {
		if err := db.QueryRow(ctx, "SELECT coalesce((SELECT issuer_url FROM login_providers WHERE id = $1), '')", provider).Scan(&issuer); err != nil {
			return d, err
		}
	}
	d.Judge(issuer)
	return d, nil
}

// PutDirectory guarda a configuração, para o provedor como ele é agora.
func (s *Store) PutDirectory(ctx context.Context, d cp.Directory) error {
	return s.inTx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "INSERT INTO directories (provider) VALUES ($1) ON CONFLICT DO NOTHING", d.Provider); err != nil {
			return err
		}
		old, err := s.directory(ctx, tx, d.Provider, "FOR UPDATE")
		if err != nil {
			return err
		}
		// O endereço do provedor não muda enquanto isto é guardado para ele.
		if _, err := tx.Exec(ctx, "SELECT 1 FROM login_providers WHERE id = $1 FOR SHARE", d.Provider); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE directories SET enabled = $2, claim = $3, max_blocks = $4, problem = '', problem_at = NULL, notified_at = NULL,
			issuer = CASE provider WHEN '`+cp.SSOProvider+`' THEN $5 ELSE coalesce((SELECT issuer_url FROM login_providers WHERE id = provider), '') END
			WHERE provider = $1`, d.Provider, d.Enabled, d.Claim, d.MaxBlocks, s.SSOIssuer); err != nil {
			return err
		}
		if old.Stopped == cp.GroupsMoved {
			// Outro servidor: os identificadores e os tokens do anterior não dizem nada sobre ele.
			if _, err := tx.Exec(ctx, `WITH gone AS (DELETE FROM directory_users WHERE provider = $1)
				DELETE FROM directory_tokens WHERE provider = $1`, d.Provider); err != nil {
				return err
			}
		}
		if old.Stopped == cp.GroupsMoved || old.Claim != d.Claim {
			_, err = tx.Exec(ctx, "DELETE FROM directory_logins WHERE provider = $1", d.Provider)
		}
		return err
	})
}

// NoteDirectoryProblem anota a última recusa.
func (s *Store) NoteDirectoryProblem(ctx context.Context, provider, problem string, at, since time.Time) (bool, error) {
	var due bool
	err := s.pool.QueryRow(ctx, `WITH old AS (SELECT $5 AND (notified_at IS NULL OR notified_at <= $4) AS due FROM directories WHERE provider = $1 FOR UPDATE)
		UPDATE directories SET problem = $2, problem_at = $3, notified_at = CASE WHEN old.due THEN $3 ELSE notified_at END
		FROM old WHERE provider = $1 RETURNING old.due`, provider, problem, at, since, !since.IsZero()).Scan(&due)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return due, err
}

const directoryTokenCols = "id, provider, hint, created_at, expires_at, last_used_at"

func scanDirectoryToken(row pgx.CollectableRow) (cp.DirectoryToken, error) {
	var t cp.DirectoryToken
	err := row.Scan(&t.ID, &t.Provider, &t.Hint, &t.CreatedAt, &t.ExpiresAt, &t.LastUsedAt)
	return t, err
}

// CreateDirectoryToken guarda o token, com o hash do valor, e põe prazo no anterior.
func (s *Store) CreateDirectoryToken(ctx context.Context, t cp.DirectoryToken, secret string, until time.Time) error {
	return s.inTx(ctx, func(tx pgx.Tx) error {
		// A trava põe em fila as criações simultâneas.
		tag, err := tx.Exec(ctx, "SELECT 1 FROM directories WHERE provider = $1 FOR UPDATE", t.Provider)
		if err == nil && tag.RowsAffected() == 0 {
			return cp.ErrNotFound
		}
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "DELETE FROM directory_tokens WHERE provider = $1 AND expires_at <= $2", t.Provider, t.CreatedAt); err != nil {
			return err
		}
		tag, err = tx.Exec(ctx, "UPDATE directory_tokens SET expires_at = least(expires_at, $2) WHERE provider = $1", t.Provider, until)
		if err != nil {
			return err
		}
		if tag.RowsAffected() >= cp.MaxDirectoryTokens {
			return cp.ErrConflict
		}
		_, err = tx.Exec(ctx, "INSERT INTO directory_tokens (id, provider, token_hash, hint, created_at, expires_at) VALUES ($1, $2, $3, $4, $5, $6)",
			t.ID, t.Provider, hashToken(secret), t.Hint, t.CreatedAt, t.ExpiresAt)
		return mapErr(err)
	})
}

// FindDirectoryToken acha o token pelo hash do valor.
func (s *Store) FindDirectoryToken(ctx context.Context, secret string) (cp.DirectoryToken, error) {
	rows, err := s.pool.Query(ctx, "SELECT "+directoryTokenCols+" FROM directory_tokens WHERE token_hash = $1", hashToken(secret))
	if err != nil {
		return cp.DirectoryToken{}, err
	}
	t, err := pgx.CollectExactlyOneRow(rows, scanDirectoryToken)
	return t, mapErr(err)
}

// ListDirectoryTokens traz os de um provedor.
func (s *Store) ListDirectoryTokens(ctx context.Context, provider string) ([]cp.DirectoryToken, error) {
	rows, err := s.pool.Query(ctx, "SELECT "+directoryTokenCols+" FROM directory_tokens WHERE provider = $1 ORDER BY created_at DESC, id", provider)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanDirectoryToken)
}

// SetDirectoryTokenUsed grava o último uso.
func (s *Store) SetDirectoryTokenUsed(ctx context.Context, id string, at time.Time) error {
	return s.changeOne(ctx, "UPDATE directory_tokens SET last_used_at = $2 WHERE id = $1", id, at)
}

// DeleteDirectoryToken apaga o token.
func (s *Store) DeleteDirectoryToken(ctx context.Context, provider, id string) error {
	return s.changeOne(ctx, "DELETE FROM directory_tokens WHERE provider = $1 AND id = $2", provider, id)
}

const directoryUserCols = "id, provider, external_id, user_name, data, active, coalesce(account_id::text, ''), conflict, restored, blocked_at, created_at, updated_at, deleted_at"

func scanDirectoryUser(row pgx.CollectableRow) (cp.DirectoryUser, error) {
	var u cp.DirectoryUser
	err := row.Scan(&u.ID, &u.Provider, &u.ExternalID, &u.UserName, &u.Profile, &u.Active, &u.AccountID, &u.Conflict, &u.Restored, &u.BlockedAt, &u.CreatedAt, &u.UpdatedAt, &u.DeletedAt)
	return u, err
}

func directoryUser(ctx context.Context, db pgx.Tx, rest string, args ...any) (cp.DirectoryUser, error) {
	rows, err := db.Query(ctx, "SELECT "+directoryUserCols+" FROM directory_users WHERE "+rest, args...)
	if err != nil {
		return cp.DirectoryUser{}, err
	}
	u, err := pgx.CollectOneRow(rows, scanDirectoryUser)
	return u, mapErr(err)
}

// inDirectory roda fn com o SCIM do provedor travado: as mudanças dele entram em fila.
func (s *Store) inDirectory(ctx context.Context, provider string, fn func(pgx.Tx, cp.Directory) error) error {
	return s.inTx(ctx, func(tx pgx.Tx) error {
		d, err := s.directory(ctx, tx, provider, "FOR UPDATE")
		if err != nil {
			return err
		}
		return fn(tx, d)
	})
}

// CreateDirectoryUser guarda quem o provedor mandou.
func (s *Store) CreateDirectoryUser(ctx context.Context, u cp.DirectoryUser) (out cp.DirectoryChange, err error) {
	err = s.inDirectory(ctx, u.Provider, func(tx pgx.Tx, d cp.Directory) error {
		_, err := tx.Exec(ctx, `INSERT INTO directory_users (id, provider, external_id, user_name, data, active, created_at, updated_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $7)`, u.ID, u.Provider, u.ExternalID, u.UserName, u.Profile, u.Active, u.CreatedAt)
		if err != nil {
			return mapErr(err)
		}
		out, err = s.settle(ctx, tx, d, u, u.CreatedAt, true)
		return err
	})
	return out, err
}

// ChangeDirectoryUser muda a pessoa e a conta dela.
func (s *Store) ChangeDirectoryUser(ctx context.Context, provider, id string, at time.Time, change func(*cp.DirectoryUser) error) (out cp.DirectoryChange, err error) {
	err = s.inDirectory(ctx, provider, func(tx pgx.Tx, d cp.Directory) error {
		u, err := directoryUser(ctx, tx, "provider = $1 AND id = $2 AND deleted_at IS NULL", provider, id)
		if err != nil {
			return err
		}
		before := u
		if err := change(&u); err != nil {
			return err
		}
		out, err = s.settle(ctx, tx, d, u, at, true)
		out.Before = before
		return err
	})
	return out, err
}

// settle acha a conta de u, bloqueia-a ou a devolve, e grava u. sent diz que foi um aviso do
// provedor, e não um login: só ele conta no freio e como último aviso.
func (s *Store) settle(ctx context.Context, tx pgx.Tx, d cp.Directory, u cp.DirectoryUser, at time.Time, sent bool) (out cp.DirectoryChange, err error) {
	if u.AccountID == "" {
		if u.AccountID, u.Conflict, err = accountFor(ctx, tx, d, u); err != nil {
			return out, err
		}
	}
	if u.AccountID != "" {
		admins, err := lockAdmins(ctx, tx)
		if err != nil {
			return out, err
		}
		if out.Account, err = scanUser(tx.QueryRow(ctx, "SELECT "+userCols+" FROM users WHERE id::text = $1 FOR UPDATE OF users", u.AccountID)); err != nil {
			return out, err
		}
		var recent int
		if err := tx.QueryRow(ctx, "SELECT count(*) FROM directory_users WHERE provider = $1 AND blocked_at > $2", u.Provider, at.Add(-cp.BrakeWindow)).Scan(&recent); err != nil {
			return out, err
		}
		if out.Blocked, out.Released, err = cp.DirectoryBlock(d, u, out.Account, recent, slices.Equal(admins, []string{u.AccountID}), sent); err != nil {
			return out, err
		}
	}
	if out.Blocked || out.Released {
		_, err := tx.Exec(ctx, "UPDATE users SET blocked_by_provider = $2, disabled = $2 OR blocked_by_admin WHERE id::text = $1", u.AccountID, out.Blocked)
		if err == nil && out.Blocked {
			// Depois de mudar a pessoa: um token criado ao mesmo tempo já aparece aqui.
			_, err = tx.Exec(ctx, "WITH out AS (DELETE FROM web_sessions WHERE user_id::text = $1) DELETE FROM api_tokens WHERE owner_id::text = $1", u.AccountID)
		}
		if err != nil {
			return out, err
		}
		u.BlockedAt = nil
		if out.Blocked && !out.Account.Disabled {
			u.BlockedAt = &at
		}
		out.Account.BlockedByProvider = out.Blocked
		out.Account.Disabled = out.Blocked || out.Account.BlockedByAdmin
	}
	u.UpdatedAt = at
	if _, err := tx.Exec(ctx, `UPDATE directory_users SET external_id = $2, user_name = $3, data = $4, active = $5, account_id = NULLIF($6, '')::uuid,
		conflict = $7, restored = $8, blocked_at = $9, updated_at = $10, deleted_at = $11 WHERE id = $1`,
		u.ID, u.ExternalID, u.UserName, u.Profile, u.Active, u.AccountID, u.Conflict, u.Restored, u.BlockedAt, at, u.DeletedAt); err != nil {
		return out, mapErr(err)
	}
	out.User = u
	if sent {
		_, err = tx.Exec(ctx, "UPDATE directories SET last_change_at = $2 WHERE provider = $1", u.Provider, at)
	}
	return out, err
}

// accountFor acha a conta do provedor que tem o identificador de u. conflict diz que mais de
// uma o tem, ou que ela já é de outra pessoa que o provedor mandou.
func accountFor(ctx context.Context, tx pgx.Tx, d cp.Directory, u cp.DirectoryUser) (id string, conflict bool, err error) {
	find, key := "SELECT id::text FROM users WHERE subject = $1 AND $2 <> ''", cp.SubjectIn(u.Provider, u.ExternalID)
	if d.Claim != cp.SubClaim {
		find, key = "SELECT account_id::text FROM directory_logins WHERE external_id = $1 AND provider = $2", u.ExternalID
	}
	rows, err := tx.Query(ctx, find+" LIMIT 2", key, u.Provider)
	if err != nil {
		return "", false, err
	}
	found, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil || len(found) != 1 {
		return "", len(found) > 1, err
	}
	var taken bool
	err = tx.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM directory_users WHERE account_id::text = $1 AND deleted_at IS NULL AND id <> $2)", found[0], u.ID).Scan(&taken)
	if err != nil || taken {
		return "", taken, err
	}
	return found[0], false, nil
}

// FindDirectoryUsers traz as pessoas que um provedor mandou.
func (s *Store) FindDirectoryUsers(ctx context.Context, provider string, q cp.DirectoryQuery) ([]cp.DirectoryUser, int, error) {
	where := "provider = $1 AND " + map[cp.DirectoryField]string{
		"":                       "deleted_at IS NULL AND $2 = $2",
		cp.DirectoryByID:         "deleted_at IS NULL AND id = $2",
		cp.DirectoryByUserName:   "deleted_at IS NULL AND lower(user_name) = lower($2)",
		cp.DirectoryByExternalID: "deleted_at IS NULL AND external_id = $2",
		cp.DirectoryByAccount:    "account_id::text = $2",
	}[q.Field]
	var total int
	if err := s.pool.QueryRow(ctx, "SELECT count(*) FROM directory_users WHERE "+where, provider, q.Value).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.pool.Query(ctx, "SELECT "+directoryUserCols+" FROM directory_users WHERE "+where+" ORDER BY created_at, id OFFSET $3 LIMIT $4", provider, q.Value, q.Offset, q.Limit)
	if err != nil {
		return nil, 0, err
	}
	list, err := pgx.CollectRows(rows, scanDirectoryUser)
	return list, total, err
}

// MeetDirectory liga a conta que acabou de entrar à pessoa que o provedor mandou.
func (s *Store) MeetDirectory(ctx context.Context, provider, accountID, key string, at time.Time) (out cp.DirectoryChange, err error) {
	err = s.inDirectory(ctx, provider, func(tx pgx.Tx, d cp.Directory) error {
		out = cp.DirectoryChange{}
		var err error
		if out.Account, err = scanUser(tx.QueryRow(ctx, "SELECT "+userCols+" FROM users WHERE id::text = $1", accountID)); err != nil {
			return err
		}
		if d.Issuer == "" || d.Stopped != "" {
			return nil // nunca foi ligado, ou os identificadores são de outro servidor
		}
		if key != "" && d.Claim != cp.SubClaim {
			if _, err := tx.Exec(ctx, `INSERT INTO directory_logins (provider, account_id, external_id) VALUES ($1, $2::uuid, $3)
				ON CONFLICT (provider, account_id) DO UPDATE SET external_id = $3`, provider, accountID, key); err != nil {
				return err
			}
		}
		// A que já é desta conta; senão, a que tem o identificador, e a apagada só se não há outra.
		u, err := directoryUser(ctx, tx, `provider = $1 AND (account_id::text = $2 OR account_id IS NULL AND external_id = $3)
			ORDER BY deleted_at IS NOT NULL, account_id IS NULL, created_at DESC, id LIMIT 1`, provider, accountID, key)
		if errors.Is(err, cp.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		if !d.Enabled && !u.Restored {
			return nil
		}
		before := u
		u.Confirm()
		out, err = s.settle(ctx, tx, d, u, at, false)
		out.Before = before
		return err
	})
	return out, err
}

// ReleaseFromProvider desfaz o bloqueio do provedor.
func (s *Store) ReleaseFromProvider(ctx context.Context, accountID string) error {
	return s.changeOne(ctx, "UPDATE users SET blocked_by_provider = false, disabled = blocked_by_admin WHERE id::text = $1", accountID)
}
