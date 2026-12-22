package pgstore

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	cp "remote-agents/internal/controlplane"
)

func (s *Store) MemoryEnabled(ctx context.Context, userID string) (bool, error) {
	var on bool
	err := s.pool.QueryRow(ctx, "SELECT memory_enabled FROM users WHERE id::text = $1", userID).Scan(&on)
	return on, mapErr(err)
}

func (s *Store) SetMemoryEnabled(ctx context.Context, userID string, on bool) error {
	return s.changeOne(ctx, "UPDATE users SET memory_enabled = $2 WHERE id::text = $1", userID, on)
}

func (s *Store) CreateMemory(ctx context.Context, m cp.Memory) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO memories (id, owner_id, repo, title, summary, content, by_agent, sandbox_id, team_id)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, NULLIF($9, ''))`,
		m.ID, m.OwnerID, m.Repo, m.Title, m.Summary, m.Content, m.ByAgent, m.SandboxID, m.TeamID)
	return mapErr(err)
}

func (s *Store) UpdateMemory(ctx context.Context, m cp.Memory) error {
	return s.changeOne(ctx, `UPDATE memories SET title = $3, summary = $4, content = $5, by_agent = $6,
		sandbox_id = $7, updated_at = now() WHERE id = $1 AND owner_id::text = $2`,
		m.ID, m.OwnerID, m.Title, m.Summary, m.Content, m.ByAgent, m.SandboxID)
}

const memoryCols = "id, owner_id::text, repo, title, summary, content, by_agent, sandbox_id, created_at, updated_at, coalesce(team_id, '')"

func scanMemory(row pgx.Row) (cp.Memory, error) {
	var m cp.Memory
	err := row.Scan(&m.ID, &m.OwnerID, &m.Repo, &m.Title, &m.Summary, &m.Content, &m.ByAgent,
		&m.SandboxID, &m.CreatedAt, &m.UpdatedAt, &m.TeamID)
	return m, mapErr(err)
}

func (s *Store) GetMemory(ctx context.Context, id string) (cp.Memory, error) {
	return scanMemory(s.pool.QueryRow(ctx, "SELECT "+memoryCols+" FROM memories WHERE id = $1", id))
}

func (s *Store) ListMemories(ctx context.Context, reach cp.Reach) ([]cp.Memory, error) {
	rows, err := s.pool.Query(ctx, "SELECT "+memoryCols+" FROM memories WHERE "+withinReach+" ORDER BY repo, updated_at DESC, id", reachArgs(reach)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []cp.Memory{}
	for rows.Next() {
		m, err := scanMemory(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *Store) DeleteMemory(ctx context.Context, ownerID, id string) error {
	return s.changeOne(ctx, "DELETE FROM memories WHERE id = $1 AND owner_id::text = $2", id, ownerID)
}

// changeOne executa uma escrita que precisa atingir um registro.
func (s *Store) changeOne(ctx context.Context, sql string, args ...any) error {
	var tag pgconn.CommandTag
	err := retryDeadlock(func() (err error) {
		tag, err = s.pool.Exec(ctx, sql, args...)
		return err
	})
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return cp.ErrNotFound
	}
	return nil
}
