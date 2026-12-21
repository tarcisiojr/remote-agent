package pgstore

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	cp "remote-agents/internal/controlplane"
)

// AgentSettings devolve nil quando o administrador não mudou nada.
func (s *Store) AgentSettings(ctx context.Context) (*cp.AgentSettings, error) {
	var a cp.AgentSettings
	err := s.pool.QueryRow(ctx, "SELECT settings FROM platform_agents").Scan(&a)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return &a, err
}

// SetAgentSettings guarda os agentes homologados; nil volta aos da instalação.
func (s *Store) SetAgentSettings(ctx context.Context, a *cp.AgentSettings) error {
	if a == nil {
		_, err := s.pool.Exec(ctx, "DELETE FROM platform_agents")
		return err
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO platform_agents (settings) VALUES ($1)
		ON CONFLICT (id) DO UPDATE SET settings = $1, updated_at = now()`, a)
	return err
}
