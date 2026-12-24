package pgstore

import (
	"context"

	"github.com/jackc/pgx/v5"

	cp "remote-agents/internal/controlplane"
)

const mcpServerCols = `i.id, i.level, coalesce(i.owner_id::text, ''), coalesce(i.team_id, ''), i.name, i.description, i.url, i.headers, i.tools,
	i.enabled, i.unattended, i.ready, i.seen, i.changed, i.noticed, i.version, coalesce(i.saved_by::text, ''), i.created_at, i.updated_at,
	i.auth, i.scopes, i.client_id, i.issuer, i.has_secret, i.login_host, i.login_resource, i.login_problem`

func scanMCPServer(row pgx.CollectableRow) (cp.MCPServer, error) {
	var s cp.MCPServer
	err := row.Scan(&s.ID, &s.Level, &s.OwnerID, &s.TeamID, &s.Name, &s.Description, &s.URL, &s.Headers, &s.Tools,
		&s.Enabled, &s.Unattended, &s.Ready, &s.Seen, &s.Changed, &s.Noticed, &s.Version, &s.SavedBy, &s.CreatedAt, &s.UpdatedAt,
		&s.Auth, &s.Scopes, &s.ClientID, &s.Issuer, &s.HasSecret, &s.LoginHost, &s.LoginResource, &s.LoginProblem)
	return s, err
}

// MCPServers traz os servidores dos perfis, por nome.
func (s *Store) MCPServers(ctx context.Context, refs []cp.ProfileRef) ([]cp.MCPServer, error) {
	out := []cp.MCPServer{}
	for _, ref := range refs {
		rows, err := s.pool.Query(ctx, "SELECT "+mcpServerCols+" FROM mcp_servers i WHERE "+inProfile+" ORDER BY i.name", refArgs(ref)...)
		if err != nil {
			return nil, err
		}
		list, err := pgx.CollectRows(rows, scanMCPServer)
		if err != nil {
			return nil, err
		}
		out = append(out, list...)
	}
	return out, nil
}

// GetMCPServer devolve um servidor.
func (s *Store) GetMCPServer(ctx context.Context, id string) (cp.MCPServer, error) {
	rows, err := s.pool.Query(ctx, "SELECT "+mcpServerCols+" FROM mcp_servers i WHERE i.id = $1", id)
	if err != nil {
		return cp.MCPServer{}, err
	}
	srv, err := pgx.CollectExactlyOneRow(rows, scanMCPServer)
	return srv, mapErr(err)
}

// lockMCPLevel deixa entrar um servidor por vez no perfil, para o limite valer.
func lockMCPLevel(ctx context.Context, tx pgx.Tx, ref cp.ProfileRef) error {
	if ref.Level == cp.ProfileOrg {
		_, err := tx.Exec(ctx, "SELECT 1 FROM organization FOR NO KEY UPDATE")
		return err
	}
	return lockHolder(ctx, tx, cp.Connection{OwnerID: ref.OwnerID, TeamID: ref.TeamID})
}

// CreateMCPServer grava um servidor novo, até o limite do perfil.
func (s *Store) CreateMCPServer(ctx context.Context, srv cp.MCPServer, limit int) error {
	return s.inTx(ctx, func(tx pgx.Tx) error {
		if err := lockMCPLevel(ctx, tx, srv.ProfileRef); err != nil {
			return err
		}
		var total int
		if err := tx.QueryRow(ctx, "SELECT count(*) FROM mcp_servers i WHERE "+inProfile, refArgs(srv.ProfileRef)...).Scan(&total); err != nil {
			return err
		}
		if total >= limit {
			return cp.ErrMCPLimit
		}
		_, err := tx.Exec(ctx, `INSERT INTO mcp_servers (id, level, owner_id, team_id, name, description, url, headers, tools, enabled, unattended, ready, saved_by, auth, scopes, client_id, issuer, has_secret, login_host, login_resource)
			VALUES ($1, $2, NULLIF($3, '')::uuid, NULLIF($4, ''), $5, $6, $7, coalesce($8, '{}'::text[]), coalesce($9, '{}'::text[]), $10, $11, $12, NULLIF($13, '')::uuid, coalesce(NULLIF($14, ''), 'headers'), coalesce($15, '{}'::text[]), $16, $17, $18, $19, $20)`,
			srv.ID, srv.Level, srv.OwnerID, srv.TeamID, srv.Name, srv.Description, srv.URL, srv.Headers, srv.Tools, srv.Enabled, srv.Unattended, srv.Ready, srv.SavedBy,
			srv.Auth, srv.Scopes, srv.ClientID, srv.Issuer, srv.HasSecret, srv.LoginHost, srv.LoginResource)
		return mapErr(err)
	})
}

// UpdateMCPServer troca tudo, menos o perfil, a data de criação e LoginProblem.
func (s *Store) UpdateMCPServer(ctx context.Context, srv cp.MCPServer) error {
	return s.changeOne(ctx, `UPDATE mcp_servers SET name = $2, description = $3, url = $4, headers = coalesce($5, '{}'::text[]), tools = coalesce($6, '{}'::text[]),
		enabled = $7, unattended = $8, ready = $9, seen = coalesce($10, '{}'::jsonb), changed = coalesce($11, '{}'::text[]), saved_by = NULLIF($12, '')::uuid, noticed = $13,
		auth = coalesce(NULLIF($14, ''), 'headers'), scopes = coalesce($15, '{}'::text[]), client_id = $16, issuer = $17,
		has_secret = $18, login_host = $19, login_resource = $20, updated_at = clock_timestamp() WHERE id = $1`,
		srv.ID, srv.Name, srv.Description, srv.URL, srv.Headers, srv.Tools, srv.Enabled, srv.Unattended, srv.Ready, srv.Seen, srv.Changed, srv.SavedBy, srv.Noticed,
		srv.Auth, srv.Scopes, srv.ClientID, srv.Issuer, srv.HasSecret, srv.LoginHost, srv.LoginResource)
}

// ReadyMCPServer diz que o cofre tem os cabeçalhos.
func (s *Store) ReadyMCPServer(ctx context.Context, id string) error {
	return s.changeOne(ctx, "UPDATE mcp_servers SET ready = true, version = version + 1 WHERE id = $1", id)
}

// SetMCPServerTools guarda o resumo das ferramentas e as que mudaram.
func (s *Store) SetMCPServerTools(ctx context.Context, id string, seen map[string]string, changed []string, noticed bool) error {
	return s.changeOne(ctx, "UPDATE mcp_servers SET seen = coalesce($2, '{}'::jsonb), changed = coalesce($3, '{}'::text[]), noticed = $4 WHERE id = $1", id, seen, changed, noticed)
}

// SetMCPLoginProblem guarda por que os logins não se renovam.
func (s *Store) SetMCPLoginProblem(ctx context.Context, id, problem string) (bool, error) {
	tag, err := s.pool.Exec(ctx, "UPDATE mcp_servers SET login_problem = $2 WHERE id = $1 AND login_problem <> $2", id, problem)
	return tag.RowsAffected() > 0, err
}

// DeleteMCPServer apaga o registro; os cabeçalhos são do cofre.
func (s *Store) DeleteMCPServer(ctx context.Context, id string) error {
	return s.changeOne(ctx, "DELETE FROM mcp_servers WHERE id = $1", id)
}
