package memstore

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	cp "remote-agents/internal/controlplane"
)

// withTeams devolve a pessoa com os times dela, por nome.
func (s *Store) withTeams(u cp.User) cp.User {
	u.Teams = []cp.Membership{}
	u.SecondFactor = s.factor(u.ID, true) >= 0
	for id, members := range s.members {
		if m, ok := members[u.ID]; ok {
			t := s.teams[id]
			u.Teams = append(u.Teams, cp.Membership{TeamID: id, Name: t.Name, Role: m.role, FromGroup: m.provider, Org: s.org.Policy, Team: t.Policy})
		}
	}
	slices.SortFunc(u.Teams, func(a, b cp.Membership) int { return cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) })
	return u
}

// checkTeam confere se o dono faz parte do time do recurso.
func (s *Store) checkTeam(teamID, ownerID string) error {
	if _, ok := s.members[teamID][ownerID]; teamID != "" && !ok {
		return cp.ErrNotInTeam
	}
	return nil
}

// leaveTeam devolve ao dono os recursos do time; userID vazio vale para todos.
func (s *Store) leaveTeam(teamID, userID string) {
	left := func(team, owner string) bool { return team == teamID && (userID == "" || owner == userID) }
	s.dropShares(func(o cp.SessionShare) bool { return left(o.TeamID, o.UserID) || left(o.TeamID, o.OwnerID) })
	s.dropHandoffs(func(h cp.Handoff) bool { return left(h.TeamID, h.UserID) || left(h.TeamID, h.OwnerID) })
	s.leaveTeamNetwork(teamID, userID)
	for _, r := range s.sandboxes {
		if left(r.TeamID, r.OwnerID) {
			r.TeamID = ""
			s.setSandbox(r)
		}
	}
	for id, r := range s.triggers {
		if left(r.TeamID, r.OwnerID) {
			r.TeamID = ""
			s.triggers[id] = r
		}
	}
	for id, r := range s.memories {
		if left(r.TeamID, r.OwnerID) {
			r.TeamID = ""
			s.memories[id] = r
		}
	}
	for id, r := range s.blueprints {
		if left(r.TeamID, r.CreatedBy) && (userID == "" || r.AccountTeam != teamID) {
			r.TeamID = ""
			s.blueprints[id] = r
		}
	}
}

// Organization devolve a organização da instalação.
func (s *Store) Organization(context.Context) (cp.Organization, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	o := s.org
	o.Revision = revision(o.Name, o.Policy)
	return o, nil
}

// revision resume o nome e as regras, como o banco.
func revision(name string, p cp.TeamPolicy) string {
	data, _ := json.Marshal(p)
	return fmt.Sprintf("%x", sha256.Sum256(append([]byte(name+"\n"), data...)))
}

// SetOrganization troca o nome e as regras.
func (s *Store) SetOrganization(_ context.Context, o cp.Organization) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if o.Revision != "" && o.Revision != revision(s.org.Name, s.org.Policy) {
		return cp.ErrPolicyChanged
	}
	o.Revision = ""
	s.org = o
	return nil
}

// securityRules lê as regras com o mu travado.
func (s *Store) securityRules() cp.SecurityRules {
	r := cp.SecurityRules{TeamPolicy: s.org.Policy, APITokens: s.tokenPolicy, Profiles: cp.DefaultProfilePolicy}
	if s.profiles.policy != nil {
		r.Profiles = *s.profiles.policy
	}
	return r
}

// SecurityRules devolve as regras de segurança da organização.
func (s *Store) SecurityRules(context.Context) (cp.SecurityRules, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.securityRules(), nil
}

// SetSecurityRules as troca, todas ou nenhuma.
func (s *Store) SetSecurityRules(_ context.Context, r cp.SecurityRules, seen string, audit cp.AuditEntry) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.securityRules().Revision() != seen {
		return cp.ErrPolicyChanged
	}
	s.org.Policy, s.tokenPolicy, s.profiles.policy = r.TeamPolicy, r.APITokens, &r.Profiles
	s.appendAudit(audit)
	return nil
}

func (s *Store) teamNameTaken(t cp.Team) bool {
	for id, o := range s.teams {
		if id != t.ID && strings.EqualFold(o.Name, t.Name) {
			return true
		}
	}
	return false
}

// CreateTeam cria um time.
func (s *Store) CreateTeam(_ context.Context, t cp.Team) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.teamNameTaken(t) {
		return cp.ErrConflict
	}
	t.CreatedAt = time.Now().UTC()
	s.teams[t.ID], s.members[t.ID], s.teamRepos[t.ID] = t, map[string]member{}, cp.AllRepos
	return nil
}

// UpdateTeam troca o nome e as regras do time.
func (s *Store) UpdateTeam(_ context.Context, t cp.Team) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	old, ok := s.teams[t.ID]
	if !ok {
		return cp.ErrNotFound
	}
	if s.teamNameTaken(t) {
		return cp.ErrConflict
	}
	if t.Revision != "" && t.Revision != revision(old.Name, old.Policy) {
		return cp.ErrPolicyChanged
	}
	old.Name, old.Policy = t.Name, t.Policy
	s.teams[t.ID] = old
	return nil
}

// GetTeam devolve um time.
func (s *Store) GetTeam(_ context.Context, id string) (cp.Team, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.teams[id]
	if !ok {
		return cp.Team{}, cp.ErrNotFound
	}
	t.Members, t.Revision = len(s.members[id]), revision(t.Name, t.Policy)
	return t, nil
}

// ListTeams traz os times por nome.
func (s *Store) ListTeams(context.Context) ([]cp.Team, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []cp.Team{}
	for id, t := range s.teams {
		t.Members, t.Revision = len(s.members[id]), revision(t.Name, t.Policy)
		out = append(out, t)
	}
	slices.SortFunc(out, func(a, b cp.Team) int { return cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) })
	return out, nil
}

// DeleteTeam apaga o time; os recursos dele voltam a ser pessoais.
func (s *Store) DeleteTeam(_ context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.teams[id]; !ok {
		return cp.ErrNotFound
	}
	delete(s.teams, id)
	delete(s.members, id)
	s.unlinkTeam(id)
	delete(s.teamRepos, id)
	delete(s.budgets, id)
	maps.DeleteFunc(s.connections, func(_ string, c cp.Connection) bool { return c.TeamID == id })
	maps.DeleteFunc(s.variables, func(_ string, v cp.Variable) bool { return v.TeamID == id })
	maps.DeleteFunc(s.mcpServers, func(_ string, m cp.MCPServer) bool { return m.TeamID == id })
	s.dropMCPLogins()
	s.leaveTeam(id, "")
	s.profiles.dropTeam(id)
	return nil
}

// ListMembers traz os membros por nome.
func (s *Store) ListMembers(_ context.Context, teamID string) ([]cp.Member, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []cp.Member{}
	for id, m := range s.members[teamID] {
		u := s.users[id]
		out = append(out, cp.Member{UserID: id, Name: u.Name, Email: u.Email, Role: m.role, FromGroup: m.provider != "", Fixed: s.groupHolds(teamID, id, m), Via: s.via(m.provider, teamID, id)})
	}
	slices.SortFunc(out, func(a, b cp.Member) int {
		return cmp.Or(cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)), cmp.Compare(a.UserID, b.UserID))
	})
	return out, nil
}

// AddMember põe a pessoa no time.
func (s *Store) AddMember(_ context.Context, teamID, userID string, role cp.TeamRole) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, team := s.teams[teamID]
	if _, person := s.users[userID]; !team || !person {
		return cp.ErrNotFound
	}
	if _, in := s.members[teamID][userID]; in {
		return cp.ErrConflict
	}
	s.members[teamID][userID] = member{role: role}
	return nil
}

// SetMemberRole muda o papel de quem está no time. Não readmite quem acabou de sair.
func (s *Store) SetMemberRole(_ context.Context, teamID, userID string, role cp.TeamRole) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	m, in := s.members[teamID][userID]
	if !in {
		return cp.ErrNotFound
	}
	m.role = role
	s.members[teamID][userID] = m
	return nil
}

// RemoveMember tira a pessoa do time e devolve a ela o que era dela.
func (s *Store) RemoveMember(_ context.Context, teamID, userID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.members[teamID][userID]; !ok {
		return cp.ErrNotFound
	}
	delete(s.members[teamID], userID)
	s.leaveTeam(teamID, userID)
	return nil
}
