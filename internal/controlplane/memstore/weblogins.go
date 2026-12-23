package memstore

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"time"

	cp "remote-agents/internal/controlplane"
)

// CreateWebLogin guarda o login, pelo valor do cookie.
func (s *Store) CreateWebLogin(_ context.Context, token string, l cp.WebLogin) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sessions[token] = l
	return nil
}

// RenewWebLogin troca o cookie e os prazos do login.
func (s *Store) RenewWebLogin(_ context.Context, token string, l cp.WebLogin) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for old, was := range s.sessions {
		if was.ID == l.ID && was.UserID == l.UserID {
			delete(s.sessions, old)
			s.sessions[token] = l
			return nil
		}
	}
	return cp.ErrNotFound
}

// FindWebLogin acha o login pelo valor do cookie.
func (s *Store) FindWebLogin(_ context.Context, token string) (cp.SignedIn, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	l, ok := s.sessions[token]
	return s.signedIn(l, ok)
}

// GetWebLogin acha o login pelo id.
func (s *Store) GetWebLogin(_ context.Context, id string) (cp.SignedIn, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, l := range s.sessions {
		if l.ID == id {
			return s.signedIn(l, true)
		}
	}
	return s.signedIn(cp.WebLogin{}, false)
}

func (s *Store) signedIn(l cp.WebLogin, ok bool) (cp.SignedIn, error) {
	u, known := s.users[l.UserID]
	if !ok || !known {
		return cp.SignedIn{}, cp.ErrNotFound
	}
	return cp.SignedIn{WebLogin: l, User: s.withTeams(u), Rules: s.org.Policy.Login}, nil
}

// ListWebLogins traz os da pessoa, do usado por último ao mais antigo.
func (s *Store) ListWebLogins(_ context.Context, userID string) ([]cp.WebLogin, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []cp.WebLogin
	for _, l := range s.sessions {
		if l.UserID == userID {
			out = append(out, l)
		}
	}
	slices.SortFunc(out, func(a, b cp.WebLogin) int {
		return cmp.Or(b.LastSeenAt.Compare(a.LastSeenAt), cmp.Compare(a.ID, b.ID))
	})
	return out, nil
}

// TouchWebLogin anota o uso.
func (s *Store) TouchWebLogin(_ context.Context, id string, at time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for token, l := range s.sessions {
		if l.ID == id {
			if at.After(l.LastSeenAt) {
				l.LastSeenAt = at
				s.sessions[token] = l
			}
			return nil
		}
	}
	return cp.ErrNotFound
}

// DeleteWebLogins encerra os da pessoa que têm um dos ids.
func (s *Store) DeleteWebLogins(_ context.Context, userID string, ids []string) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for token, l := range s.sessions {
		if l.UserID == userID && slices.Contains(ids, l.ID) {
			delete(s.sessions, token)
			n++
		}
	}
	return n, nil
}

// SweepWebLogins apaga os que não valem mais.
func (s *Store) SweepWebLogins(_ context.Context, p cp.LoginPolicy, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	maps.DeleteFunc(s.sessions, func(_ string, l cp.WebLogin) bool {
		return !l.Valid(p, now) || !l.Proven(p, s.withTeams(s.users[l.UserID]))
	})
	return nil
}
