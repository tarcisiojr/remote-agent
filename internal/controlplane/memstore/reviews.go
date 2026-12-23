package memstore

import (
	"cmp"
	"context"
	"encoding/json"
	"slices"
	"time"

	cp "remote-agents/internal/controlplane"
)

// SetTriggerReview liga, muda ou desliga o revisor do gatilho.
func (s *Store) SetTriggerReview(_ context.Context, id string, r *cp.TriggerReview) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.triggers[id]
	if !ok {
		return cp.ErrNotFound
	}
	t.Review = r
	s.triggers[id] = t
	return nil
}

// PutReview grava a revisão se ninguém a mudou desde que foi lida.
func (s *Store) PutReview(_ context.Context, r cp.Review) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.triggers[r.TriggerID]; !ok {
		return 0, cp.ErrNotFound
	}
	old, ok := s.reviews[r.ID]
	now := time.Now().UTC()
	switch {
	case r.Version == 0:
		for _, other := range s.reviews {
			if other.ID == r.ID || other.Repo == r.Repo && other.IID == r.IID {
				return 0, cp.ErrConflict
			}
		}
		r.CreatedAt = now
	case !ok:
		return 0, cp.ErrNotFound
	case old.Version != r.Version:
		return 0, cp.ErrConflict
	default:
		r.CreatedAt, r.Repo, r.IID = old.CreatedAt, old.Repo, old.IID
	}
	r.Version, r.UpdatedAt = r.Version+1, now
	s.reviews[r.ID] = copyReview(r)
	return r.Version, nil
}

// copyReview não deixa quem leu mudar o que está guardado, como num banco.
func copyReview(r cp.Review) cp.Review {
	data, _ := json.Marshal(r.ReviewData) // só textos, números e datas: não falha
	r.ReviewData = cp.ReviewData{}
	_ = json.Unmarshal(data, &r.ReviewData)
	return r
}

func (s *Store) listReviews(match func(cp.Review) bool, order func(a, b cp.Review) int) []cp.Review {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []cp.Review{}
	for _, r := range s.reviews {
		if match(r) {
			out = append(out, copyReview(r))
		}
	}
	slices.SortFunc(out, order)
	return out
}

func (s *Store) oneReview(match func(cp.Review) bool) (cp.Review, error) {
	list := s.listReviews(match, func(cp.Review, cp.Review) int { return 0 })
	if len(list) == 0 {
		return cp.Review{}, cp.ErrNotFound
	}
	return list[0], nil
}

// FindReview acha a revisão de um MR.
func (s *Store) FindReview(_ context.Context, repo string, iid int) (cp.Review, error) {
	return s.oneReview(func(r cp.Review) bool { return r.Repo == repo && r.IID == iid })
}

// GetReview devolve uma revisão.
func (s *Store) GetReview(_ context.Context, id string) (cp.Review, error) {
	return s.oneReview(func(r cp.Review) bool { return r.ID == id })
}

// OpenReviews traz as que não terminaram.
func (s *Store) OpenReviews(context.Context) ([]cp.Review, error) {
	return s.listReviews(cp.Review.Open, func(a, b cp.Review) int {
		return cmp.Or(a.CreatedAt.Compare(b.CreatedAt), cmp.Compare(a.ID, b.ID))
	}), nil
}

// TriggerReviews traz as de um gatilho.
func (s *Store) TriggerReviews(_ context.Context, triggerID string, since time.Time, limit int) ([]cp.Review, error) {
	list := s.listReviews(func(r cp.Review) bool { return r.TriggerID == triggerID && r.UpdatedAt.After(since) }, func(a, b cp.Review) int {
		return cmp.Or(b.UpdatedAt.Compare(a.UpdatedAt), cmp.Compare(a.ID, b.ID))
	})
	return list[:min(len(list), limit)], nil
}
