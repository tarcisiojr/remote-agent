package pgstore

import (
	"context"

	"github.com/jackc/pgx/v5"

	cp "remote-agents/internal/controlplane"
)

// AgentLogins são os de uma pessoa, por agente.
func (s *Store) AgentLogins(ctx context.Context, userID string) ([]cp.AgentLogin, error) {
	rows, err := s.pool.Query(ctx, "SELECT agent, version, data FROM agent_logins WHERE user_id = $1 ORDER BY agent", userID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (cp.AgentLogin, error) {
		var l cp.AgentLogin
		err := row.Scan(&l.Agent, &l.Version, &l.AgentLoginData)
		return l, err
	})
}

// PutAgentLogin grava se ninguém mudou desde que foi lido.
func (s *Store) PutAgentLogin(ctx context.Context, userID string, l cp.AgentLogin) error {
	query, args := "UPDATE agent_logins SET version = version + 1, data = $3 WHERE user_id = $1 AND agent = $2 AND version = $4", []any{userID, l.Agent, l.AgentLoginData, l.Version}
	if l.Version == 0 {
		query, args = "INSERT INTO agent_logins (user_id, agent, version, data) VALUES ($1, $2, 1, $3) ON CONFLICT (user_id, agent) DO NOTHING", args[:3]
	}
	tag, err := s.pool.Exec(ctx, query, args...)
	switch {
	case missingParent(err):
		return cp.ErrNotFound
	case err != nil:
		return mapErr(err)
	case tag.RowsAffected() == 0:
		return cp.ErrConflict
	}
	return nil
}
