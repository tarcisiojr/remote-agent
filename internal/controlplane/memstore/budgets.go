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

// SetTeamBudget troca a verba e a quota do time.
func (s *Store) SetTeamBudget(_ context.Context, b cp.TeamBudget) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if b.Amount == 0 && b.Running == 0 {
		delete(s.budgets, b.TeamID)
		return nil
	}
	if _, ok := s.teams[b.TeamID]; !ok {
		return cp.ErrNotFound
	}
	saved := s.budgets[b.TeamID]
	if saved.amount != b.Amount {
		saved.amount, saved.noticedLevel = b.Amount, 0
	}
	saved.block, saved.running = b.Block, b.Running
	s.budgets[b.TeamID] = saved
	return nil
}

// MarkBudget registra o nível avisado, se ele ainda não foi e o preço ainda é p.
func (s *Store) MarkBudget(_ context.Context, b cp.TeamBudget, p cp.Price, month time.Time, level int) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	saved, ok := s.budgets[b.TeamID]
	if !ok || s.price == nil || *s.price != p || saved.amount != b.Amount || month.Before(saved.noticedMonth) || month.Equal(saved.noticedMonth) && level <= saved.noticedLevel {
		return false, nil
	}
	saved.noticedMonth, saved.noticedLevel = month, level
	s.budgets[b.TeamID] = saved
	return true, nil
}
