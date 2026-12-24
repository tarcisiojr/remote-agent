package memstore

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"strings"
	"time"

	cp "remote-agents/internal/controlplane"
)

func (s *Store) sentGroups(provider string) []cp.DirectoryGroup {
	return slices.DeleteFunc(slices.Clone(s.directoryGroups), func(g cp.DirectoryGroup) bool { return g.Provider != provider })
}

func (s *Store) groupTaken(g cp.DirectoryGroup) bool {
	return slices.ContainsFunc(s.sentGroups(g.Provider), func(o cp.DirectoryGroup) bool {
		return o.ID != g.ID && (strings.EqualFold(o.Name, g.Name) || g.ExternalID != "" && o.ExternalID == g.ExternalID)
	})
}

func (s *Store) notedGroups(provider string, at time.Time) {
	if d := s.directories[provider]; d != nil && (d.LastChangeAt == nil || d.LastChangeAt.Before(at)) {
		d.LastChangeAt = &at
	}
}

func (s *Store) dropDirectoryGroups(provider string) {
	s.directoryGroups = slices.DeleteFunc(s.directoryGroups, func(g cp.DirectoryGroup) bool { return g.Provider == provider })
}

// CreateDirectoryGroup guarda um grupo que o provedor mandou.
func (s *Store) CreateDirectoryGroup(_ context.Context, g cp.DirectoryGroup) (cp.DirectoryGroupChange, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.groupTaken(g) {
		return cp.DirectoryGroupChange{}, cp.ErrConflict
	}
	g.Members, g.UpdatedAt = slices.Compact(slices.Sorted(slices.Values(g.Members))), g.CreatedAt
	s.directoryGroups = append(s.directoryGroups, g)
	s.notedGroups(g.Provider, g.CreatedAt)
	return cp.DirectoryGroupChange{Group: g, Added: len(g.Members)}, nil
}

// ChangeDirectoryGroup muda ou apaga um grupo, se não tira gente demais dos times.
func (s *Store) ChangeDirectoryGroup(_ context.Context, provider, id string, at time.Time, change func(*cp.DirectoryGroup) error) (cp.DirectoryGroupChange, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.IndexFunc(s.directoryGroups, func(g cp.DirectoryGroup) bool { return g.Provider == provider && g.ID == id })
	if i < 0 {
		return cp.DirectoryGroupChange{}, cp.ErrNotFound
	}
	before := s.directoryGroups[i]
	now := before
	if now.Members = slices.Clone(before.Members); change == nil {
		now.Members = nil
	} else if err := change(&now); err != nil {
		return cp.DirectoryGroupChange{}, err
	}
	if s.groupTaken(now) {
		return cp.DirectoryGroupChange{}, cp.ErrConflict
	}
	now.Members = slices.Compact(slices.Sorted(slices.Values(now.Members)))
	removed := cp.Missing(before.Members, now.Members)
	old := slices.Clone(s.directoryGroups)
	if change == nil {
		s.directoryGroups = slices.Delete(slices.Clone(old), i, i+1)
	} else {
		now.UpdatedAt = at
		s.directoryGroups[i] = now
	}
	leaving, err := s.brakeLeaves(provider, id, removed, at)
	if err != nil {
		s.directoryGroups = old
		return cp.DirectoryGroupChange{}, err
	}
	s.notedGroups(provider, at)
	return cp.DirectoryGroupChange{Before: before, Group: now, Added: len(cp.Missing(now.Members, before.Members)), Removed: len(removed), Leaving: leaving}, nil
}

// brakeLeaves conta quem perde um time, ou o papel de administrador, por sair do grupo.
func (s *Store) brakeLeaves(provider, groupID string, removed []string, at time.Time) (int, error) {
	rules, d := s.groupsOf(provider), s.directories[provider]
	if d == nil {
		return 0, nil
	}
	var leaving []int
	recent := 0
	for i, u := range d.users {
		extra, _ := s.gaps(provider, u.AccountID)
		if u.DeletedAt == nil && slices.Contains(removed, u.ID) && slices.ContainsFunc(extra, func(teamID string) bool {
			return teamID == "" && rules.AdminGroupID == groupID ||
				slices.ContainsFunc(rules.Links, func(l cp.GroupLink) bool { return l.TeamID == teamID && l.GroupID == groupID })
		}) {
			leaving = append(leaving, i)
		} else if u.LeftAt != nil && u.LeftAt.After(at.Add(-cp.BrakeWindow)) {
			recent++
		}
	}
	if err := d.CheckLeaves(recent, len(leaving)); err != nil {
		return 0, err
	}
	for _, i := range leaving {
		d.users[i].LeftAt = &at
	}
	return len(leaving), nil
}

// FindDirectoryGroups traz os grupos de um provedor.
func (s *Store) FindDirectoryGroups(_ context.Context, provider string, q cp.DirectoryQuery) ([]cp.DirectoryGroup, int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	list := slices.DeleteFunc(s.sentGroups(provider), func(g cp.DirectoryGroup) bool {
		switch q.Field {
		case cp.DirectoryByID:
			return g.ID != q.Value
		case cp.DirectoryByName:
			return !strings.EqualFold(g.Name, q.Value)
		case cp.DirectoryByExternalID:
			return g.ExternalID != q.Value
		}
		return false
	})
	total := len(list)
	list = list[min(q.Offset, total):]
	list = append([]cp.DirectoryGroup{}, list[:min(q.Limit, len(list))]...)
	for i := range list {
		if list[i].Members = slices.Clone(list[i].Members); q.Field != cp.DirectoryByID {
			list[i].Members = nil
		}
	}
	return list, total, nil
}

// ReceivedGroups traz os grupos por nome, com o que impede cada membro de entrar.
func (s *Store) ReceivedGroups(_ context.Context, provider string) ([]cp.ReceivedGroup, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []cp.ReceivedGroup{}
	people := s.liveDirectoryUsers(provider)
	order := []cp.MemberState{cp.MemberUnknown, cp.MemberConflict, cp.MemberOff, cp.MemberWaiting}
	for _, g := range s.sentGroups(provider) {
		r := cp.ReceivedGroup{ID: g.ID, Name: g.Name, Members: len(g.Members), Pending: map[cp.MemberState]int{}, Issues: []cp.MemberIssue{}}
		for _, member := range g.Members {
			u := cp.DirectoryUser{UserName: member}
			if i := slices.IndexFunc(people, func(u cp.DirectoryUser) bool { return u.ID == member }); i >= 0 {
				u = people[i]
			}
			if state := cp.StateOf(u); state != "" {
				r.Pending[state]++
				r.Issues = append(r.Issues, cp.MemberIssue{State: state, Name: u.Name()})
			}
		}
		slices.SortStableFunc(r.Issues, func(a, b cp.MemberIssue) int {
			return cmp.Compare(slices.Index(order, a.State), slices.Index(order, b.State))
		})
		r.Issues = r.Issues[:min(cp.MaxMemberIssues, len(r.Issues))]
		out = append(out, r)
	}
	slices.SortFunc(out, func(a, b cp.ReceivedGroup) int {
		return cmp.Or(cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)), cmp.Compare(a.ID, b.ID))
	})
	return out, nil
}

func (s *Store) standing(provider, accountID string) cp.GroupStanding {
	rules := s.groupsOf(provider)
	people := s.liveDirectoryUsers(provider)
	i := slices.IndexFunc(people, func(u cp.DirectoryUser) bool { return u.AccountID == accountID && accountID != "" })
	if i < 0 || !rules.ActiveSCIM() {
		return cp.GroupStanding{}
	}
	out := rules.Standing(people[i], slices.DeleteFunc(s.sentGroups(provider), func(g cp.DirectoryGroup) bool { return !slices.Contains(g.Members, people[i].ID) }))
	for _, teamID := range slices.Sorted(maps.Keys(s.members)) {
		if m := s.members[teamID][accountID]; m.provider == provider && m.unsure {
			out.Unsure = append(out.Unsure, teamID)
		}
	}
	return out
}

// GroupStanding diz o que os grupos recebidos dão a uma conta.
func (s *Store) GroupStanding(_ context.Context, provider, accountID string) (cp.GroupStanding, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.standing(provider, accountID), nil
}

// gaps são os times que a conta tem a mais e os que lhe faltam; vazio é o papel de administrador.
func (s *Store) gaps(provider, accountID string) (extra, missing []string) {
	now, acc := s.standing(provider, accountID), s.users[accountID]
	if !now.Known {
		return nil, nil
	}
	for teamID, members := range s.members {
		m, in := members[accountID]
		role, given := now.Teams[teamID]
		switch {
		case in && m.provider == provider && !m.unsure && !now.Holds(teamID):
			extra = append(extra, teamID)
		case given && (!in || m.provider == provider && (m.role != role || m.unsure)):
			missing = append(missing, teamID)
		}
	}
	switch {
	case now.Admin == nil:
	case *now.Admin && acc.Role != cp.RoleAdmin:
		missing = append(missing, "")
	case !*now.Admin && acc.Role == cp.RoleAdmin && acc.AdminGroup == provider:
		extra = append(extra, "")
	}
	return extra, missing
}

// GroupGaps são as contas que não estão como os grupos recebidos dizem.
func (s *Store) GroupGaps(_ context.Context, provider, accountID string, limit int) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var first, then []string
	for _, id := range slices.Sorted(maps.Keys(s.users)) {
		if accountID != "" && id != accountID {
			continue
		}
		if extra, missing := s.gaps(provider, id); len(extra) > 0 {
			first = append(first, id)
		} else if len(missing) > 0 {
			then = append(then, id)
		}
	}
	first = append(first, then...)
	return first[:min(limit, len(first))], nil
}

// SetGroupAdmin dá ou tira o papel de administrador, se o grupo ainda o diz.
func (s *Store) SetGroupAdmin(_ context.Context, accountID, provider string, admin bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	extra, missing := s.gaps(provider, accountID)
	if admin && !slices.Contains(missing, "") || !admin && !slices.Contains(extra, "") {
		return cp.ErrNotFound
	}
	if !admin && s.lastAdmin(accountID) {
		return cp.ErrLastAdmin
	}
	acc := s.users[accountID]
	if acc.Role, acc.AdminGroup, acc.ExternalRole = cp.RoleDev, "", admin; admin {
		acc.Role, acc.AdminGroup = cp.RoleAdmin, provider
	}
	s.users[accountID] = acc
	return nil
}

// ReviewDirectory conta as pessoas de um provedor e traz as que pedem atenção.
func (s *Store) ReviewDirectory(_ context.Context, provider string, limit int) (cp.DirectoryReview, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v := cp.DirectoryReview{Attention: []cp.DirectoryAttention{}, Pending: map[cp.DirectoryProblem]int{}}
	d := s.directories[provider]
	accounts := slices.SortedFunc(maps.Values(s.users), func(a, b cp.User) int {
		return cmp.Or(a.CreatedAt.Compare(b.CreatedAt), cmp.Compare(a.ID, b.ID))
	})
	active := func(match func(cp.User) bool) (out []cp.User) {
		for _, a := range accounts {
			if !a.Disabled && a.Email != "" && match(a) {
				out = append(out, a)
			}
		}
		return out
	}
	found := map[cp.DirectoryProblem][]cp.DirectoryAttention{}
	add := func(p cp.DirectoryProblem, name, email, id string) {
		found[p] = append(found[p], cp.DirectoryAttention{Problem: p, Name: name, Email: email, UserID: id})
	}
	sent := map[string]bool{}
	for _, u := range s.liveDirectoryUsers(provider) {
		v.Total++
		sent[u.AccountID] = true
		off := !u.Active && !u.Restored
		if off {
			v.Off++
		}
		email := cmp.Or(u.Profile.Email, u.UserName)
		switch {
		case u.AccountID == "" && off:
			id := ""
			if same := active(func(a cp.User) bool {
				return a.Origin() == provider && (strings.EqualFold(a.Email, u.Profile.Email) || strings.EqualFold(a.Email, u.UserName))
			}); len(same) > 0 {
				id = slices.MinFunc(same, func(a, b cp.User) int {
					return cmp.Or(cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)), cmp.Compare(a.ID, b.ID))
				}).ID
			}
			add(cp.PersonLost, u.Name(), email, id)
		case u.Conflict:
			add(cp.PersonConflict, u.Name(), email, u.AccountID)
		case u.Restored:
			add(cp.PersonRestored, u.Name(), email, u.AccountID)
		case u.AccountID == "":
			add(cp.PersonWaiting, u.Name(), email, "")
		}
	}
	for _, a := range accounts {
		if a.Origin() != provider {
			continue
		}
		if !a.Disabled && d != nil && d.Enabled && !sent[a.ID] {
			add(cp.PersonUnmanaged, a.Name, a.Email, a.ID)
		}
		if a.BlockedByProvider {
			for _, o := range active(func(o cp.User) bool { return o.ID != a.ID && strings.EqualFold(o.Email, a.Email) }) {
				add(cp.PersonOtherAccount, o.Name, o.Email, o.ID)
			}
		}
	}
	// Primeiro quem parece ter uma conta ativa: é quem pode continuar entrando.
	slices.SortStableFunc(found[cp.PersonLost], func(a, b cp.DirectoryAttention) int {
		return cmp.Compare(min(len(b.UserID), 1), min(len(a.UserID), 1))
	})
	for _, p := range slices.Sorted(maps.Keys(found)) {
		v.Pending[p] = len(found[p])
		v.Attention = append(v.Attention, found[p][:min(limit, len(found[p]))]...)
	}
	return v, nil
}
