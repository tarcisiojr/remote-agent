// Package memstore implementa controlplane.Store em memória, para testes.
package memstore

import (
	"context"
	"fmt"
	"sort"
	"sync"
	"time"

	cp "remote-agents/internal/controlplane"
)

type webSession struct {
	userID  string
	expires time.Time
}

// Store guarda tudo em mapas protegidos por mutex.
type Store struct {
	mu         sync.Mutex
	users      map[string]cp.User
	sessions   map[string]webSession
	sandboxes  map[string]cp.Sandbox
	blueprints map[string]cp.Blueprint
	audit      []cp.AuditEntry
	nextUser   int
}

// New cria um Store vazio.
func New() *Store {
	return &Store{
		users:      map[string]cp.User{},
		sessions:   map[string]webSession{},
		sandboxes:  map[string]cp.Sandbox{},
		blueprints: map[string]cp.Blueprint{},
	}
}

var _ cp.Store = (*Store)(nil)

func (s *Store) UpsertUser(_ context.Context, u cp.User) (cp.User, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, existing := range s.users {
		if existing.Subject == u.Subject {
			existing.Email, existing.Name, existing.Role = u.Email, u.Name, u.Role
			s.users[id] = existing
			return existing, nil
		}
	}
	s.nextUser++
	u.ID = fmt.Sprintf("00000000-0000-0000-0000-%012d", s.nextUser)
	u.CreatedAt = time.Now().UTC()
	s.users[u.ID] = u
	return u, nil
}

func (s *Store) GetUser(_ context.Context, id string) (cp.User, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	u, ok := s.users[id]
	if !ok {
		return cp.User{}, cp.ErrNotFound
	}
	return u, nil
}

func (s *Store) CreateWebSession(_ context.Context, token, userID string, expires time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sessions[token] = webSession{userID: userID, expires: expires}
	return nil
}

func (s *Store) WebSessionUser(_ context.Context, token string, now time.Time) (cp.User, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ws, ok := s.sessions[token]
	if !ok || !now.Before(ws.expires) {
		return cp.User{}, cp.ErrNotFound
	}
	u, ok := s.users[ws.userID]
	if !ok {
		return cp.User{}, cp.ErrNotFound
	}
	return u, nil
}

func (s *Store) DeleteWebSession(_ context.Context, token string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.sessions, token)
	return nil
}

func (s *Store) CreateSandbox(_ context.Context, sb cp.Sandbox) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.sandboxes[sb.ID]; ok {
		return cp.ErrConflict
	}
	now := time.Now().UTC()
	sb.CreatedAt, sb.UpdatedAt = now, now
	s.sandboxes[sb.ID] = sb
	return nil
}

func (s *Store) GetSandbox(_ context.Context, id string) (cp.Sandbox, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sb, ok := s.sandboxes[id]
	if !ok {
		return cp.Sandbox{}, cp.ErrNotFound
	}
	return sb, nil
}

func (s *Store) ListSandboxes(_ context.Context, ownerID string) ([]cp.Sandbox, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []cp.Sandbox{}
	for _, sb := range s.sandboxes {
		if ownerID == "" || sb.OwnerID == ownerID {
			out = append(out, sb)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) || out[i].ID < out[j].ID })
	return out, nil
}

func (s *Store) UpdateSandbox(_ context.Context, id string, state cp.SandboxState, providerRef, lastError string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	sb, ok := s.sandboxes[id]
	if !ok {
		return cp.ErrNotFound
	}
	sb.State, sb.LastError, sb.UpdatedAt = state, lastError, time.Now().UTC()
	if providerRef != "" {
		sb.ProviderRef = providerRef
	}
	s.sandboxes[id] = sb
	return nil
}

func (s *Store) DeleteSandbox(_ context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.sandboxes[id]; !ok {
		return cp.ErrNotFound
	}
	delete(s.sandboxes, id)
	return nil
}

func (s *Store) CreateBlueprint(_ context.Context, b cp.Blueprint) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.blueprints[b.ID]; ok {
		return cp.ErrConflict
	}
	b.CreatedAt = time.Now().UTC()
	s.blueprints[b.ID] = b
	return nil
}

func (s *Store) ListBlueprints(_ context.Context) ([]cp.Blueprint, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []cp.Blueprint{}
	for _, b := range s.blueprints {
		out = append(out, b)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func (s *Store) DeleteBlueprint(_ context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.blueprints[id]; !ok {
		return cp.ErrNotFound
	}
	delete(s.blueprints, id)
	return nil
}

func (s *Store) AppendAudit(_ context.Context, e cp.AuditEntry) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	e.ID = int64(len(s.audit) + 1)
	if e.At.IsZero() {
		e.At = time.Now().UTC()
	}
	s.audit = append(s.audit, e)
	return nil
}

func (s *Store) ListAudit(_ context.Context, limit int) ([]cp.AuditEntry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []cp.AuditEntry{}
	for i := len(s.audit) - 1; i >= 0 && len(out) < limit; i-- {
		out = append(out, s.audit[i])
	}
	return out, nil
}
