package pgstore

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	cp "remote-agents/internal/controlplane"
)

const priceQuery = "SELECT currency, cpu_hour, gb_hour, time_zone FROM usage_price"

// UsagePrice devolve nil sem preço.
func (s *Store) UsagePrice(ctx context.Context) (*cp.Price, error) {
	return readPrice(s.pool.QueryRow(ctx, priceQuery))
}

func readPrice(row pgx.Row) (*cp.Price, error) {
	var p cp.Price
	err := row.Scan(&p.Currency, &p.CPUHour, &p.GBHour, &p.TimeZone)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return &p, err
}

// SetUsagePrice guarda o preço; nil o remove. Se ele muda, os avisos recomeçam. A
// linha do preço é travada antes das verbas, como em MarkBudget.
func (s *Store) SetUsagePrice(ctx context.Context, p *cp.Price) error {
	return s.inTx(ctx, func(tx pgx.Tx) error {
		old, err := readPrice(tx.QueryRow(ctx, priceQuery+" FOR UPDATE"))
		if err != nil {
			return err
		}
		if p == nil {
			_, err = tx.Exec(ctx, "DELETE FROM usage_price")
		} else {
			_, err = tx.Exec(ctx, `INSERT INTO usage_price (currency, cpu_hour, gb_hour, time_zone) VALUES ($1, $2, $3, $4)
				ON CONFLICT (one) DO UPDATE SET currency = $1, cpu_hour = $2, gb_hour = $3, time_zone = $4`, p.Currency, p.CPUHour, p.GBHour, p.TimeZone)
		}
		if err != nil || !cp.Repriced(old, p) {
			return err
		}
		_, err = tx.Exec(ctx, "UPDATE team_budgets SET noticed_level = 0 WHERE noticed_level > 0")
		return err
	})
}

// TeamBudgets traz a verba e a quota de cada time que tem uma das duas.
func (s *Store) TeamBudgets(ctx context.Context) ([]cp.TeamBudget, error) {
	rows, err := s.pool.Query(ctx, "SELECT team_id, coalesce(amount, 0), block, coalesce(running, 0) FROM team_budgets ORDER BY team_id")
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[cp.TeamBudget])
}

// SetTeamBudget troca a verba e a quota do time.
func (s *Store) SetTeamBudget(ctx context.Context, b cp.TeamBudget) error {
	if b.Amount == 0 && b.Running == 0 {
		_, err := s.pool.Exec(ctx, "DELETE FROM team_budgets WHERE team_id = $1", b.TeamID)
		return err
	}
	return s.changeOne(ctx, `INSERT INTO team_budgets (team_id, amount, block, running) SELECT id, nullif($2::bigint, 0), $3, nullif($4::integer, 0) FROM teams WHERE id = $1
		ON CONFLICT (team_id) DO UPDATE SET amount = excluded.amount, block = excluded.block, running = excluded.running,
			noticed_level = CASE WHEN team_budgets.amount = excluded.amount THEN team_budgets.noticed_level ELSE 0 END`, b.TeamID, b.Amount, b.Block, b.Running)
}

// MarkBudget registra o nível avisado, se ele ainda não foi. Um mês que volta, porque
// o fuso mudou, conta como avisado. O FOR SHARE espera um preço que está mudando: ou
// ele já não é p, ou a mudança vem depois e zera esta marca.
func (s *Store) MarkBudget(ctx context.Context, b cp.TeamBudget, p cp.Price, month time.Time, level int) (bool, error) {
	tag, err := s.pool.Exec(ctx, `WITH price AS (SELECT 1 FROM usage_price
			WHERE currency = $5 AND cpu_hour = $6 AND gb_hour = $7 AND time_zone = $8 FOR SHARE)
		UPDATE team_budgets SET noticed_month = $3, noticed_level = $4 WHERE team_id = $1 AND amount = $2
		AND (noticed_month IS NULL OR noticed_month < $3 OR noticed_month = $3 AND noticed_level < $4)
		AND EXISTS (SELECT FROM price)`, b.TeamID, b.Amount, month, level, p.Currency, p.CPUHour, p.GBHour, p.TimeZone)
	return tag.RowsAffected() == 1, err
}
