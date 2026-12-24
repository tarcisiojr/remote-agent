package pgstore

import (
	"context"
	"slices"

	"github.com/jackc/pgx/v5"

	cp "remote-agents/internal/controlplane"
)

func (s *Store) ListUsers(ctx context.Context) ([]cp.User, error) {
	rows, err := s.pool.Query(ctx, "SELECT "+userCols+" FROM users ORDER BY lower(name), id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []cp.User{}
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

func (s *Store) CreateLocalUser(ctx context.Context, u cp.User, hash string) (cp.User, error) {
	return scanUser(s.pool.QueryRow(ctx, `
		INSERT INTO users (subject, email, name, role, external_role, password_hash, must_change_password)
		VALUES ($1, $2, $3, $4, false, $5, true) RETURNING `+userCols, u.Subject, u.Email, u.Name, string(u.Role), hash))
}

func (s *Store) LocalUser(ctx context.Context, subject string) (cp.User, string, error) {
	var id, hash string
	err := s.pool.QueryRow(ctx, "SELECT id::text, password_hash FROM users WHERE subject = $1 AND password_hash <> ''", subject).Scan(&id, &hash)
	if err != nil {
		return cp.User{}, "", mapErr(err)
	}
	u, err := s.GetUser(ctx, id)
	return u, hash, err
}

func (s *Store) SetPassword(ctx context.Context, userID, hash string, mustChange, dropAccess bool) (dropped cp.DroppedAccess, err error) {
	err = s.inTx(ctx, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `WITH out AS (DELETE FROM web_sessions WHERE user_id::text = $1), steps AS (DELETE FROM login_steps WHERE user_id::text = $1)
			UPDATE users SET password_hash = $2, must_change_password = $3 WHERE id::text = $1 AND password_hash <> ''`, userID, hash, mustChange)
		if err == nil && tag.RowsAffected() == 0 {
			return cp.ErrNotFound
		}
		if err != nil || !dropAccess {
			return err
		}
		// Depois de travar a pessoa: um token criado ao mesmo tempo já aparece aqui.
		dropped, err = dropStanding(ctx, tx, userID)
		return err
	})
	return dropped, mapErr(err)
}

// dropStanding apaga o que age pela pessoa sem o login: ver cp.DroppedAccess. Os códigos vão
// antes das contas: espera quem estiver gastando um, e a conta que ele ligou já aparece.
func dropStanding(ctx context.Context, tx pgx.Tx, userID string) (cp.DroppedAccess, error) {
	var n [3]int
	for i, sql := range []string{"DELETE FROM api_tokens WHERE owner_id::text = $1", "DELETE FROM chat_codes WHERE user_id::text = $1", "DELETE FROM chat_links WHERE user_id::text = $1"} {
		tag, err := tx.Exec(ctx, sql, userID)
		if err != nil {
			return cp.DroppedAccess{}, err
		}
		n[i] = int(tag.RowsAffected())
	}
	return cp.DroppedAccess{Tokens: n[0], Chats: n[2]}, nil
}

// lockAdmins trava e devolve os administradores com acesso. Põe em fila as
// mudanças simultâneas: duas pessoas não tiram uma da outra o último acesso. Com o login
// por senha desligado, as contas próprias não entram e só contam se não há mais ninguém.
func lockAdmins(ctx context.Context, tx pgx.Tx) ([]string, error) {
	rows, err := tx.Query(ctx, `SELECT id::text, NOT starts_with(subject, $1) OR (SELECT local_enabled FROM login_settings)
		FROM users WHERE role = 'admin' AND NOT disabled ORDER BY id FOR UPDATE OF users`, cp.LocalPrefix)
	if err != nil {
		return nil, err
	}
	var all, enter []string
	var id string
	var enters bool
	_, err = pgx.ForEachRow(rows, []any{&id, &enters}, func() error {
		all = append(all, id)
		if enters {
			enter = append(enter, id)
		}
		return nil
	})
	if len(enter) == 0 {
		return all, err
	}
	return enter, err
}

func (s *Store) SetUserAccess(ctx context.Context, userID string, role cp.Role, disabled bool) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		admins, err := lockAdmins(ctx, tx)
		if err != nil {
			return err
		}
		if (role != cp.RoleAdmin || disabled) && slices.Equal(admins, []string{userID}) {
			return cp.ErrLastAdmin
		}
		tag, err := tx.Exec(ctx, `WITH out AS (DELETE FROM web_sessions WHERE $3 AND user_id::text = $1), steps AS (DELETE FROM login_steps WHERE $3 AND user_id::text = $1)
			UPDATE users SET role = $2, external_role = external_role AND role = $2, admin_group = CASE role WHEN $2 THEN admin_group ELSE '' END, blocked_by_admin = $3, disabled = $3 OR blocked_by_provider WHERE id::text = $1`, userID, string(role), disabled)
		if err == nil && tag.RowsAffected() == 0 {
			return cp.ErrNotFound
		}
		return err
	})
}

func (s *Store) LocalLogin(ctx context.Context) (bool, error) {
	var on bool
	err := s.pool.QueryRow(ctx, "SELECT local_enabled FROM login_settings").Scan(&on)
	return on, mapErr(err)
}

func (s *Store) SetLocalLogin(ctx context.Context, on bool) error {
	return s.changeOne(ctx, "UPDATE login_settings SET local_enabled = $1", on)
}

func (s *Store) PutLoginProvider(ctx context.Context, p cp.LoginProvider) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO login_providers (id, name, kind, issuer_url, client_id, allowed, admin_role, enabled, require_acr, require_amr)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, coalesce($9::text[], '{}'), coalesce($10::text[], '{}'))
		ON CONFLICT (id) DO UPDATE SET name = $2, kind = $3, issuer_url = $4, client_id = $5, allowed = $6, admin_role = $7, enabled = $8,
			require_acr = EXCLUDED.require_acr, require_amr = EXCLUDED.require_amr`,
		p.ID, p.Name, p.Kind, p.IssuerURL, p.ClientID, p.Allowed, p.AdminRole, p.Enabled, p.RequireACR, p.RequireAMR)
	return mapErr(err)
}

func (s *Store) ListLoginProviders(ctx context.Context) ([]cp.LoginProvider, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, name, kind, issuer_url, client_id, allowed, admin_role, enabled, require_acr, require_amr
		FROM login_providers ORDER BY created_at, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []cp.LoginProvider{}
	for rows.Next() {
		var p cp.LoginProvider
		if err := rows.Scan(&p.ID, &p.Name, &p.Kind, &p.IssuerURL, &p.ClientID, &p.Allowed, &p.AdminRole, &p.Enabled, &p.RequireACR, &p.RequireAMR); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) DeleteLoginProvider(ctx context.Context, id string) error {
	return s.changeOne(ctx, "WITH groups AS (DELETE FROM login_groups WHERE provider = $1), scim AS (DELETE FROM directories WHERE provider = $1) DELETE FROM login_providers WHERE id = $1", id)
}
