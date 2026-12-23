package memstore

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	cp "remote-agents/internal/controlplane"
)

// NeedImport marca a pessoa como alguém cujas contas antigas falta importar,
// como a migração faz com quem já usava a plataforma.
func (s *Store) NeedImport(userID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.imports[userID] = true
}

func (s *Store) PendingImports(context.Context) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []string{}
	for id := range s.imports {
		out = append(out, id)
	}
	slices.Sort(out)
	return out, nil
}

func (s *Store) FinishImport(_ context.Context, userID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.users[userID]; !ok {
		return cp.ErrNotFound
	}
	delete(s.imports, userID)
	return nil
}

func (s *Store) ListConnections(_ context.Context, ownerID string) ([]cp.Connection, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.connectionsOf(ownerID), nil
}

// connectionsOf são as contas da pessoa ou do time, por nome.
func (s *Store) connectionsOf(holder string) []cp.Connection {
	out := []cp.Connection{}
	for _, c := range s.connections {
		if c.Holder() == holder {
			out = append(out, c)
		}
	}
	slices.SortFunc(out, func(a, b cp.Connection) int {
		if n := strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)); n != 0 {
			return n
		}
		return strings.Compare(a.ID, b.ID)
	})
	return out
}

func (s *Store) TeamConnections(_ context.Context, teamID string) ([]cp.Connection, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.connectionsOf(teamID), nil
}

func (s *Store) PersonalConnectionExists(_ context.Context, baseURL, username string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range s.connections {
		if c.OwnerID != "" && c.BaseURL == baseURL && strings.EqualFold(c.Username, username) {
			return true, nil
		}
	}
	return false, nil
}

func (s *Store) GetConnection(_ context.Context, id string) (cp.Connection, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.connections[id]
	if !ok {
		return cp.Connection{}, cp.ErrNotFound
	}
	return c, nil
}

// put grava a conta se o nome não se repete, e tira a padrão anterior do
// servidor se ela tomou o lugar.
func (s *Store) putConnection(c cp.Connection) error {
	for _, o := range s.connectionsOf(c.Holder()) {
		if o.ID != c.ID && strings.EqualFold(o.Name, c.Name) {
			return cp.ErrConflict
		}
	}
	for _, o := range s.connectionsOf(c.Holder()) {
		if c.Default && o.ID != c.ID && o.Default && o.BaseURL == c.BaseURL {
			o.Default, o.UpdatedAt = false, time.Now().UTC()
			s.connections[o.ID] = o
		}
	}
	if c.Scopes == nil {
		c.Scopes = []string{}
	}
	c.Auth = cmp.Or(c.Auth, cp.AuthToken)
	c.UpdatedAt = time.Now().UTC()
	s.connections[c.ID] = c
	return nil
}

// firstOn diz se a pessoa não tem outra conta no servidor de c.
func (s *Store) firstOn(c cp.Connection) bool {
	return !slices.ContainsFunc(s.connectionsOf(c.Holder()), func(o cp.Connection) bool { return o.ID != c.ID && o.BaseURL == c.BaseURL })
}

func (s *Store) CreateConnection(_ context.Context, c cp.Connection, limit int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.connections[c.ID]; ok {
		return cp.ErrConflict
	}
	if _, ok := s.teams[c.TeamID]; c.TeamID != "" && !ok {
		return cp.ErrNotFound
	}
	if limit > 0 && len(s.connectionsOf(c.Holder())) >= limit {
		return cp.ConnectionLimitError(c, limit)
	}
	c.Default = c.Default || s.firstOn(c)
	c.CreatedAt = time.Now().UTC()
	return s.putConnection(c)
}

func (s *Store) UpdateConnection(_ context.Context, old, c cp.Connection) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	now, ok := s.connections[c.ID]
	if !ok {
		return cp.ErrNotFound
	}
	if !now.UpdatedAt.Equal(old.UpdatedAt) {
		return cp.ErrConflict
	}
	if c.BaseURL != old.BaseURL {
		c.Default = s.firstOn(c) || c.Default && !old.Default
	}
	return s.putConnection(c)
}

func (s *Store) DeleteConnection(_ context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.connections[id]; !ok {
		return cp.ErrNotFound
	}
	delete(s.connections, id)
	return nil
}

func (s *Store) SetSandboxConnection(_ context.Context, id, from, to string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	sb, ok := s.sandboxes[id]
	if !ok {
		return cp.ErrNotFound
	}
	if sb.ConnectionID != from {
		return cp.ErrConflict
	}
	sb.ConnectionID = to
	sb.ReadWith(s.connections[to].TeamID)
	s.sandboxes[id] = sb
	return nil
}

func (s *Store) SetTriggerConnection(_ context.Context, id, from, to string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.triggers[id]
	if !ok {
		return cp.ErrNotFound
	}
	if t.ConnectionID != from {
		return cp.ErrConflict
	}
	t.ConnectionID = to
	s.triggers[id] = t
	s.followConnection(t, from)
	return nil
}

// followConnection leva à conta do gatilho as reservas e as sandboxes das
// tarefas que usavam from. A reserva sem conta, ou com conteúdo de um time, fica:
// ver o pgstore.
func (s *Store) followConnection(t cp.Trigger, from string) {
	mine := map[string]bool{}
	for _, k := range s.tasks {
		if k.TriggerID == t.ID {
			mine[k.SandboxID] = true
		}
	}
	team := s.connections[t.ConnectionID].TeamID
	for id, sb := range s.sandboxes {
		warm := sb.Pool == t.ID && from != "" && team == "" && sb.AccountTeam == ""
		if sb.ConnectionID == from && (warm || mine[id]) && sb.OwnerID == t.OwnerID && sb.RepoURL == t.RepoURL {
			sb.ConnectionID = t.ConnectionID
			sb.ReadWith(team)
			s.sandboxes[id] = sb
		}
	}
}
