package pgstore

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	cp "remote-agents/internal/controlplane"
)

const printCols = "id, sandbox_id, session, url, title, media_type, width, height, created_at"

// AddPrint guarda o print e apaga os mais antigos da sandbox, além de keep.
func (s *Store) AddPrint(ctx context.Context, p cp.Print, image []byte, keep int) error {
	return s.inTx(ctx, func(tx pgx.Tx) error {
		// A trava na sandbox põe em fila os prints dela: juntos, passariam do limite.
		tag, err := tx.Exec(ctx, `INSERT INTO sandbox_prints (id, sandbox_id, session, url, title, media_type, width, height, created_at, image)
			SELECT $1, id, $3, $4, $5, $6, $7, $8, $9, $10 FROM (SELECT id FROM sandboxes WHERE id = $2 FOR NO KEY UPDATE) s`,
			p.ID, p.SandboxID, p.Session, p.URL, p.Title, p.MediaType, p.Width, p.Height, p.CreatedAt, image)
		if err != nil {
			return mapErr(err)
		}
		if tag.RowsAffected() == 0 {
			return cp.ErrNotFound
		}
		_, err = tx.Exec(ctx, `DELETE FROM sandbox_prints WHERE id IN (
			SELECT id FROM sandbox_prints WHERE sandbox_id = $1 ORDER BY created_at DESC, id DESC OFFSET $2)`, p.SandboxID, keep)
		return err
	})
}

// Prints traz os prints da sandbox desde since, do mais novo para o mais antigo.
func (s *Store) Prints(ctx context.Context, sandboxID string, since time.Time) ([]cp.Print, error) {
	rows, err := s.pool.Query(ctx, "SELECT "+printCols+" FROM sandbox_prints WHERE sandbox_id = $1 AND created_at > $2 ORDER BY created_at DESC, id DESC", sandboxID, since)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[cp.Print])
}

// PrintImage traz um print da sandbox desde since, com a imagem.
func (s *Store) PrintImage(ctx context.Context, sandboxID, id string, since time.Time) (cp.Print, []byte, error) {
	var p cp.Print
	var image []byte
	err := s.pool.QueryRow(ctx, "SELECT "+printCols+", image FROM sandbox_prints WHERE sandbox_id = $1 AND id = $2 AND created_at > $3", sandboxID, id, since).
		Scan(&p.ID, &p.SandboxID, &p.Session, &p.URL, &p.Title, &p.MediaType, &p.Width, &p.Height, &p.CreatedAt, &image)
	return p, image, mapErr(err)
}

// DeletePrint apaga um print da sandbox.
func (s *Store) DeletePrint(ctx context.Context, sandboxID, id string) error {
	tag, err := s.pool.Exec(ctx, "DELETE FROM sandbox_prints WHERE sandbox_id = $1 AND id = $2", sandboxID, id)
	if err == nil && tag.RowsAffected() == 0 {
		return cp.ErrNotFound
	}
	return err
}

// MovePrints passa os prints de uma sandbox para a que a substitui.
func (s *Store) MovePrints(ctx context.Context, from, to string) error {
	_, err := s.pool.Exec(ctx, "UPDATE sandbox_prints SET sandbox_id = $2 WHERE sandbox_id = $1", from, to)
	return err
}

// PrunePrints apaga os prints até before das sandboxes do time; vazio, das pessoais.
func (s *Store) PrunePrints(ctx context.Context, teamID string, before time.Time) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM sandbox_prints p USING sandboxes s
		WHERE s.id = p.sandbox_id AND coalesce(s.team_id, '') = $1 AND p.created_at <= $2`, teamID, before)
	return err
}
