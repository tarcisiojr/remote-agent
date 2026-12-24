package memstore

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"strings"

	cp "remote-agents/internal/controlplane"
)

func (s *Store) ListUsers(context.Context) ([]cp.User, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []cp.User{}
	for _, u := range s.users {
		out = append(out, s.withTeams(u))
	}
	slices.SortFunc(out, func(a, b cp.User) int {
		return cmp.Or(strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)), strings.Compare(a.ID, b.ID))
	})
	return out, nil
}

func (s *Store) CreateLocalUser(_ context.Context, u cp.User, hash string) (cp.User, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, existing := range s.users {
		if existing.Subject == u.Subject {
			return cp.User{}, cp.ErrConflict
		}
	}
	u.ExternalRole, u.MustChangePassword = false, true
	u = s.addUser(u)
	s.passwords[u.ID] = hash
	return s.withTeams(u), nil
}

func (s *Store) LocalUser(_ context.Context, subject string) (cp.User, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, hash := range s.passwords {
		if s.users[id].Subject == subject {
			return s.withTeams(s.users[id]), hash, nil
		}
	}
	return cp.User{}, "", cp.ErrNotFound
}

func (s *Store) SetPassword(_ context.Context, userID, hash string, mustChange, dropAccess bool) (cp.DroppedAccess, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.passwords[userID]; !ok {
		return cp.DroppedAccess{}, cp.ErrNotFound
	}
	u := s.users[userID]
	u.MustChangePassword = mustChange
	s.users[userID], s.passwords[userID] = u, hash
	s.dropSessions(userID)
	if !dropAccess {
		return cp.DroppedAccess{}, nil
	}
	return s.dropStanding(userID), nil
}

// lastAdmin diz se só esta pessoa administra a plataforma com acesso. Com o login por senha
// desligado, as contas próprias não entram e só contam se não há mais ninguém.
func (s *Store) lastAdmin(userID string) bool {
	var all, enter []string
	for id, u := range s.users {
		if u.Role != cp.RoleAdmin || u.Disabled {
			continue
		}
		all = append(all, id)
		if !u.IsLocal() || s.localLogin {
			enter = append(enter, id)
		}
	}
	if len(enter) > 0 {
		all = enter
	}
	return slices.Equal(all, []string{userID})
}

func (s *Store) SetUserAccess(_ context.Context, userID string, role cp.Role, disabled bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	u, ok := s.users[userID]
	if !ok {
		return cp.ErrNotFound
	}
	if (role != cp.RoleAdmin || disabled) && s.lastAdmin(userID) {
		return cp.ErrLastAdmin
	}
	if u.Role != role {
		u.AdminGroup, u.ExternalRole = "", false
	}
	u.Role, u.BlockedByAdmin, u.Disabled = role, disabled, disabled || u.BlockedByProvider
	s.users[userID] = u
	if disabled {
		s.dropSessions(userID)
	}
	return nil
}

func (s *Store) dropSessions(userID string) {
	for token, ws := range s.sessions {
		if ws.UserID == userID {
			delete(s.sessions, token)
		}
	}
	maps.DeleteFunc(s.loginSteps, func(_ string, l loginStep) bool { return l.UserID == userID })
}

func (s *Store) LocalLogin(context.Context) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.localLogin, nil
}

func (s *Store) SetLocalLogin(_ context.Context, on bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.localLogin = on
	return nil
}

func (s *Store) PutLoginProvider(_ context.Context, p cp.LoginProvider) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	p.RequireACR, p.RequireAMR = append([]string{}, p.RequireACR...), append([]string{}, p.RequireAMR...)
	if i := slices.IndexFunc(s.logins, func(o cp.LoginProvider) bool { return o.ID == p.ID }); i >= 0 {
		s.logins[i] = p
	} else {
		s.logins = append(s.logins, p)
	}
	return nil
}

func (s *Store) ListLoginProviders(context.Context) ([]cp.LoginProvider, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]cp.LoginProvider{}, s.logins...), nil
}

func (s *Store) DeleteLoginProvider(_ context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := len(s.logins)
	s.logins = slices.DeleteFunc(s.logins, func(p cp.LoginProvider) bool { return p.ID == id })
	if len(s.logins) == n {
		return cp.ErrNotFound
	}
	delete(s.loginGroups, id)
	s.dropDirectory(id)
	s.dropDirectoryGroups(id)
	return nil
}
