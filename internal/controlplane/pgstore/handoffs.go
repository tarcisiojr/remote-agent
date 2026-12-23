package pgstore

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	cp "remote-agents/internal/controlplane"
)

const (
	handoffCols = "id, sandbox_id, owner_id::text, user_id::text, coalesce(team_id, ''), title, branch, commit_id, summary, created_at, expires_at"
	// handoffMatch é o cp.HandoffFilter; os valores são os de handoffArgs.
	handoffMatch = "($1 = '' OR id = $1) AND ($2 = '' OR sandbox_id = $2) AND ($3 = '' OR user_id::text = $3)"
)

func handoffArgs(f cp.HandoffFilter) []any { return []any{f.ID, f.SandboxID, f.UserID} }

func collectHandoffs(rows pgx.Rows, err error) ([]cp.Handoff, error) {
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[cp.Handoff])
}

// PutHandoff grava uma oferta.
func (s *Store) PutHandoff(ctx context.Context, h cp.Handoff) error {
	tag, err := s.pool.Exec(ctx, `INSERT INTO handoffs (id, sandbox_id, owner_id, user_id, team_id, title, branch, commit_id, summary, created_at, expires_at)
		SELECT $1, id, $3::uuid, $4::uuid, nullif($5, ''), $6, $7, $8, $9, $10::timestamptz, $11::timestamptz FROM sandboxes WHERE id = $2`,
		h.ID, h.SandboxID, h.OwnerID, h.UserID, h.TeamID, h.Title, h.Branch, h.Commit, h.Summary, h.CreatedAt, h.ExpiresAt)
	if err == nil && tag.RowsAffected() == 0 {
		return cp.ErrNotFound
	}
	return mapErr(err)
}

// Handoffs traz as ofertas.
func (s *Store) Handoffs(ctx context.Context, f cp.HandoffFilter) ([]cp.Handoff, error) {
	return collectHandoffs(s.pool.Query(ctx, "SELECT "+handoffCols+" FROM handoffs WHERE "+handoffMatch+" ORDER BY created_at, id", handoffArgs(f)...))
}

// DeleteHandoffs apaga e devolve as ofertas.
func (s *Store) DeleteHandoffs(ctx context.Context, f cp.HandoffFilter) ([]cp.Handoff, error) {
	if f == (cp.HandoffFilter{}) {
		return []cp.Handoff{}, nil
	}
	return collectHandoffs(s.pool.Query(ctx, "DELETE FROM handoffs WHERE "+handoffMatch+" RETURNING "+handoffCols, handoffArgs(f)...))
}

// AcceptHandoff troca a oferta pela sandbox. Uma recusa, como a do limite, desfaz tudo:
// a oferta continua.
func (s *Store) AcceptHandoff(ctx context.Context, id string, now time.Time, sb cp.Sandbox, brief cp.SandboxBrief, quota cp.Quota) error {
	return s.inTx(ctx, func(tx pgx.Tx) error {
		// A trava da pessoa põe em fila os cliques repetidos.
		if err := lockOwner(ctx, tx, sb.OwnerID); err != nil {
			return err
		}
		// Sair do time trava o membro e depois apaga a oferta. Aqui também, nesta ordem.
		if _, err := tx.Exec(ctx, "SELECT 1 FROM team_members WHERE team_id = $1 AND user_id::text = $2 FOR KEY SHARE", sb.TeamID, sb.OwnerID); err != nil {
			return err
		}
		var found string
		err := tx.QueryRow(ctx, "DELETE FROM handoffs WHERE id = $1 AND user_id::text = $2 AND expires_at > $3 RETURNING id", id, sb.OwnerID, now).Scan(&found)
		if errors.Is(err, pgx.ErrNoRows) {
			return cp.ErrHandoffGone
		}
		if err != nil {
			return mapErr(err)
		}
		if err := s.createSandbox(ctx, tx, sb, quota); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, "INSERT INTO sandbox_briefs (sandbox_id, from_id, from_name, text, created_at) VALUES ($1, $2, $3, $4, $5)",
			sb.ID, brief.FromID, brief.FromName, brief.Text, brief.CreatedAt)
		return mapErr(err)
	})
}

// SandboxBrief é o resumo com que a sandbox nasceu.
func (s *Store) SandboxBrief(ctx context.Context, sandboxID string) (cp.SandboxBrief, error) {
	var b cp.SandboxBrief
	err := s.pool.QueryRow(ctx, "SELECT sandbox_id, coalesce(from_id::text, ''), from_name, text, created_at FROM sandbox_briefs WHERE sandbox_id = $1", sandboxID).
		Scan(&b.SandboxID, &b.FromID, &b.FromName, &b.Text, &b.CreatedAt)
	return b, mapErr(err)
}
