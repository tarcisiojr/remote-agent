package memstore

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"time"

	cp "remote-agents/internal/controlplane"
)

func copyMCPLogin(l cp.MCPLogin) cp.MCPLogin {
	l.Scopes, l.Wanted = append([]string{}, l.Scopes...), append([]string{}, l.Wanted...)
	if l.EndsAt != nil {
		at := *l.EndsAt
		l.EndsAt = &at
	}
	return l
}

func (s *Store) mcpLoginsWhere(match func(cp.MCPLogin) bool) []cp.MCPLogin {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []cp.MCPLogin{}
	for _, l := range s.mcpLogins {
		if match(l) {
			out = append(out, copyMCPLogin(l))
		}
	}
	slices.SortFunc(out, func(a, b cp.MCPLogin) int { return cmp.Or(a.CreatedAt.Compare(b.CreatedAt), cmp.Compare(a.ID, b.ID)) })
	return out
}

// MCPLogins traz as conexões de uma pessoa.
func (s *Store) MCPLogins(_ context.Context, userID string) ([]cp.MCPLogin, error) {
	return s.mcpLoginsWhere(func(l cp.MCPLogin) bool { return l.UserID == userID }), nil
}

// MCPServerLogins traz as conexões a um servidor.
func (s *Store) MCPServerLogins(_ context.Context, serverID string) ([]cp.MCPLogin, error) {
	return s.mcpLoginsWhere(func(l cp.MCPLogin) bool { return l.ServerID == serverID }), nil
}

// GetMCPLogin devolve a conexão da pessoa ao servidor.
func (s *Store) GetMCPLogin(_ context.Context, serverID, userID string) (cp.MCPLogin, error) {
	list := s.mcpLoginsWhere(func(l cp.MCPLogin) bool { return l.ServerID == serverID && l.UserID == userID })
	if len(list) == 0 {
		return cp.MCPLogin{}, cp.ErrNotFound
	}
	return list[0], nil
}

// PutMCPLogin cria ou troca a conexão da pessoa ao servidor.
func (s *Store) PutMCPLogin(_ context.Context, l cp.MCPLogin) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.mcpServers[l.ServerID]; !ok {
		return cp.ErrNotFound
	}
	l = copyMCPLogin(l)
	l.UpdatedAt = time.Now().UTC()
	l.CreatedAt = l.UpdatedAt
	for _, old := range s.mcpLogins {
		if old.ServerID == l.ServerID && old.UserID == l.UserID {
			l.ID, l.CreatedAt = old.ID, old.CreatedAt
		}
	}
	s.mcpLogins[l.ID] = l
	return nil
}

// DeleteMCPLogin apaga a conexão; os tokens são do cofre.
func (s *Store) DeleteMCPLogin(_ context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.mcpLogins[id]; !ok {
		return cp.ErrNotFound
	}
	delete(s.mcpLogins, id)
	return nil
}

// dropMCPLogins apaga as dos servidores que não existem mais, como a chave estrangeira.
func (s *Store) dropMCPLogins() {
	maps.DeleteFunc(s.mcpLogins, func(_ string, l cp.MCPLogin) bool { _, ok := s.mcpServers[l.ServerID]; return !ok })
}
