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
	err := db.QueryRow(ctx, "SELECT enabled, claim, max_blocks, max_leaves, issuer, last_change_at, problem, problem_at FROM directories WHERE provider = $1 "+lock, provider).
		Scan(&d.Enabled, &d.Claim, &d.MaxBlocks, &d.MaxLeaves, &d.Issuer, &d.LastChangeAt, &d.Problem, &d.ProblemAt)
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
		// Antes das pessoas, como quem muda um grupo.
		if err := lockGroups(ctx, tx, d.Provider, false); err != nil {
			return err
		}
		// O endereço do provedor não muda enquanto isto é guardado para ele.
		if _, err := tx.Exec(ctx, "SELECT 1 FROM login_providers WHERE id = $1 FOR SHARE", d.Provider); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE directories SET enabled = $2, claim = $3, max_blocks = $4, max_leaves = $6, problem = '', problem_at = NULL,
			issuer = CASE provider WHEN '`+cp.SSOProvider+`' THEN $5 ELSE coalesce((SELECT issuer_url FROM login_providers WHERE id = provider), '') END
			WHERE provider = $1`, d.Provider, d.Enabled, d.Claim, d.MaxBlocks, s.SSOIssuer, d.MaxLeaves); err != nil {
			return err
		}
		if old.Stopped == cp.GroupsMoved {
			// Outro servidor: os identificadores e os tokens do anterior não dizem nada sobre ele.
			if _, err := tx.Exec(ctx, `WITH gone AS (DELETE FROM directory_users WHERE provider = $1), told AS (DELETE FROM directory_notices WHERE provider = $1),
				groups AS (DELETE FROM directory_groups WHERE provider = $1), links AS (UPDATE login_group_links SET directory_group = '' WHERE provider = $1),
				chiefs AS (UPDATE login_groups SET admin_directory_group = '' WHERE provider = $1)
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
func (s *Store) NoteDirectoryProblem(ctx context.Context, provider, problem string, at time.Time) error {
	_, err := s.pool.Exec(ctx, "UPDATE directories SET problem = $2, problem_at = $3 WHERE provider = $1", provider, problem, at)
	return err
}

// ClaimDirectoryNotice reserva um aviso, e apaga os que já não seguram nada.
func (s *Store) ClaimDirectoryNotice(ctx context.Context, provider, key string, at, since time.Time) (bool, error) {
	if _, err := s.pool.Exec(ctx, "DELETE FROM directory_notices WHERE provider = $1 AND at < $2", provider, at.Add(-cp.NoticeMemory)); err != nil {
		return false, err
	}
	tag, err := s.pool.Exec(ctx, `INSERT INTO directory_notices (provider, key, at) SELECT provider, $2, $3 FROM directories WHERE provider = $1
		ON CONFLICT (provider, key) DO UPDATE SET at = $3 WHERE directory_notices.at <= $4`, provider, key, at, since)
	return tag.RowsAffected() > 0, err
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

const directoryUserCols = "id, provider, external_id, user_name, data, active, coalesce(account_id::text, ''), conflict, restored, blocked_at, left_at, created_at, updated_at, deleted_at"

func scanDirectoryUser(row pgx.CollectableRow) (cp.DirectoryUser, error) {
	var u cp.DirectoryUser
	err := row.Scan(&u.ID, &u.Provider, &u.ExternalID, &u.UserName, &u.Profile, &u.Active, &u.AccountID, &u.Conflict, &u.Restored, &u.BlockedAt, &u.LeftAt, &u.CreatedAt, &u.UpdatedAt, &u.DeletedAt)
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

// inDirectory roda fn com o SCIM do provedor travado: as mudanças dele entram em fila. Trava
// também os administradores, antes de qualquer conta, na ordem de quem muda o acesso à mão, e
// diz se acc é o único que entra.
func (s *Store) inDirectory(ctx context.Context, provider string, fn func(tx pgx.Tx, d cp.Directory, last func(acc string) bool) error) error {
	return s.inTx(ctx, func(tx pgx.Tx) error {
		d, err := s.directory(ctx, tx, provider, "FOR UPDATE")
		if err != nil {
			return err
		}
		admins, err := lockAdmins(ctx, tx)
		if err != nil {
			return err
		}
		return fn(tx, d, func(acc string) bool { return slices.Equal(admins, []string{acc}) })
	})
}

// CreateDirectoryUser guarda quem o provedor mandou.
func (s *Store) CreateDirectoryUser(ctx context.Context, u cp.DirectoryUser) (out cp.DirectoryChange, err error) {
	err = s.inDirectory(ctx, u.Provider, func(tx pgx.Tx, d cp.Directory, last func(string) bool) error {
		_, err := tx.Exec(ctx, `INSERT INTO directory_users (id, provider, external_id, user_name, data, active, created_at, updated_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $7)`, u.ID, u.Provider, u.ExternalID, u.UserName, u.Profile, u.Active, u.CreatedAt)
		if err != nil {
			return mapErr(err)
		}
		out, err = s.settle(ctx, tx, d, last, u, u.CreatedAt, true)
		return err
	})
	return out, err
}

// ChangeDirectoryUser muda a pessoa e a conta dela.
func (s *Store) ChangeDirectoryUser(ctx context.Context, provider, id string, at time.Time, change func(*cp.DirectoryUser) error) (out cp.DirectoryChange, err error) {
	err = s.inDirectory(ctx, provider, func(tx pgx.Tx, d cp.Directory, last func(string) bool) error {
		u, err := directoryUser(ctx, tx, "provider = $1 AND id = $2 AND deleted_at IS NULL", provider, id)
		if err != nil {
			return err
		}
		before := u
		if err := change(&u); err != nil {
			return err
		}
		out, err = s.settle(ctx, tx, d, last, u, at, true)
		out.Before = before
		return err
	})
	return out, err
}

// settle acha a conta de u, bloqueia-a ou a devolve, e grava u. sent diz que foi um aviso do
// provedor, e não um login: só ele conta no freio e como último aviso.
func (s *Store) settle(ctx context.Context, tx pgx.Tx, d cp.Directory, last func(string) bool, u cp.DirectoryUser, at time.Time, sent bool) (out cp.DirectoryChange, err error) {
	if u.AccountID == "" {
		if u.AccountID, u.Conflict, err = accountFor(ctx, tx, d, u); err != nil {
			return out, err
		}
	} else if err := tx.QueryRow(ctx, "SELECT $1 <> $2 AND EXISTS (SELECT 1 FROM directory_logins WHERE provider = $3 AND external_id = $4 AND account_id::text <> $5)",
		d.Claim, cp.SubClaim, u.Provider, u.ExternalID, u.AccountID).Scan(&u.Conflict); err != nil {
		return out, err
	}
	if u.AccountID != "" {
		if out.Account, err = scanUser(tx.QueryRow(ctx, "SELECT "+userCols+" FROM users WHERE id::text = $1 FOR UPDATE OF users", u.AccountID)); err != nil {
			return out, err
		}
		var recent int
		if err := tx.QueryRow(ctx, "SELECT count(*) FROM directory_users WHERE provider = $1 AND blocked_at > $2", u.Provider, at.Add(-cp.BrakeWindow)).Scan(&recent); err != nil {
			return out, err
		}
		if out.Blocked, out.Released, err = cp.DirectoryBlock(d, u, out.Account, recent, last(u.AccountID), sent); err != nil {
			return out, err
		}
	}
	if out.Blocked || out.Released {
		if _, err := tx.Exec(ctx, "UPDATE users SET blocked_by_provider = $2, disabled = $2 OR blocked_by_admin WHERE id::text = $1", u.AccountID, out.Blocked); err != nil {
			return out, err
		}
		if sent && out.Blocked && !out.Account.Disabled {
			u.BlockedAt = &at
		}
		out.Account.BlockedByProvider = out.Blocked
		out.Account.Disabled = out.Blocked || out.Account.BlockedByAdmin
	}
	if u.AccountID != "" && (u.Off() || out.Released) {
		// Também na repetição e ao religar: um login ou um token criado ao mesmo tempo que o
		// corte não pode voltar a valer.
		if err := dropAccess(ctx, tx, u.AccountID); err != nil {
			return out, err
		}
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

// dropAccess apaga os logins, também os que esperam o segundo fator, e o que age pela conta sem eles.
func dropAccess(ctx context.Context, tx pgx.Tx, accountID string) error {
	if err := endLogins(ctx, tx, accountID); err != nil {
		return err
	}
	_, err := dropStanding(ctx, tx, accountID)
	return err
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
	err = s.inDirectory(ctx, provider, func(tx pgx.Tx, d cp.Directory, last func(string) bool) error {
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
		// A que já é desta conta; senão, a que tem o identificador, mesmo que já seja de outra
		// conta. A apagada, só se não há uma viva.
		u, err := directoryUser(ctx, tx, `provider = $1 AND (account_id::text = $2 OR external_id = $3 AND $3 <> '')
			ORDER BY deleted_at IS NOT NULL, CASE WHEN account_id::text = $2 THEN 0 WHEN account_id IS NULL THEN 1 ELSE 2 END, created_at DESC, id LIMIT 1`, provider, accountID, key)
		if errors.Is(err, cp.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		if !d.Enabled && !u.Restored {
			return nil
		}
		me, before := out.Account, u
		if u.AccountID != "" && u.AccountID != accountID {
			u.Conflict = true
			out.User = u
			_, err = tx.Exec(ctx, "UPDATE directory_users SET conflict = true WHERE id = $1", u.ID)
		} else {
			u.Confirm()
			out, err = s.settle(ctx, tx, d, last, u, at, false)
		}
		out.Before = before
		if err != nil {
			return err
		}
		if out.User.AccountID != accountID {
			// Ninguém foi ligado: a conta é a de quem entrou, sem mudança.
			out.Account, out.Refused = me, out.User.Off()
			if out.Refused && last(accountID) {
				return cp.ErrLastAdmin
			}
		}
		return nil
	})
	return out, err
}

// ManagedAccounts são as contas que um provedor desliga e religa.
func (s *Store) ManagedAccounts(ctx context.Context, provider string) ([]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT DISTINCT u.id::text FROM directory_users d JOIN users u ON u.id = d.account_id
		WHERE d.provider = $1 AND (d.deleted_at IS NULL OR u.blocked_by_provider) ORDER BY 1`, provider)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// SweepDirectoryUsers apaga os registros que não recusam mais ninguém.
func (s *Store) SweepDirectoryUsers(ctx context.Context, provider string, at time.Time, keepFor time.Duration, keep int) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM directory_users d WHERE provider = $1 AND deleted_at IS NOT NULL AND (
			deleted_at <= $2 AND EXISTS (SELECT 1 FROM directory_users o WHERE o.provider = d.provider AND (o.created_at, o.id) > (d.created_at, d.id)
				AND (o.account_id = d.account_id OR d.account_id IS NULL AND o.external_id = d.external_id))
			OR account_id IS NULL AND deleted_at <= $3
			OR id IN (SELECT id FROM directory_users WHERE provider = $1 AND deleted_at IS NOT NULL AND account_id IS NULL ORDER BY deleted_at DESC, id OFFSET $4))`,
		provider, at.Add(-cp.BrakeWindow), at.Add(-keepFor), keep)
	return err
}

// ReleaseFromProvider desfaz o bloqueio do provedor.
func (s *Store) ReleaseFromProvider(ctx context.Context, accountID string) error {
	return s.inTx(ctx, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, "UPDATE users SET blocked_by_provider = false, disabled = blocked_by_admin WHERE id::text = $1", accountID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return cp.ErrNotFound
		}
		return dropAccess(ctx, tx, accountID)
	})
}
