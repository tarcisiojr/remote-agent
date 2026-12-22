package memstore

import (
	"context"
	"slices"
	"time"

	cp "remote-agents/internal/controlplane"
)

var (
	pending = cp.SuggestionStatus{State: cp.SuggestionPending}
	sending = cp.SuggestionStatus{State: cp.SuggestionAccepted, Delivery: cp.DeliverySending}
)

// share é o convite da sugestão, que existe enquanto ela existir.
func (s *Store) share(id string) cp.SessionShare {
	i := slices.IndexFunc(s.shares, matchShare(cp.ShareFilter{ID: id}))
	if i < 0 {
		return cp.SessionShare{}
	}
	return s.shares[i]
}

// expire vence as que esperam e passaram do prazo.
func (s *Store) expire(now time.Time) {
	for i := range s.suggestions {
		if o := &s.suggestions[i]; o.State == cp.SuggestionPending && !o.ExpiresAt.After(now) {
			o.State, o.AnsweredAt = cp.SuggestionExpired, new(o.ExpiresAt)
		}
	}
}

// PutSuggestion grava uma sugestão nova.
func (s *Store) PutSuggestion(_ context.Context, n cp.Suggestion, limits cp.SuggestionLimits) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	share := s.share(n.ShareID)
	if share.ID == "" || share.Level != cp.ShareSuggest || !share.SessionCreatedAt.Equal(n.SessionCreatedAt) {
		return cp.ErrNotFound
	}
	s.expire(n.CreatedAt)
	ofShare, ofSession, inHour := 0, 0, 0
	for _, o := range s.suggestions {
		from := s.share(o.ShareID)
		if from.UserID == share.UserID && o.CreatedAt.After(n.CreatedAt.Add(-time.Hour)) {
			inHour++
		}
		if o.ShareID == n.ShareID && o.Digest == n.Digest && (o.Status() == pending || o.Status() == sending) {
			return cp.ErrSuggestionRepeated
		}
		if o.Status() == pending && from.SandboxID == share.SandboxID && from.Session == share.Session {
			ofSession++
			if o.ShareID == n.ShareID {
				ofShare++
			}
		}
	}
	if ofShare >= limits.PendingPerShare || ofSession >= limits.PendingPerSession || inHour >= limits.PerHour {
		return cp.ErrTooManySuggestions
	}
	s.suggestions = append(s.suggestions, n)
	return nil
}

// Suggestions traz as sugestões.
func (s *Store) Suggestions(_ context.Context, f cp.SuggestionFilter) ([]cp.Suggestion, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	match, out := matchShare(cp.ShareFilter{ID: f.ShareID, SandboxID: f.SandboxID, Session: f.Session}), []cp.Suggestion{}
	for _, o := range s.suggestions {
		if (f.ID == "" || f.ID == o.ID) && match(s.share(o.ShareID)) {
			out = append(out, o)
		}
	}
	slices.SortStableFunc(out, func(a, b cp.Suggestion) int { return a.CreatedAt.Compare(b.CreatedAt) })
	return out, nil
}

// PendingSuggestions conta as que esperam resposta.
func (s *Store) PendingSuggestions(_ context.Context, sandboxIDs []string, now time.Time) (map[[2]string]int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[[2]string]int{}
	for _, o := range s.suggestions {
		if from := s.share(o.ShareID); o.Status() == pending && o.ExpiresAt.After(now) && slices.Contains(sandboxIDs, from.SandboxID) {
			out[[2]string{from.SandboxID, from.Session}]++
		}
	}
	return out, nil
}

// MoveSuggestion leva a sugestão de um estado a outro.
func (s *Store) MoveSuggestion(_ context.Context, id, digest string, from, to cp.SuggestionStatus, now time.Time) (cp.Suggestion, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.IndexFunc(s.suggestions, func(o cp.Suggestion) bool { return o.ID == id })
	if i < 0 {
		return cp.Suggestion{}, cp.ErrConflict
	}
	o := &s.suggestions[i]
	if o.Status() != from || digest != "" && digest != o.Digest || from == pending && !o.ExpiresAt.After(now) {
		return cp.Suggestion{}, cp.ErrConflict
	}
	o.State, o.Delivery, o.AnsweredAt = to.State, to.Delivery, new(now)
	if to == pending {
		o.AnsweredAt = nil
	}
	return *o, nil
}

// SweepSuggestions arruma o que o tempo mudou.
func (s *Store) SweepSuggestions(_ context.Context, now, stuck, old time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expire(now)
	for i := range s.suggestions {
		if o := &s.suggestions[i]; o.Status() == sending && o.AnsweredAt.Before(stuck) {
			o.Delivery = cp.DeliveryUnknown
		}
	}
	s.suggestions = slices.DeleteFunc(s.suggestions, func(o cp.Suggestion) bool { return o.AnsweredAt != nil && o.AnsweredAt.Before(old) })
	return nil
}
