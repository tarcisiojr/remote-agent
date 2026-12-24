package pgstore

import (
	"context"

	"github.com/jackc/pgx/v5"

	cp "remote-agents/internal/controlplane"
)

const mcpLoginCols = "id, server_id, user_id::text, url, issuer, scopes, wanted, reconnect, ends_at, unattended, created_at, updated_at"

func scanMCPLogin(row pgx.CollectableRow) (cp.MCPLogin, error) {
	var l cp.MCPLogin
	err := row.Scan(&l.ID, &l.ServerID, &l.UserID, &l.URL, &l.Issuer, &l.Scopes, &l.Wanted, &l.Reconnect, &l.EndsAt, &l.Unattended, &l.CreatedAt, &l.UpdatedAt)
	return l, err
}

func (s *Store) mcpLogins(ctx context.Context, where string, args ...any) ([]cp.MCPLogin, error) {
	rows, err := s.pool.Query(ctx, "SELECT "+mcpLoginCols+" FROM mcp_logins WHERE "+where+" ORDER BY created_at, id", args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanMCPLogin)
}

// MCPLogins traz as conexões de uma pessoa.
func (s *Store) MCPLogins(ctx context.Context, userID string) ([]cp.MCPLogin, error) {
	return s.mcpLogins(ctx, "user_id = $1", userID)
}

// MCPServerLogins traz as conexões a um servidor.
func (s *Store) MCPServerLogins(ctx context.Context, serverID string) ([]cp.MCPLogin, error) {
	return s.mcpLogins(ctx, "server_id = $1", serverID)
}

// GetMCPLogin devolve a conexão da pessoa ao servidor.
func (s *Store) GetMCPLogin(ctx context.Context, serverID, userID string) (cp.MCPLogin, error) {
	list, err := s.mcpLogins(ctx, "server_id = $1 AND user_id = $2", serverID, userID)
	if err == nil && len(list) == 0 {
		err = cp.ErrNotFound
	}
	if err != nil {
		return cp.MCPLogin{}, err
	}
	return list[0], nil
}

// PutMCPLogin cria ou troca a conexão da pessoa ao servidor.
func (s *Store) PutMCPLogin(ctx context.Context, l cp.MCPLogin) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO mcp_logins (id, server_id, user_id, url, issuer, scopes, wanted, reconnect, ends_at, unattended)
		VALUES ($1, $2, $3, $4, $5, coalesce($6, '{}'::text[]), coalesce($7, '{}'::text[]), $8, $9, $10)
		ON CONFLICT (server_id, user_id) DO UPDATE SET url = excluded.url, issuer = excluded.issuer, scopes = excluded.scopes, wanted = excluded.wanted,
			reconnect = excluded.reconnect, ends_at = excluded.ends_at, unattended = excluded.unattended, updated_at = clock_timestamp()`,
		l.ID, l.ServerID, l.UserID, l.URL, l.Issuer, l.Scopes, l.Wanted, l.Reconnect, l.EndsAt, l.Unattended)
	if missingParent(err) {
		return cp.ErrNotFound
	}
	return mapErr(err)
}

// DeleteMCPLogin apaga a conexão; os tokens são do cofre.
func (s *Store) DeleteMCPLogin(ctx context.Context, id string) error {
	return s.changeOne(ctx, "DELETE FROM mcp_logins WHERE id = $1", id)
}
