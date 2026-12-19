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
	triggers   map[string]cp.Trigger
	tasks      map[string]cp.Task
	nextUser   int
}

// New cria um Store vazio.
func New() *Store {
	return &Store{
		users:      map[string]cp.User{},
		sessions:   map[string]webSession{},
		sandboxes:  map[string]cp.Sandbox{},
		blueprints: map[string]cp.Blueprint{},
		triggers:   map[string]cp.Trigger{},
		tasks:      map[string]cp.Task{},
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

func (s *Store) CreateTrigger(_ context.Context, t cp.Trigger) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.triggers[t.ID]; ok {
		return cp.ErrConflict
	}
	t.CreatedAt = time.Now().UTC()
	s.triggers[t.ID] = t
	return nil
}

func (s *Store) GetTrigger(_ context.Context, id string) (cp.Trigger, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.triggers[id]
	if !ok {
		return cp.Trigger{}, cp.ErrNotFound
	}
	return t, nil
}

func (s *Store) ListTriggers(_ context.Context, ownerID string) ([]cp.Trigger, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []cp.Trigger{}
	for _, t := range s.triggers {
		if ownerID == "" || t.OwnerID == ownerID {
			out = append(out, t)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func (s *Store) DeleteTrigger(_ context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.triggers[id]; !ok {
		return cp.ErrNotFound
	}
	delete(s.triggers, id)
	return nil
}

func (s *Store) CreateTask(_ context.Context, t cp.Task) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, existing := range s.tasks {
		if existing.Project == t.Project && existing.IssueIID == t.IssueIID {
			return cp.ErrConflict
		}
	}
	now := time.Now().UTC()
	t.CreatedAt, t.UpdatedAt = now, now
	s.tasks[t.ID] = t
	return nil
}

func (s *Store) UpdateTask(_ context.Context, id, sandboxID, session, state, detail string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.tasks[id]
	if !ok {
		return cp.ErrNotFound
	}
	if sandboxID != "" {
		t.SandboxID = sandboxID
	}
	if session != "" {
		t.Session = session
	}
	t.State, t.Detail, t.UpdatedAt = state, detail, time.Now().UTC()
	s.tasks[id] = t
	return nil
}

func (s *Store) findTask(match func(cp.Task) bool) (cp.Task, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, t := range s.tasks {
		if match(t) {
			return t, nil
		}
	}
	return cp.Task{}, cp.ErrNotFound
}

func (s *Store) FindTaskByBranch(_ context.Context, project, branch string) (cp.Task, error) {
	return s.findTask(func(t cp.Task) bool { return t.Project == project && t.Branch == branch })
}

func (s *Store) FindTaskByIssue(_ context.Context, project string, iid int) (cp.Task, error) {
	return s.findTask(func(t cp.Task) bool { return t.Project == project && t.IssueIID == iid })
}

func (s *Store) ListTasks(_ context.Context, ownerID string) ([]cp.Task, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []cp.Task{}
	for _, t := range s.tasks {
		if ownerID == "" || t.OwnerID == ownerID {
			out = append(out, t)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) || out[i].ID > out[j].ID })
	return out, nil
}
