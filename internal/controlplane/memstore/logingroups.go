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
	g.Provider, g.Links, g.Received = provider, append([]cp.GroupLink{}, g.Links...), []cp.ReceivedGroup{}
	if issuer, enabled := s.issuerOf(provider); issuer != "" || provider == cp.SSOProvider {
		g.Judge(issuer, enabled, s.directoryOf(provider))
	}
	return g
}

// groupHolds diz se um grupo ainda responde pelo membro.
func (s *Store) groupHolds(teamID, userID string, m member) bool {
	if s.loginGroups[m.provider].Source == cp.GroupsFromSCIM {
		_, given := s.standing(m.provider, userID).Teams[teamID]
		return given && !m.unsure
	}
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
	rules := s.loginGroups[provider]
	linked := slices.ContainsFunc(rules.Links, func(l cp.GroupLink) bool {
		return l.TeamID == teamID && l.Role == role && (rules.Source != cp.GroupsFromSCIM || s.gives(l, provider, userID))
	})
	if !linked {
		return cp.ErrNotFound
	}
	s.members[teamID][userID] = member{role: role, provider: provider}
	return nil
}

// RemoveGroupMember tira do time quem ainda está lá pelo grupo do provedor.
func (s *Store) RemoveGroupMember(ctx context.Context, teamID, userID, provider string) error {
	s.mu.Lock()
	m, in := s.members[teamID][userID]
	// Quem voltou ao grupo do SCIM, ou está numa ligação que ninguém conferiu, fica.
	held := s.loginGroups[provider].Source == cp.GroupsFromSCIM && s.held(provider, teamID, userID)
	s.mu.Unlock()
	if !in || m.provider != provider || held {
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
	old := s.groupsOf(g.Provider)
	if g.Revision != "" && g.Revision != old.Revision {
		return cp.ErrPolicyChanged
	}
	ids, names := g.Chosen(old)
	for i, id := range ids {
		if !slices.ContainsFunc(s.sentGroups(g.Provider), func(o cp.DirectoryGroup) bool { return o.ID == id && o.Name == names[i] }) {
			return cp.ErrPolicyChanged
		}
	}
	g.Links, g.Problem, g.ProblemAt = slices.Clone(g.Links), "", nil
	g.Issuer, _ = s.issuerOf(g.Provider)
	delete(s.groupsNoticeAt, g.Provider)
	s.loginGroups[g.Provider] = g
	if g.Source != cp.GroupsFromSCIM {
		return nil
	}
	// Quem ficou sem ligação não sai agora: sai no próximo login.
	for teamID, members := range s.members {
		for id, m := range members {
			if m.provider == g.Provider && !s.held(g.Provider, teamID, id) {
				m.unsure = true
				members[id] = m
			}
		}
	}
	return nil
}

// gives diz se a pessoa está no grupo recebido da ligação, com o nome que alguém viu, e pode entrar.
func (s *Store) gives(l cp.GroupLink, provider, userID string) bool {
	member, state, name := s.inGroup(l.GroupID, provider, userID)
	return member && state == "" && name == l.Group
}

// held diz se uma ligação do SCIM mantém a pessoa no time, ou se ninguém a conferiu.
func (s *Store) held(provider, teamID, userID string) bool {
	return slices.ContainsFunc(s.loginGroups[provider].Links, func(l cp.GroupLink) bool {
		member, _, _ := s.inGroup(l.GroupID, provider, userID)
		return l.TeamID == teamID && (l.GroupID == "" || member)
	})
}

func (s *Store) inGroup(groupID, provider, userID string) (member bool, state cp.MemberState, name string) {
	for _, u := range s.liveDirectoryUsers(provider) {
		for _, g := range s.sentGroups(provider) {
			if u.AccountID == userID && g.ID == groupID && slices.Contains(g.Members, u.ID) {
				return true, cp.StateOf(u), g.Name
			}
		}
	}
	return false, "", ""
}

// via são os grupos recebidos por SCIM que põem a pessoa no time.
func (s *Store) via(provider, teamID, userID string) []string {
	out := []string{}
	if rules := s.loginGroups[provider]; rules.Source == cp.GroupsFromSCIM {
		for _, l := range rules.Links {
			if l.TeamID == teamID && s.gives(l, provider, userID) {
				out = append(out, l.Group)
			}
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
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
