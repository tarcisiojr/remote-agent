package pgstore

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	cp "remote-agents/internal/controlplane"
)

// SetTriggerPrints liga, muda ou desliga a publicação de prints pelo agente.
func (s *Store) SetTriggerPrints(ctx context.Context, id string, p *cp.TriggerPrints) error {
	return s.changeOne(ctx, "UPDATE triggers SET prints = $2 WHERE id = $1", id, p)
}

// AddPrintPost reserva a publicação de um print num MR.
func (s *Store) AddPrintPost(ctx context.Context, p cp.PrintPost, limit int, stale time.Time) error {
	return s.inTx(ctx, func(tx pgx.Tx) error {
		// A trava na sandbox põe em fila as publicações dela: juntas, passariam do limite.
		var id string
		if err := tx.QueryRow(ctx, "SELECT id FROM sandboxes WHERE id = $1 FOR NO KEY UPDATE", p.SandboxID).Scan(&id); err != nil {
			return mapErr(err)
		}
		var posted bool
		var byAgent int
		err := tx.QueryRow(ctx, `SELECT coalesce(bool_or(print_id = $3 AND (published_at IS NOT NULL OR created_at > $4)), false), count(*) FILTER (WHERE by_agent)
			FROM print_posts WHERE sandbox_id = $1 AND url = $2`, p.SandboxID, p.URL, p.PrintID, stale).Scan(&posted, &byAgent)
		switch {
		case err != nil:
			return err
		case posted:
			return cp.ErrPrintPosted
		case p.ByAgent && byAgent >= limit:
			return cp.ErrPrintPostLimit
		}
		_, err = tx.Exec(ctx, "INSERT INTO print_posts (id, sandbox_id, print_id, ref, url, by_agent, created_at) VALUES ($1, $2, $3, $4, $5, $6, $7)",
			p.ID, p.SandboxID, p.PrintID, p.Ref, p.URL, p.ByAgent, p.CreatedAt)
		return mapErr(err)
	})
}

// FinishPrintPost registra que o print saiu.
func (s *Store) FinishPrintPost(ctx context.Context, id string, at time.Time) error {
	return s.changeOne(ctx, "UPDATE print_posts SET published_at = $2 WHERE id = $1", id, at)
}

// DropPrintPost desfaz a reserva do que não saiu.
func (s *Store) DropPrintPost(ctx context.Context, id string) error {
	_, err := s.pool.Exec(ctx, "DELETE FROM print_posts WHERE id = $1 AND published_at IS NULL", id)
	return err
}

// PrintPosts traz o que saiu da sandbox, do mais novo para o mais antigo.
func (s *Store) PrintPosts(ctx context.Context, sandboxID string) ([]cp.PrintPost, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, sandbox_id, print_id, ref, url, by_agent, created_at, published_at FROM print_posts
		WHERE sandbox_id = $1 AND published_at IS NOT NULL ORDER BY published_at DESC, id`, sandboxID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[cp.PrintPost])
}
