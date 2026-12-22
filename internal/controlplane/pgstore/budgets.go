package pgstore

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	cp "remote-agents/internal/controlplane"
)

// UsagePrice devolve nil sem preço.
func (s *Store) UsagePrice(ctx context.Context) (*cp.Price, error) {
	var p cp.Price
	err := s.pool.QueryRow(ctx, "SELECT currency, cpu_hour, gb_hour, time_zone FROM usage_price").Scan(&p.Currency, &p.CPUHour, &p.GBHour, &p.TimeZone)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return &p, err
}

// SetUsagePrice guarda o preço; nil o remove.
func (s *Store) SetUsagePrice(ctx context.Context, p *cp.Price) error {
	if p == nil {
		_, err := s.pool.Exec(ctx, "DELETE FROM usage_price")
		return err
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO usage_price (currency, cpu_hour, gb_hour, time_zone) VALUES ($1, $2, $3, $4)
		ON CONFLICT (one) DO UPDATE SET currency = $1, cpu_hour = $2, gb_hour = $3, time_zone = $4`, p.Currency, p.CPUHour, p.GBHour, p.TimeZone)
	return err
}

// TeamBudgets traz a verba de cada time que tem uma.
func (s *Store) TeamBudgets(ctx context.Context) ([]cp.TeamBudget, error) {
	rows, err := s.pool.Query(ctx, "SELECT team_id, amount FROM team_budgets ORDER BY team_id")
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[cp.TeamBudget])
}

// SetTeamBudget troca a verba do time; 0 a remove.
func (s *Store) SetTeamBudget(ctx context.Context, b cp.TeamBudget) error {
	if b.Amount == 0 {
		_, err := s.pool.Exec(ctx, "DELETE FROM team_budgets WHERE team_id = $1", b.TeamID)
		return err
	}
	return s.changeOne(ctx, `INSERT INTO team_budgets (team_id, amount) SELECT id, $2 FROM teams WHERE id = $1
		ON CONFLICT (team_id) DO UPDATE SET amount = $2,
			noticed_level = CASE WHEN team_budgets.amount = $2 THEN team_budgets.noticed_level ELSE 0 END`, b.TeamID, b.Amount)
}

// MarkBudget registra o nível avisado, se ele ainda não foi. Um mês que volta, porque
// o fuso mudou, conta como avisado.
func (s *Store) MarkBudget(ctx context.Context, b cp.TeamBudget, month time.Time, level int) (bool, error) {
	tag, err := s.pool.Exec(ctx, `UPDATE team_budgets SET noticed_month = $3, noticed_level = $4 WHERE team_id = $1 AND amount = $2
		AND (noticed_month IS NULL OR noticed_month < $3 OR noticed_month = $3 AND noticed_level < $4)`, b.TeamID, b.Amount, month, level)
	return tag.RowsAffected() == 1, err
}
