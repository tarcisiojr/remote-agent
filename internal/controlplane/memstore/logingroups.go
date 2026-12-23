package memstore

import (
	"context"
	"slices"
	"time"

	cp "remote-agents/internal/controlplane"
)

// member é quem está num time. provider é o provedor de login cujo grupo a pôs lá, e
// unsure diz que o último login dela não trouxe os grupos.
type member struct {
	role     cp.TeamRole
	provider string
	unsure   bool
}

// groupHolds diz se um grupo ainda responde pelo membro.
func (s *Store) groupHolds(teamID string, m member) bool {
	g := s.loginGroups[m.provider]
	on := m.provider == cp.SSOProvider || slices.ContainsFunc(s.logins, func(p cp.LoginProvider) bool { return p.ID == m.provider && p.Enabled })
	return on && !m.unsure && g.Claim != "" && slices.ContainsFunc(g.Links, func(l cp.GroupLink) bool { return l.TeamID == teamID })
}

// PutGroupMember põe no time, ou muda o papel de, quem veio de um grupo.
func (s *Store) PutGroupMember(_ context.Context, teamID, userID, provider string, role cp.TeamRole) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, team := s.teams[teamID]
	if _, person := s.users[userID]; !team || !person {
		return cp.ErrNotFound
	}
	if m, in := s.members[teamID][userID]; in && m.provider != provider {
		return cp.ErrConflict
	}
	s.members[teamID][userID] = member{role: role, provider: provider}
	return nil
}

// UnsureGroups anota que o último login não trouxe os grupos.
func (s *Store) UnsureGroups(_ context.Context, userID, provider string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, members := range s.members {
		if m, in := members[userID]; in && m.provider == provider {
			m.unsure = true
			members[userID] = m
		}
	}
	return nil
}

// LoginGroups devolve as regras dos grupos de um provedor.
func (s *Store) LoginGroups(_ context.Context, provider string) (cp.LoginGroups, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	g := s.loginGroups[provider]
	g.Provider, g.Links = provider, append([]cp.GroupLink{}, g.Links...)
	return g, nil
}

// PutLoginGroups troca as regras dos grupos de um provedor.
func (s *Store) PutLoginGroups(_ context.Context, g cp.LoginGroups) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, l := range g.Links {
		if _, ok := s.teams[l.TeamID]; !ok {
			return cp.ErrNotFound
		}
	}
	g.Links, g.Problem, g.ProblemAt = slices.Clone(g.Links), "", nil
	g.Sort()
	s.loginGroups[g.Provider] = g
	return nil
}

// PauseLoginGroups faz os grupos deixarem de valer, sem apagar as ligações.
func (s *Store) PauseLoginGroups(_ context.Context, provider string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if g, ok := s.loginGroups[provider]; ok {
		g.Claim, g.AdminGroup = "", ""
		s.loginGroups[provider] = g
	}
	return nil
}

// NoteGroupsProblem anota por que os grupos de alguém não foram lidos.
func (s *Store) NoteGroupsProblem(_ context.Context, provider, problem string, at, since time.Time) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	g, ok := s.loginGroups[provider]
	if !ok || g.ProblemAt != nil && g.ProblemAt.After(since) {
		return false, nil
	}
	g.Problem, g.ProblemAt = problem, &at
	s.loginGroups[provider] = g
	return true, nil
}

// unlinkTeam apaga as ligações de um time que acabou.
func (s *Store) unlinkTeam(teamID string) {
	for provider, g := range s.loginGroups {
		g.Links = slices.DeleteFunc(slices.Clone(g.Links), func(l cp.GroupLink) bool { return l.TeamID == teamID })
		s.loginGroups[provider] = g
	}
}
