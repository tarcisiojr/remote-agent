package memstore

import (
	"context"
	"maps"
	"slices"
	"time"

	cp "remote-agents/internal/controlplane"
)

type factor struct {
	cp.SecondFactor
	lastStep int64
	tries    cp.FactorTries
}

type loginStep struct {
	cp.LoginStep
	attempts int
}

func (s *Store) factor(userID string, confirmed bool) int {
	return slices.IndexFunc(s.factors, func(f factor) bool { return f.UserID == userID && (f.ConfirmedAt != nil) == confirmed })
}

func (s *Store) findFactor(userID string, confirmed bool) (cp.SecondFactor, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.factor(userID, confirmed)
	if i < 0 {
		return cp.SecondFactor{}, cp.ErrNotFound
	}
	f := s.factors[i].SecondFactor
	f.RecoveryLeft = len(s.recovery[userID])
	return f, nil
}

func (s *Store) SecondFactor(_ context.Context, userID string) (cp.SecondFactor, error) {
	return s.findFactor(userID, true)
}

func (s *Store) PendingFactor(_ context.Context, userID string) (cp.SecondFactor, error) {
	return s.findFactor(userID, false)
}

func (s *Store) PutPendingFactor(_ context.Context, f cp.SecondFactor) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.users[f.UserID]; !ok {
		return "", cp.ErrNotFound
	}
	replaced := ""
	if i := s.factor(f.UserID, false); i >= 0 {
		replaced = s.factors[i].ID
		s.factors = slices.Delete(s.factors, i, i+1)
	}
	s.factors = append(s.factors, factor{SecondFactor: f})
	return replaced, nil
}

func (s *Store) TryFactor(_ context.Context, id string, now time.Time) (cp.FactorTries, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.IndexFunc(s.factors, func(f factor) bool { return f.ID == id })
	if i < 0 {
		return cp.FactorTries{}, cp.ErrNotFound
	}
	next := s.factors[i].tries.Next(now)
	if !next.Refused {
		s.factors[i].tries = next
	}
	return next, nil
}

func (s *Store) UseFactorStep(_ context.Context, id string, step int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.IndexFunc(s.factors, func(f factor) bool { return f.ID == id && f.lastStep < step })
	if i < 0 {
		return cp.ErrConflict
	}
	s.factors[i].lastStep, s.factors[i].tries = step, cp.FactorTries{}
	return nil
}

func (s *Store) ActivateFactor(_ context.Context, a cp.FactorActivation) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	replaces := ""
	if i := s.factor(a.UserID, true); i >= 0 {
		replaces = s.factors[i].ID
	}
	pending := slices.IndexFunc(s.factors, func(f factor) bool {
		return f.ID == a.ID && f.UserID == a.UserID && f.ConfirmedAt == nil && f.Replaces == replaces
	})
	if pending < 0 {
		return 0, cp.ErrConflict
	}
	f := &s.factors[pending]
	f.ConfirmedAt, f.lastStep, f.tries = &a.At, a.Step, cp.FactorTries{}
	if a.PasswordHash != "" {
		u := s.users[a.UserID]
		u.MustChangePassword = false
		s.users[a.UserID], s.passwords[a.UserID] = u, a.PasswordHash
	}
	s.factors = slices.DeleteFunc(s.factors, func(f factor) bool { return f.ID == replaces })
	s.recovery[a.UserID] = slices.Clone(a.RecoveryHashes)
	s.dropSessions(a.UserID)
	before := len(s.apiTokens)
	if a.DropTokens {
		s.apiTokens = slices.DeleteFunc(s.apiTokens, func(t apiToken) bool { return t.OwnerID == a.UserID })
	}
	return before - len(s.apiTokens), nil
}

func (s *Store) SetRecoveryCodes(_ context.Context, factorID string, hashes []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.IndexFunc(s.factors, func(f factor) bool { return f.ID == factorID && f.ConfirmedAt != nil })
	if i < 0 {
		return cp.ErrNotFound
	}
	s.recovery[s.factors[i].UserID] = slices.Clone(hashes)
	return nil
}

func (s *Store) UseRecoveryCode(_ context.Context, userID, hash string) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.Index(s.recovery[userID], hash)
	if i < 0 {
		return 0, cp.ErrNotFound
	}
	s.recovery[userID] = slices.Delete(s.recovery[userID], i, i+1)
	if f := s.factor(userID, true); f >= 0 {
		s.factors[f].tries = cp.FactorTries{}
	}
	return len(s.recovery[userID]), nil
}

func (s *Store) DeleteFactors(_ context.Context, userID string, endLogins bool) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.users[userID]; !ok {
		return nil, cp.ErrNotFound
	}
	var gone []string
	s.factors = slices.DeleteFunc(s.factors, func(f factor) bool {
		if f.UserID == userID {
			gone = append(gone, f.ID)
		}
		return f.UserID == userID
	})
	delete(s.recovery, userID)
	if endLogins {
		s.dropSessions(userID)
	}
	for token, l := range s.sessions {
		if l.UserID == userID {
			l.SecondFactor = false
			s.sessions[token] = l
		}
	}
	return gone, nil
}

func (s *Store) CreateLoginStep(_ context.Context, token string, l cp.LoginStep) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loginSteps[token] = loginStep{LoginStep: l}
	return nil
}

func (s *Store) loginStep(token string, now time.Time) (loginStep, bool) {
	l, ok := s.loginSteps[token]
	return l, ok && now.Before(l.ExpiresAt)
}

func (s *Store) TryLoginStep(_ context.Context, token string, now time.Time, most int) (cp.LoginStep, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	l, ok := s.loginStep(token, now)
	if !ok || l.attempts >= most {
		return cp.LoginStep{}, cp.ErrNotFound
	}
	l.attempts++
	s.loginSteps[token] = l
	return l.LoginStep, nil
}

func (s *Store) GetLoginStep(_ context.Context, token string, now time.Time) (cp.LoginStep, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	l, ok := s.loginStep(token, now)
	if !ok {
		return cp.LoginStep{}, cp.ErrNotFound
	}
	return l.LoginStep, nil
}

func (s *Store) EndLoginStep(_ context.Context, token string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.loginSteps[token]; !ok {
		return cp.ErrNotFound
	}
	delete(s.loginSteps, token)
	return nil
}

func (s *Store) SweepLoginSteps(_ context.Context, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	maps.DeleteFunc(s.loginSteps, func(_ string, l loginStep) bool { return !now.Before(l.ExpiresAt) })
	return nil
}
