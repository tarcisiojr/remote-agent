package pgstore

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	cp "remote-agents/internal/controlplane"
)

// groupHolds diz se um grupo ainda responde pelo membro m: a ligação existe, o provedor
// está ligado e o último login da pessoa confirmou.
const groupHolds = `m.from_group <> '' AND NOT m.group_unsure AND EXISTS (
	SELECT 1 FROM login_group_links l JOIN login_groups g ON g.provider = l.provider AND g.claim <> ''
	WHERE l.provider = m.from_group AND l.team_id = m.team_id
	AND (l.provider = '` + cp.SSOProvider + `' OR EXISTS (SELECT 1 FROM login_providers p WHERE p.id = l.provider AND p.enabled)))`

// PutGroupMember põe no time, ou muda o papel de, quem veio de um grupo.
func (s *Store) PutGroupMember(ctx context.Context, teamID, userID, provider string, role cp.TeamRole) error {
	err := s.changeOne(ctx, `INSERT INTO team_members (team_id, user_id, role, from_group)
		SELECT t.id, u.id, $3, $4 FROM teams t, users u WHERE t.id = $1 AND u.id::text = $2
		ON CONFLICT (team_id, user_id) DO UPDATE SET role = $3, group_unsure = false WHERE team_members.from_group = $4`,
		teamID, userID, string(role), provider)
	if !errors.Is(err, cp.ErrNotFound) {
		return err
	}
	var member bool
	if err := s.pool.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM team_members WHERE team_id = $1 AND user_id::text = $2)", teamID, userID).Scan(&member); err != nil {
		return err
	}
	if member {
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
	g := cp.LoginGroups{Provider: provider, Links: []cp.GroupLink{}}
	err := s.pool.QueryRow(ctx, `SELECT claim, admin_group, problem, problem_at,
		(SELECT coalesce(jsonb_agg(jsonb_build_object('group', group_name, 'teamId', team_id, 'role', role)), '[]') FROM login_group_links l WHERE l.provider = g.provider)
		FROM login_groups g WHERE provider = $1`, provider).Scan(&g.Claim, &g.AdminGroup, &g.Problem, &g.ProblemAt, &g.Links)
	if errors.Is(err, pgx.ErrNoRows) {
		return g, nil
	}
	g.Sort()
	return g, err
}

// PutLoginGroups troca as regras dos grupos de um provedor.
func (s *Store) PutLoginGroups(ctx context.Context, g cp.LoginGroups) error {
	return s.inTx(ctx, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO login_groups (provider, claim, admin_group) VALUES ($1, $2, $3)
			ON CONFLICT (provider) DO UPDATE SET claim = $2, admin_group = $3, problem = '', problem_at = NULL`, g.Provider, g.Claim, g.AdminGroup)
		if err != nil {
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

// PauseLoginGroups faz os grupos deixarem de valer, sem apagar as ligações.
func (s *Store) PauseLoginGroups(ctx context.Context, provider string) error {
	_, err := s.pool.Exec(ctx, "UPDATE login_groups SET claim = '', admin_group = '' WHERE provider = $1", provider)
	return err
}

// NoteGroupsProblem anota por que os grupos de alguém não foram lidos.
func (s *Store) NoteGroupsProblem(ctx context.Context, provider, problem string, at, since time.Time) (bool, error) {
	tag, err := s.pool.Exec(ctx, `UPDATE login_groups SET problem = $2, problem_at = $3
		WHERE provider = $1 AND (problem_at IS NULL OR problem_at <= $4)`, provider, problem, at, since)
	return tag.RowsAffected() > 0, err
}
