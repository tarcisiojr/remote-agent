package pgstore

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	cp "remote-agents/internal/controlplane"
)

// SetTriggerFix liga, muda ou desliga a correção do CI do gatilho.
func (s *Store) SetTriggerFix(ctx context.Context, id string, f *cp.TriggerFix) error {
	return s.changeOne(ctx, "UPDATE triggers SET fix = $2 WHERE id = $1", id, f)
}

const fixCols = "id, task_id, iid, branch, state, attempts, check_at, created_at, updated_at, version, data"

// PutFix grava o acompanhamento se ninguém o mudou desde que foi lido.
func (s *Store) PutFix(ctx context.Context, f cp.ChangeFix) (int, error) {
	if f.Version == 0 {
		_, err := s.pool.Exec(ctx, `INSERT INTO change_fixes (id, task_id, iid, branch, state, attempts, check_at, version, data)
			VALUES ($1, $2, $3, $4, $5, $6, $7, 1, $8)`, f.ID, f.TaskID, f.IID, f.Branch, f.State, f.Attempts, f.CheckAt, f.FixData)
		if missingParent(err) {
			return 0, cp.ErrNotFound
		}
		return 1, mapErr(err)
	}
	tag, err := s.pool.Exec(ctx, `UPDATE change_fixes SET state = $2, attempts = $3, check_at = $4, data = $5,
		version = version + 1, updated_at = now() WHERE id = $1 AND version = $6`, f.ID, f.State, f.Attempts, f.CheckAt, f.FixData, f.Version)
	if err != nil {
		return 0, mapErr(err)
	}
	if tag.RowsAffected() == 1 {
		return f.Version + 1, nil
	}
	if _, err := s.GetFix(ctx, f.ID); err != nil {
		return 0, err
	}
	return 0, cp.ErrConflict
}

func fixFields(f *cp.ChangeFix) []any {
	return []any{&f.ID, &f.TaskID, &f.IID, &f.Branch, &f.State, &f.Attempts, &f.CheckAt, &f.CreatedAt, &f.UpdatedAt, &f.Version, &f.FixData}
}

func (s *Store) fixes(ctx context.Context, where string, args ...any) ([]cp.ChangeFix, error) {
	rows, err := s.pool.Query(ctx, "SELECT "+fixCols+" FROM change_fixes WHERE "+where, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (cp.ChangeFix, error) {
		var f cp.ChangeFix
		err := row.Scan(fixFields(&f)...)
		return f, err
	})
}

// GetFix devolve um acompanhamento.
func (s *Store) GetFix(ctx context.Context, id string) (cp.ChangeFix, error) {
	list, err := s.fixes(ctx, "id = $1", id)
	if err == nil && len(list) == 0 {
		err = cp.ErrNotFound
	}
	if err != nil {
		return cp.ChangeFix{}, err
	}
	return list[0], nil
}

// DueFixes traz os que passaram da hora de olhar.
func (s *Store) DueFixes(ctx context.Context, now time.Time, limit int) ([]cp.ChangeFix, error) {
	return s.fixes(ctx, "check_at <= $1 ORDER BY check_at, id LIMIT $2", now, limit)
}

// WakeFixes adianta a hora dos abertos no branch. A versão não muda: quem está olhando
// agora grava a hora dele, e a consulta seguinte vê o que faltar.
func (s *Store) WakeFixes(ctx context.Context, triggerID, branch string, at time.Time) (int, error) {
	tag, err := s.pool.Exec(ctx, `UPDATE change_fixes f SET check_at = least(coalesce(f.check_at, $3), $3) FROM tasks t
		WHERE t.id = f.task_id AND t.trigger_id = $1 AND f.branch = $2 AND f.state IN ('watching', 'working')`, triggerID, branch, at)
	return int(tag.RowsAffected()), err
}

// HeldFixes traz os que esperam lugar. A tela da fila a repete a cada poucos segundos: o
// filtro é o do índice change_fixes_held.
func (s *Store) HeldFixes(ctx context.Context) ([]cp.HeldFix, error) {
	rows, err := s.pool.Query(ctx, `SELECT f.*, t.trigger_id, t.title
		FROM (SELECT `+fixCols+` FROM change_fixes WHERE state = 'watching' AND data ->> 'waits' <> '') f
		JOIN tasks t ON t.id = f.task_id ORDER BY f.created_at, f.id`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (cp.HeldFix, error) {
		var f cp.HeldFix
		err := row.Scan(append(fixFields(&f.ChangeFix), &f.TriggerID, &f.Title)...)
		return f, err
	})
}

// SendingFixes traz os que ficaram com o aviso a caminho.
func (s *Store) SendingFixes(ctx context.Context) ([]cp.ChangeFix, error) {
	return s.fixes(ctx, "state = 'sending' ORDER BY created_at, id")
}

// TaskFixes traz os das tarefas.
func (s *Store) TaskFixes(ctx context.Context, taskIDs []string) ([]cp.ChangeFix, error) {
	return s.fixes(ctx, "task_id = ANY($1) ORDER BY created_at DESC, id", taskIDs)
}
