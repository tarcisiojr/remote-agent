package memstore

import (
	"cmp"
	"context"
	"slices"
	"time"

	cp "remote-agents/internal/controlplane"
)

type teamBudget struct {
	amount       int64
	block        bool
	running      int
	noticedMonth time.Time
	noticedLevel int
}

// UsagePrice devolve nil sem preço.
func (s *Store) UsagePrice(context.Context) (*cp.Price, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.price == nil {
		return nil, nil
	}
	p := *s.price
	return &p, nil
}

// SetUsagePrice guarda o preço; nil o remove. Se ele muda, os avisos recomeçam.
func (s *Store) SetUsagePrice(_ context.Context, p *cp.Price) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if cp.Repriced(s.price, p) {
		for id, b := range s.budgets {
			b.noticedLevel = 0
			s.budgets[id] = b
		}
	}
	if p == nil {
		s.price = nil
		return nil
	}
	saved := *p
	s.price = &saved
	return nil
}

// TeamBudgets traz a verba e a quota de cada time que tem uma das duas.
func (s *Store) TeamBudgets(context.Context) ([]cp.TeamBudget, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []cp.TeamBudget{}
	for id, b := range s.budgets {
		out = append(out, cp.TeamBudget{TeamID: id, Amount: b.amount, Block: b.block, Running: b.running})
	}
	slices.SortFunc(out, func(a, b cp.TeamBudget) int { return cmp.Compare(a.TeamID, b.TeamID) })
	return out, nil
}

// SetTeamBudget aplica a mudança.
func (s *Store) SetTeamBudget(_ context.Context, teamID string, c cp.TeamBudgetChange) (before, after cp.TeamBudget, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.teams[teamID]; !ok {
		return before, after, cp.ErrNotFound
	}
	saved := s.budgets[teamID]
	before = cp.TeamBudget{TeamID: teamID, Amount: saved.amount, Block: saved.block, Running: saved.running}
	if after, err = c.Apply(before); err != nil {
		return before, after, err
	}
	if after.Amount == 0 && after.Running == 0 {
		delete(s.budgets, teamID)
		return before, after, nil
	}
	switch {
	case after.Amount != before.Amount:
		saved.noticedLevel = 0
	case after.Block && !before.Block:
		saved.noticedLevel = min(saved.noticedLevel, cp.NearBudget)
	}
	saved.amount, saved.block, saved.running = after.Amount, after.Block, after.Running
	s.budgets[teamID] = saved
	return before, after, nil
}

// MarkBudget registra o nível avisado, se ele ainda não foi e o preço ainda é p.
func (s *Store) MarkBudget(_ context.Context, b cp.TeamBudget, p cp.Price, month time.Time, level int) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	saved, ok := s.budgets[b.TeamID]
	if !ok || s.price == nil || *s.price != p || saved.amount != b.Amount || saved.block != b.Block || month.Before(saved.noticedMonth) || month.Equal(saved.noticedMonth) && level <= saved.noticedLevel {
		return false, nil
	}
	saved.noticedMonth, saved.noticedLevel = month, level
	s.budgets[b.TeamID] = saved
	return true, nil
}
