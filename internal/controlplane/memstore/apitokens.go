package memstore

import (
	"context"
	"slices"
	"strings"
	"time"

	cp "remote-agents/internal/controlplane"
)

// apiToken é o token com o valor, que o banco troca pelo hash.
type apiToken struct {
	cp.APIToken
	secret string
}

// APITokenPolicy devolve as regras dos tokens de API.
func (s *Store) APITokenPolicy(context.Context) (cp.APITokenPolicy, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.tokenPolicy, nil
}

// SetAPITokenPolicy troca as regras.
func (s *Store) SetAPITokenPolicy(_ context.Context, p cp.APITokenPolicy) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tokenPolicy = p
	return nil
}

// CreateAPIToken guarda o token.
func (s *Store) CreateAPIToken(_ context.Context, t cp.APIToken, secret string, limit int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	owner, ok := s.users[t.OwnerID]
	if !ok {
		return cp.ErrNotFound
	}
	if owner.Disabled || owner.MustChangePassword {
		return cp.ErrForbidden
	}
	mine := 0
	for _, o := range s.apiTokens {
		if o.OwnerID != t.OwnerID {
			continue
		}
		if mine++; strings.EqualFold(o.Name, t.Name) {
			return cp.ErrConflict
		}
	}
	if mine >= limit {
		return cp.ErrConflict
	}
	t.Scopes = slices.Clone(t.Scopes)
	s.apiTokens = append(s.apiTokens, apiToken{APIToken: t, secret: secret})
	return nil
}

// tokensWhere traz os tokens escolhidos, com o nome atual do dono.
func (s *Store) tokensWhere(match func(apiToken) bool) []cp.APIToken {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []cp.APIToken{}
	for _, t := range s.apiTokens {
		if match(t) {
			owner := s.users[t.OwnerID]
			t.Owner, t.OwnerEmail, t.OwnerLocal, t.OwnerLogin = owner.Name, owner.Email, owner.IsLocal(), owner.LastLoginAt
			t.Scopes = slices.Clone(t.Scopes)
			out = append(out, t.APIToken)
		}
	}
	return out
}

func (s *Store) tokenWhere(match func(apiToken) bool) (cp.APIToken, error) {
	if list := s.tokensWhere(match); len(list) > 0 {
		return list[0], nil
	}
	return cp.APIToken{}, cp.ErrNotFound
}

// FindAPIToken acha o token pelo valor.
func (s *Store) FindAPIToken(_ context.Context, secret string) (cp.APIToken, error) {
	return s.tokenWhere(func(t apiToken) bool { return t.secret == secret })
}

// GetAPIToken devolve um token.
func (s *Store) GetAPIToken(_ context.Context, id string) (cp.APIToken, error) {
	return s.tokenWhere(func(t apiToken) bool { return t.ID == id })
}

// ListAPITokens traz os da pessoa, ou os de todos.
func (s *Store) ListAPITokens(_ context.Context, ownerID string) ([]cp.APIToken, error) {
	out := s.tokensWhere(func(t apiToken) bool { return ownerID == "" || t.OwnerID == ownerID })
	slices.SortFunc(out, func(a, b cp.APIToken) int {
		if c := b.CreatedAt.Compare(a.CreatedAt); c != 0 {
			return c
		}
		return strings.Compare(b.ID, a.ID)
	})
	return out, nil
}

func (s *Store) tokenIndex(id string) int {
	return slices.IndexFunc(s.apiTokens, func(t apiToken) bool { return t.ID == id })
}

// SetAPITokenUsed grava o último uso.
func (s *Store) SetAPITokenUsed(_ context.Context, id string, at time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.tokenIndex(id)
	if i < 0 {
		return cp.ErrNotFound
	}
	s.apiTokens[i].LastUsedAt = at
	return nil
}

// DeleteAPIToken apaga o token.
func (s *Store) DeleteAPIToken(_ context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.tokenIndex(id)
	if i < 0 {
		return cp.ErrNotFound
	}
	s.apiTokens = slices.Delete(s.apiTokens, i, i+1)
	return nil
}
