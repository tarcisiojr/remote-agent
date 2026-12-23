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

// issuerOf é o endereço do provedor agora, e se ele está ligado.
func (s *Store) issuerOf(provider string) (issuer string, enabled bool) {
	if provider == cp.SSOProvider {
		return s.SSOIssuer, true
	}
	if i := slices.IndexFunc(s.logins, func(p cp.LoginProvider) bool { return p.ID == provider }); i >= 0 {
		return s.logins[i].IssuerURL, s.logins[i].Enabled
	}
	return "", false
}

// groupsOf são as regras do provedor, já dizendo se valem.
func (s *Store) groupsOf(provider string) cp.LoginGroups {
	g := s.loginGroups[provider]
	g.Provider, g.Links = provider, append([]cp.GroupLink{}, g.Links...)
	if issuer, enabled := s.issuerOf(provider); issuer != "" || provider == cp.SSOProvider {
		g.Judge(issuer, enabled)
	}
	return g
}

// groupHolds diz se um grupo ainda responde pelo membro.
func (s *Store) groupHolds(teamID string, m member) bool {
	g := s.groupsOf(m.provider)
	return m.provider != "" && !m.unsure && g.Active() && slices.ContainsFunc(g.Links, func(l cp.GroupLink) bool { return l.TeamID == teamID })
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
	if !slices.ContainsFunc(s.loginGroups[provider].Links, func(l cp.GroupLink) bool { return l.TeamID == teamID && l.Role == role }) {
		return cp.ErrNotFound
	}
	s.members[teamID][userID] = member{role: role, provider: provider}
	return nil
}

// RemoveGroupMember tira do time quem ainda está lá pelo grupo do provedor.
func (s *Store) RemoveGroupMember(ctx context.Context, teamID, userID, provider string) error {
	s.mu.Lock()
	m, in := s.members[teamID][userID]
	s.mu.Unlock()
	if !in || m.provider != provider {
		return cp.ErrNotFound
	}
	return s.RemoveMember(ctx, teamID, userID)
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
	return s.groupsOf(provider), nil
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
	if g.Revision != "" && g.Revision != s.groupsOf(g.Provider).Revision {
		return cp.ErrPolicyChanged
	}
	g.Links, g.Problem, g.ProblemAt = slices.Clone(g.Links), "", nil
	g.Issuer, _ = s.issuerOf(g.Provider)
	delete(s.groupsNoticeAt, g.Provider)
	s.loginGroups[g.Provider] = g
	return nil
}

// NoteGroupsProblem anota por que os grupos de alguém não foram lidos.
func (s *Store) NoteGroupsProblem(_ context.Context, provider, problem string, at, since time.Time) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	g, ok := s.loginGroups[provider]
	if !ok {
		return false, nil
	}
	g.Problem, g.ProblemAt = problem, &at
	s.loginGroups[provider] = g
	if last, noticed := s.groupsNoticeAt[provider]; noticed && last.After(since) {
		return false, nil
	}
	s.groupsNoticeAt[provider] = at
	return true, nil
}

// ClearGroupsProblem apaga a anotação.
func (s *Store) ClearGroupsProblem(_ context.Context, provider string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if g, ok := s.loginGroups[provider]; ok {
		g.Problem, g.ProblemAt = "", nil
		s.loginGroups[provider] = g
	}
	return nil
}

// unlinkTeam apaga as ligações de um time que acabou.
func (s *Store) unlinkTeam(teamID string) {
	for provider, g := range s.loginGroups {
		g.Links = slices.DeleteFunc(slices.Clone(g.Links), func(l cp.GroupLink) bool { return l.TeamID == teamID })
		s.loginGroups[provider] = g
	}
}
