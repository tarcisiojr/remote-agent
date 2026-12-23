package pgstore

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	cp "remote-agents/internal/controlplane"
)

const printPostCols = "id, sandbox_id, print_id, ref, url, by_agent, created_at, sent_at, published_at, upload"

// SetTriggerPrints liga, muda ou desliga a publicação de prints pelo agente.
func (s *Store) SetTriggerPrints(ctx context.Context, id string, p *cp.TriggerPrints) error {
	return s.changeOne(ctx, "UPDATE triggers SET prints = $2 WHERE id = $1", id, p)
}

// AddPrintPost reserva a publicação de um print num MR, ou retoma a que ficou sem confirmação.
func (s *Store) AddPrintPost(ctx context.Context, p cp.PrintPost, limit int, since, stale time.Time) (cp.PrintPost, error) {
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		// A trava na sandbox põe em fila as publicações dela: juntas, passariam do limite.
		var id string
		if err := tx.QueryRow(ctx, "SELECT id FROM sandboxes WHERE id = $1 FOR NO KEY UPDATE", p.SandboxID).Scan(&id); err != nil {
			return mapErr(err)
		}
		if err := tx.QueryRow(ctx, "SELECT id FROM sandbox_prints WHERE sandbox_id = $1 AND id = $2 AND created_at > $3 FOR KEY SHARE", p.SandboxID, p.PrintID, since).Scan(&id); err != nil {
			return mapErr(err)
		}
		if _, err := tx.Exec(ctx, "DELETE FROM print_posts WHERE sandbox_id = $1 AND sent_at IS NULL AND created_at <= $2", p.SandboxID, stale); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, "SELECT "+printPostCols+" FROM print_posts WHERE sandbox_id = $1 AND url = $2", p.SandboxID, p.URL)
		if err != nil {
			return err
		}
		list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[cp.PrintPost])
		if err != nil {
			return err
		}
		var resumed bool
		if p, resumed, err = cp.ReservePrintPost(list, p, limit, stale); err != nil {
			return err
		}
		if resumed {
			_, err = tx.Exec(ctx, "UPDATE print_posts SET sent_at = $2, by_agent = $3 WHERE id = $1", p.ID, p.SentAt, p.ByAgent)
			return err
		}
		_, err = tx.Exec(ctx, "INSERT INTO print_posts (id, sandbox_id, print_id, ref, url, by_agent, created_at) VALUES ($1, $2, $3, $4, $5, $6, $7)",
			p.ID, p.SandboxID, p.PrintID, p.Ref, p.URL, p.ByAgent, p.CreatedAt)
		return mapErr(err)
	})
	if err != nil {
		return cp.PrintPost{}, err
	}
	return p, nil
}

// SendPrintPost registra que o comentário pode sair a partir de agora.
func (s *Store) SendPrintPost(ctx context.Context, id, upload string, at time.Time) error {
	return s.changeOne(ctx, "UPDATE print_posts SET sent_at = $2, upload = $3 WHERE id = $1", id, at, upload)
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
	rows, err := s.pool.Query(ctx, `SELECT `+printPostCols+` FROM print_posts
		WHERE sandbox_id = $1 AND published_at IS NOT NULL ORDER BY published_at DESC, id`, sandboxID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[cp.PrintPost])
}
