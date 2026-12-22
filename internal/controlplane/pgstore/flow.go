package pgstore

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	cp "remote-agents/internal/controlplane"
)

// SetTriggerFlow troca o fluxo e, junto, os cartões que ele acompanha.
func (s *Store) SetTriggerFlow(ctx context.Context, id string, f *cp.Flow, seen []cp.FlowCard) error {
	return s.inTx(ctx, func(tx pgx.Tx) error {
		var old *cp.Flow
		if err := tx.QueryRow(ctx, "SELECT flow FROM triggers WHERE id = $1 FOR UPDATE", id).Scan(&old); err != nil {
			return mapErr(err)
		}
		if _, err := tx.Exec(ctx, "UPDATE triggers SET flow = $2, flow_error = '' WHERE id = $1", id, f); err != nil {
			return err
		}
		same := old != nil && f != nil && old.BoardID == f.BoardID
		if _, err := tx.Exec(ctx, "DELETE FROM flow_cards WHERE trigger_id = $1 AND (stage = '' OR NOT $2)", id, same); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE flow_cards SET tries = 0, disputes = 0, next_try = now() WHERE trigger_id = $1", id); err != nil {
			return err
		}
		for _, c := range seen {
			c.TriggerID = id
			if _, err := tx.Exec(ctx, putFlowCard+" ON CONFLICT DO NOTHING", flowCardArgs(c)...); err != nil {
				return mapErr(err)
			}
		}
		return nil
	})
}

// SetFlowError guarda o que impede o fluxo de andar.
func (s *Store) SetFlowError(ctx context.Context, id, text string) error {
	return s.changeOne(ctx, "UPDATE triggers SET flow_error = $2 WHERE id = $1", id, text)
}

// FlowTriggers traz os gatilhos com fluxo.
func (s *Store) FlowTriggers(ctx context.Context) ([]cp.Trigger, error) {
	return s.triggers(ctx, "flow IS NOT NULL")
}

const flowCardCols = "trigger_id, issue_iid, seen, seen_at, closed, stage, want, tries, next_try, paused, change, disputes, ending"

const putFlowCard = "INSERT INTO flow_cards (" + flowCardCols + ") VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)"

func flowCardArgs(c cp.FlowCard) []any {
	return []any{c.TriggerID, c.IssueIID, c.Seen, c.SeenAt, c.Closed, c.Stage, c.Want, c.Tries, c.NextTry, c.Paused, c.Change, c.Disputes, c.Ending}
}

func (s *Store) flowCards(ctx context.Context, where string, args ...any) ([]cp.FlowCard, error) {
	rows, err := s.pool.Query(ctx, "SELECT "+flowCardCols+" FROM flow_cards WHERE "+where, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[cp.FlowCard])
}

// FlowCards traz os cartões do gatilho; com issues, só os delas.
func (s *Store) FlowCards(ctx context.Context, triggerID string, issues ...int) ([]cp.FlowCard, error) {
	return s.flowCards(ctx, "trigger_id = $1 AND ($2::integer[] IS NULL OR issue_iid = ANY ($2)) ORDER BY issue_iid", triggerID, issues)
}

// FlowCard devolve um cartão.
func (s *Store) FlowCard(ctx context.Context, triggerID string, iid int) (cp.FlowCard, error) {
	list, err := s.flowCards(ctx, "trigger_id = $1 AND issue_iid = $2", triggerID, iid)
	if err == nil && len(list) == 0 {
		err = cp.ErrNotFound
	}
	if err != nil {
		return cp.FlowCard{}, err
	}
	return list[0], nil
}

// PutFlowCard grava o cartão.
func (s *Store) PutFlowCard(ctx context.Context, c cp.FlowCard) error {
	_, err := s.pool.Exec(ctx, putFlowCard+` ON CONFLICT (trigger_id, issue_iid) DO UPDATE SET seen = $3, seen_at = $4, closed = $5,
		stage = $6, want = $7, tries = $8, next_try = $9, paused = $10, change = $11, disputes = $12, ending = $13`, flowCardArgs(c)...)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.SQLState() == "23503" {
		return cp.ErrNotFound // o gatilho foi apagado
	}
	return err
}

// DeleteFlowCard esquece o cartão.
func (s *Store) DeleteFlowCard(ctx context.Context, triggerID string, iid int) error {
	_, err := s.pool.Exec(ctx, "DELETE FROM flow_cards WHERE trigger_id = $1 AND issue_iid = $2", triggerID, iid)
	return err
}

// DueFlowCards traz os cartões que falta mover.
func (s *Store) DueFlowCards(ctx context.Context, now time.Time) ([]cp.FlowCard, error) {
	return s.flowCards(ctx, "want <> '' AND next_try <= $1 ORDER BY next_try, issue_iid", now)
}
