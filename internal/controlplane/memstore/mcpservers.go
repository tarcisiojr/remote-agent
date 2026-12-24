package memstore

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"slices"
	"time"

	cp "remote-agents/internal/controlplane"
)

// copyMCPServer não deixa quem recebe mudar o que está guardado. As listas nunca são nil,
// como no banco.
func copyMCPServer(s cp.MCPServer) cp.MCPServer {
	list := func(in []string) []string { return append([]string{}, in...) }
	s.Headers, s.Tools, s.Changed, s.Scopes = list(s.Headers), list(s.Tools), list(s.Changed), list(s.Scopes)
	s.Auth = cmp.Or(s.Auth, cp.MCPHeaders) // como o padrão da coluna
	if s.Seen = maps.Clone(s.Seen); s.Seen == nil {
		s.Seen = map[string]string{}
	}
	return s
}

// MCPServers traz os servidores dos perfis, por nome.
func (s *Store) MCPServers(_ context.Context, refs []cp.ProfileRef) ([]cp.MCPServer, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []cp.MCPServer{}
	for _, ref := range refs {
		list := []cp.MCPServer{}
		for _, srv := range s.mcpServers {
			if srv.ProfileRef == ref {
				list = append(list, copyMCPServer(srv))
			}
		}
		slices.SortFunc(list, func(a, b cp.MCPServer) int { return cmp.Compare(a.Name, b.Name) })
		out = append(out, list...)
	}
	return out, nil
}

// GetMCPServer devolve um servidor.
func (s *Store) GetMCPServer(_ context.Context, id string) (cp.MCPServer, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	srv, ok := s.mcpServers[id]
	if !ok {
		return cp.MCPServer{}, cp.ErrNotFound
	}
	return copyMCPServer(srv), nil
}

// CreateMCPServer grava um servidor novo, até o limite do perfil.
func (s *Store) CreateMCPServer(_ context.Context, srv cp.MCPServer, limit int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.teams[srv.TeamID]; srv.TeamID != "" && !ok {
		return cp.ErrNotFound
	}
	total, taken := 0, false
	for _, old := range s.mcpServers {
		if old.ProfileRef == srv.ProfileRef {
			total++
			taken = taken || old.Name == srv.Name
		}
	}
	switch {
	case total >= limit:
		return cp.ErrMCPLimit
	case taken:
		return cp.ErrConflict
	}
	srv = copyMCPServer(srv)
	srv.CreatedAt = time.Now().UTC()
	srv.UpdatedAt, srv.Seen, srv.Changed = srv.CreatedAt, map[string]string{}, []string{}
	srv.Noticed, srv.Version, srv.LoginProblem = false, 1, ""
	s.mcpServers[srv.ID] = srv
	return nil
}

func (s *Store) changeMCPServer(id string, change func(*cp.MCPServer) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	srv, ok := s.mcpServers[id]
	if !ok {
		return cp.ErrNotFound
	}
	if err := change(&srv); err != nil {
		return err
	}
	s.mcpServers[id] = copyMCPServer(srv)
	return nil
}

// UpdateMCPServer troca tudo, menos o perfil, a data de criação e LoginProblem.
func (s *Store) UpdateMCPServer(_ context.Context, srv cp.MCPServer) error {
	return s.changeMCPServer(srv.ID, func(old *cp.MCPServer) error {
		for _, other := range s.mcpServers {
			if other.ID != srv.ID && other.ProfileRef == old.ProfileRef && other.Name == srv.Name {
				return cp.ErrConflict
			}
		}
		srv.ProfileRef, srv.CreatedAt, srv.Version, srv.LoginProblem, srv.UpdatedAt = old.ProfileRef, old.CreatedAt, old.Version, old.LoginProblem, time.Now().UTC()
		*old = srv
		return nil
	})
}

// ReadyMCPServer diz que o cofre tem os cabeçalhos.
func (s *Store) ReadyMCPServer(_ context.Context, id string) error {
	return s.changeMCPServer(id, func(srv *cp.MCPServer) error {
		srv.Ready = true
		srv.Version++
		return nil
	})
}

// SetMCPServerTools guarda o resumo das ferramentas e as que mudaram.
func (s *Store) SetMCPServerTools(_ context.Context, id string, seen map[string]string, changed []string, noticed bool) error {
	return s.changeMCPServer(id, func(srv *cp.MCPServer) error {
		srv.Seen, srv.Changed, srv.Noticed = seen, changed, noticed
		return nil
	})
}

// SetMCPLoginProblem guarda por que os logins não se renovam.
func (s *Store) SetMCPLoginProblem(_ context.Context, id, problem string) (bool, error) {
	changed := false
	err := s.changeMCPServer(id, func(srv *cp.MCPServer) error {
		changed = srv.LoginProblem != problem
		srv.LoginProblem = problem
		return nil
	})
	if errors.Is(err, cp.ErrNotFound) {
		err = nil
	}
	return changed, err
}

// DeleteMCPServer apaga o registro; os cabeçalhos são do cofre.
func (s *Store) DeleteMCPServer(_ context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.mcpServers[id]; !ok {
		return cp.ErrNotFound
	}
	delete(s.mcpServers, id)
	s.dropMCPLogins()
	return nil
}
