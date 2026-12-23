package pgstore

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	cp "remote-agents/internal/controlplane"
)

// groupHolds diz se um grupo ainda responde pelo membro m: a ligação existe, o provedor
// está ligado e é o mesmo de quando ela foi feita, e o último login da pessoa confirmou. $2
// é o endereço do SSO da instalação.
const groupHolds = `m.from_group <> '' AND NOT m.group_unsure AND EXISTS (
	SELECT 1 FROM login_group_links l JOIN login_groups g ON g.provider = l.provider AND g.claim <> '' AND g.issuer <> ''
	WHERE l.provider = m.from_group AND l.team_id = m.team_id
	AND g.issuer = CASE l.provider WHEN '` + cp.SSOProvider + `' THEN $2 ELSE (SELECT issuer_url FROM login_providers p WHERE p.id = l.provider AND p.enabled) END)`

// PutGroupMember põe no time, ou muda o papel de, quem veio de um grupo.
func (s *Store) PutGroupMember(ctx context.Context, teamID, userID, provider string, role cp.TeamRole) error {
	err := s.changeOne(ctx, `INSERT INTO team_members (team_id, user_id, role, from_group)
		SELECT t.id, u.id, $3, $4 FROM teams t, users u WHERE t.id = $1 AND u.id::text = $2
			AND EXISTS (SELECT 1 FROM login_group_links WHERE provider = $4 AND team_id = $1 AND role = $3)
		ON CONFLICT (team_id, user_id) DO UPDATE SET role = $3, group_unsure = false WHERE team_members.from_group = $4`,
		teamID, userID, string(role), provider)
	if !errors.Is(err, cp.ErrNotFound) {
		return err
	}
	var other bool
	if err := s.pool.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM team_members WHERE team_id = $1 AND user_id::text = $2 AND from_group <> $3)", teamID, userID, provider).Scan(&other); err != nil {
		return err
	}
	if other {
		return cp.ErrConflict
	}
	return err
}

// UnsureGroups anota que o último login não trouxe os grupos.
func (s *Store) UnsureGroups(ctx context.Context, userID, provider string) error {
	_, err := s.pool.Exec(ctx, "UPDATE team_members SET group_unsure = true WHERE user_id::text = $1 AND from_group = $2", userID, provider)
	return err
}

// LoginGroups devolve as regras dos grupos de um provedor.
func (s *Store) LoginGroups(ctx context.Context, provider string) (cp.LoginGroups, error) {
	return s.loginGroups(ctx, s.pool, provider)
}

func (s *Store) loginGroups(ctx context.Context, db querier, provider string) (cp.LoginGroups, error) {
	g := cp.LoginGroups{Provider: provider, Links: []cp.GroupLink{}}
	issuer, enabled := s.SSOIssuer, true
	if provider != cp.SSOProvider {
		err := db.QueryRow(ctx, "SELECT issuer_url, enabled FROM login_providers WHERE id = $1", provider).Scan(&issuer, &enabled)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return g, err
		}
	}
	err := db.QueryRow(ctx, `SELECT claim, admin_group, issuer, problem, problem_at,
		(SELECT coalesce(jsonb_agg(jsonb_build_object('group', group_name, 'teamId', team_id, 'role', role)), '[]') FROM login_group_links l WHERE l.provider = g.provider)
		FROM login_groups g WHERE provider = $1`, provider).Scan(&g.Claim, &g.AdminGroup, &g.Issuer, &g.Problem, &g.ProblemAt, &g.Links)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return g, err
	}
	if provider != cp.SSOProvider && issuer == "" {
		return g, nil // apagado, com as regras dele
	}
	g.Judge(issuer, enabled)
	return g, nil
}

// PutLoginGroups troca as regras dos grupos de um provedor.
func (s *Store) PutLoginGroups(ctx context.Context, g cp.LoginGroups) error {
	return s.inTx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "INSERT INTO login_groups (provider) VALUES ($1) ON CONFLICT DO NOTHING", g.Provider); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "SELECT 1 FROM login_groups WHERE provider = $1 FOR UPDATE", g.Provider); err != nil {
			return err
		}
		// O endereço do provedor não muda enquanto as regras são guardadas para ele.
		if _, err := tx.Exec(ctx, "SELECT 1 FROM login_providers WHERE id = $1 FOR SHARE", g.Provider); err != nil {
			return err
		}
		now, err := s.loginGroups(ctx, tx, g.Provider)
		if err != nil {
			return err
		}
		if g.Revision != "" && g.Revision != now.Revision {
			return cp.ErrPolicyChanged
		}
		if _, err := tx.Exec(ctx, `UPDATE login_groups SET claim = $2, admin_group = $3, problem = '', problem_at = NULL, notified_at = NULL,
			issuer = CASE provider WHEN '`+cp.SSOProvider+`' THEN $4 ELSE coalesce((SELECT issuer_url FROM login_providers WHERE id = provider), '') END
			WHERE provider = $1`, g.Provider, g.Claim, g.AdminGroup, s.SSOIssuer); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "DELETE FROM login_group_links WHERE provider = $1", g.Provider); err != nil {
			return err
		}
		for _, l := range g.Links {
			tag, err := tx.Exec(ctx, "INSERT INTO login_group_links (provider, group_name, team_id, role) SELECT $1, $2, id, $4 FROM teams WHERE id = $3",
				g.Provider, l.Group, l.TeamID, string(l.Role))
			if err != nil {
				return mapErr(err)
			}
			if tag.RowsAffected() == 0 {
				return cp.ErrNotFound
			}
		}
		return nil
	})
}

// NoteGroupsProblem anota por que os grupos de alguém não foram lidos.
func (s *Store) NoteGroupsProblem(ctx context.Context, provider, problem string, at, since time.Time) (bool, error) {
	var due bool
	err := s.pool.QueryRow(ctx, `WITH old AS (SELECT notified_at IS NULL OR notified_at <= $4 AS due FROM login_groups WHERE provider = $1 FOR UPDATE)
		UPDATE login_groups SET problem = $2, problem_at = $3, notified_at = CASE WHEN old.due THEN $3 ELSE notified_at END
		FROM old WHERE provider = $1 RETURNING old.due`, provider, problem, at, since).Scan(&due)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return due, err
}

// ClearGroupsProblem apaga a anotação.
func (s *Store) ClearGroupsProblem(ctx context.Context, provider string) error {
	_, err := s.pool.Exec(ctx, "UPDATE login_groups SET problem = '', problem_at = NULL WHERE provider = $1", provider)
	return err
}
