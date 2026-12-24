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

// directory é o SCIM de um provedor. users está na ordem de criação.
type directory struct {
	cp.Directory
	notices map[string]time.Time // o último aviso, por chave
	tokens  []directoryToken
	users   []cp.DirectoryUser
	logins  map[string]string // identificador do último login, por conta
}

type directoryToken struct {
	cp.DirectoryToken
	secret string
}

func (s *Store) directoryOf(provider string) cp.Directory {
	d := cp.NewDirectory(provider)
	if saved := s.directories[provider]; saved != nil {
		d = saved.Directory
	}
	issuer, _ := s.issuerOf(provider)
	d.Judge(issuer)
	return d
}

func (s *Store) dropDirectory(provider string) { delete(s.directories, provider) }

// Directory devolve o SCIM de um provedor.
func (s *Store) Directory(_ context.Context, provider string) (cp.Directory, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.directoryOf(provider), nil
}

// PutDirectory guarda a configuração.
func (s *Store) PutDirectory(_ context.Context, d cp.Directory) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	old, saved := s.directoryOf(d.Provider), s.directories[d.Provider]
	if saved == nil {
		saved = &directory{logins: map[string]string{}, notices: map[string]time.Time{}}
		s.directories[d.Provider] = saved
	}
	if old.Stopped == cp.GroupsMoved {
		saved.users, saved.tokens, saved.notices = nil, nil, map[string]time.Time{}
		s.dropDirectoryGroups(d.Provider)
		if g, ok := s.loginGroups[d.Provider]; ok {
			g.AdminGroupID, g.Links = "", slices.Clone(g.Links)
			for i := range g.Links {
				g.Links[i].GroupID = ""
			}
			s.loginGroups[d.Provider] = g
		}
	}
	if old.Stopped == cp.GroupsMoved || old.Claim != d.Claim {
		saved.logins = map[string]string{}
	}
	d.LastChangeAt, d.Problem, d.ProblemAt = old.LastChangeAt, "", nil
	d.Issuer, _ = s.issuerOf(d.Provider)
	saved.Directory = d
	return nil
}

// NoteDirectoryProblem anota a última recusa.
func (s *Store) NoteDirectoryProblem(_ context.Context, provider, problem string, at time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if d := s.directories[provider]; d != nil {
		d.Problem, d.ProblemAt = problem, &at
	}
	return nil
}

// ClaimDirectoryNotice reserva um aviso.
func (s *Store) ClaimDirectoryNotice(_ context.Context, provider, key string, at, since time.Time) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.directories[provider]
	if d == nil {
		return false, nil
	}
	maps.DeleteFunc(d.notices, func(_ string, last time.Time) bool { return last.Before(at.Add(-cp.NoticeMemory)) })
	if last, ok := d.notices[key]; ok && last.After(since) {
		return false, nil
	}
	d.notices[key] = at
	return true, nil
}

// CreateDirectoryToken guarda o token e põe prazo no anterior.
func (s *Store) CreateDirectoryToken(_ context.Context, t cp.DirectoryToken, secret string, until time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.directories[t.Provider]
	if d == nil {
		return cp.ErrNotFound
	}
	live := slices.DeleteFunc(slices.Clone(d.tokens), func(o directoryToken) bool { return o.Expired(t.CreatedAt) })
	if len(live) >= cp.MaxDirectoryTokens {
		return cp.ErrConflict
	}
	for i, o := range live {
		if o.ExpiresAt == nil || o.ExpiresAt.After(until) {
			live[i].ExpiresAt = &until
		}
	}
	d.tokens = append(live, directoryToken{t, secret})
	return nil
}

// token acha um token por match.
func (s *Store) directoryToken(match func(directoryToken) bool) (*directory, int, error) {
	for _, d := range s.directories {
		if i := slices.IndexFunc(d.tokens, match); i >= 0 {
			return d, i, nil
		}
	}
	return nil, 0, cp.ErrNotFound
}

// FindDirectoryToken acha o token pelo valor.
func (s *Store) FindDirectoryToken(_ context.Context, secret string) (cp.DirectoryToken, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, i, err := s.directoryToken(func(t directoryToken) bool { return t.secret == secret })
	if err != nil {
		return cp.DirectoryToken{}, err
	}
	return d.tokens[i].DirectoryToken, nil
}

// ListDirectoryTokens traz os de um provedor.
func (s *Store) ListDirectoryTokens(_ context.Context, provider string) ([]cp.DirectoryToken, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []cp.DirectoryToken{}
	if d := s.directories[provider]; d != nil {
		for _, t := range slices.Backward(d.tokens) {
			out = append(out, t.DirectoryToken)
		}
	}
	return out, nil
}

// SetDirectoryTokenUsed grava o último uso.
func (s *Store) SetDirectoryTokenUsed(_ context.Context, id string, at time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, i, err := s.directoryToken(func(t directoryToken) bool { return t.ID == id })
	if err == nil {
		d.tokens[i].LastUsedAt = &at
	}
	return err
}

// DeleteDirectoryToken apaga o token.
func (s *Store) DeleteDirectoryToken(_ context.Context, provider, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, i, err := s.directoryToken(func(t directoryToken) bool { return t.ID == id && t.Provider == provider })
	if err == nil {
		d.tokens = slices.Delete(d.tokens, i, i+1)
	}
	return err
}

// CreateDirectoryUser guarda quem o provedor mandou.
func (s *Store) CreateDirectoryUser(_ context.Context, u cp.DirectoryUser) (cp.DirectoryChange, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.settle(u, u.CreatedAt, true)
}

// ChangeDirectoryUser muda a pessoa e a conta dela.
func (s *Store) ChangeDirectoryUser(_ context.Context, provider, id string, at time.Time, change func(*cp.DirectoryUser) error) (cp.DirectoryChange, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, u := range s.liveDirectoryUsers(provider) {
		if u.ID != id {
			continue
		}
		before := u
		if err := change(&u); err != nil {
			return cp.DirectoryChange{}, err
		}
		out, err := s.settle(u, at, true)
		out.Before = before
		return out, err
	}
	return cp.DirectoryChange{}, cp.ErrNotFound
}

// dropAccess apaga os logins, também os que esperam o segundo fator, e o que age pela conta sem eles.
func (s *Store) dropAccess(accountID string) {
	s.dropSessions(accountID)
	s.dropStanding(accountID)
}

// dropStanding apaga o que age pela pessoa sem o login: ver cp.DroppedAccess.
func (s *Store) dropStanding(userID string) cp.DroppedAccess {
	tokens, chats := len(s.apiTokens), len(s.chat.links)
	s.apiTokens = slices.DeleteFunc(s.apiTokens, func(t apiToken) bool { return t.OwnerID == userID })
	s.chat.codes = slices.DeleteFunc(s.chat.codes, func(c chatCode) bool { return c.userID == userID })
	s.chat.links = slices.DeleteFunc(s.chat.links, func(l cp.ChatLink) bool { return l.UserID == userID })
	s.chat.threads = slices.DeleteFunc(s.chat.threads, func(t cp.ChatThread) bool { return t.UserID == userID })
	return cp.DroppedAccess{Tokens: tokens - len(s.apiTokens), Chats: chats - len(s.chat.links)}
}

func (s *Store) liveDirectoryUsers(provider string) []cp.DirectoryUser {
	d := s.directories[provider]
	if d == nil {
		return nil
	}
	return slices.DeleteFunc(slices.Clone(d.users), func(u cp.DirectoryUser) bool { return u.DeletedAt != nil })
}

// settle acha a conta de u, bloqueia-a ou a devolve, e grava u. sent diz que foi um aviso do
// provedor, e não um login: só ele conta no freio e como último aviso.
func (s *Store) settle(u cp.DirectoryUser, at time.Time, sent bool) (out cp.DirectoryChange, err error) {
	for _, o := range s.liveDirectoryUsers(u.Provider) {
		if o.ID != u.ID && u.DeletedAt == nil && (o.ExternalID == u.ExternalID || strings.EqualFold(o.UserName, u.UserName)) {
			return out, cp.ErrConflict
		}
	}
	d := s.directories[u.Provider]
	if d == nil {
		return out, cp.ErrNotFound
	}
	if u.AccountID == "" {
		u.AccountID, u.Conflict = s.accountFor(d, u)
	} else {
		u.Conflict = false
		for id, key := range d.logins {
			u.Conflict = u.Conflict || d.Claim != cp.SubClaim && key == u.ExternalID && id != u.AccountID
		}
	}
	if u.AccountID != "" {
		recent := 0
		for _, o := range d.users {
			if o.BlockedAt != nil && o.BlockedAt.After(at.Add(-cp.BrakeWindow)) {
				recent++
			}
		}
		acc := s.users[u.AccountID]
		if out.Blocked, out.Released, err = cp.DirectoryBlock(d.Directory, u, acc, recent, s.lastAdmin(acc.ID), sent); err != nil {
			return cp.DirectoryChange{}, err
		}
		if out.Blocked || out.Released {
			if sent && out.Blocked && !acc.Disabled {
				u.BlockedAt = &at
			}
			acc.BlockedByProvider = out.Blocked
			acc.Disabled = out.Blocked || acc.BlockedByAdmin
			s.users[acc.ID] = acc
		}
		if u.Off() || out.Released {
			s.dropAccess(acc.ID)
		}
		out.Account = s.withTeams(acc)
	}
	u.UpdatedAt = at
	if sent {
		d.LastChangeAt = &at
	}
	if i := slices.IndexFunc(d.users, func(o cp.DirectoryUser) bool { return o.ID == u.ID }); i >= 0 {
		d.users[i] = u
	} else {
		d.users = append(d.users, u)
	}
	out.User = u
	return out, nil
}

// accountFor acha a conta do provedor que tem o identificador de u.
func (s *Store) accountFor(d *directory, u cp.DirectoryUser) (id string, conflict bool) {
	var found []string
	subject := cp.SubjectIn(u.Provider, u.ExternalID)
	for id, acc := range s.users {
		key, entered := d.logins[id]
		if d.Claim == cp.SubClaim && subject != "" && acc.Subject == subject || d.Claim != cp.SubClaim && entered && key == u.ExternalID {
			found = append(found, id)
		}
	}
	if len(found) != 1 {
		return "", len(found) > 1
	}
	for _, o := range s.liveDirectoryUsers(u.Provider) {
		if o.ID != u.ID && o.AccountID == found[0] {
			return "", true
		}
	}
	return found[0], false
}

// FindDirectoryUsers traz as pessoas que um provedor mandou.
func (s *Store) FindDirectoryUsers(_ context.Context, provider string, q cp.DirectoryQuery) ([]cp.DirectoryUser, int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	people := s.liveDirectoryUsers(provider)
	if d := s.directories[provider]; d != nil && q.Field == cp.DirectoryByAccount {
		people = slices.Clone(d.users)
	}
	list := slices.DeleteFunc(people, func(u cp.DirectoryUser) bool {
		switch q.Field {
		case cp.DirectoryByAccount:
			return u.AccountID != q.Value
		case cp.DirectoryByID:
			return u.ID != q.Value
		case cp.DirectoryByUserName:
			return !strings.EqualFold(u.UserName, q.Value)
		case cp.DirectoryByExternalID:
			return u.ExternalID != q.Value
		}
		return false
	})
	total := len(list)
	list = list[min(q.Offset, total):]
	return append([]cp.DirectoryUser{}, list[:min(q.Limit, len(list))]...), total, nil
}

// MeetDirectory liga a conta que acabou de entrar à pessoa que o provedor mandou.
func (s *Store) MeetDirectory(_ context.Context, provider, accountID, key string, at time.Time) (cp.DirectoryChange, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	acc, ok := s.users[accountID]
	if !ok {
		return cp.DirectoryChange{}, cp.ErrNotFound
	}
	out, d := cp.DirectoryChange{Account: s.withTeams(acc)}, s.directories[provider]
	if d == nil || s.directoryOf(provider).Stopped != "" {
		return out, nil
	}
	if key != "" && d.Claim != cp.SubClaim {
		d.logins[accountID] = key
	}
	rank := func(u cp.DirectoryUser) int { // a viva antes da apagada; a desta conta, a de ninguém e a de outra
		n := 0
		if u.DeletedAt != nil {
			n = 3
		}
		switch u.AccountID {
		case accountID:
		case "":
			n++
		default:
			n += 2
		}
		return n
	}
	var found *cp.DirectoryUser
	for _, u := range d.users {
		if (u.AccountID == accountID || key != "" && u.ExternalID == key) && (found == nil || rank(u) <= rank(*found)) {
			found = &u
		}
	}
	if found == nil || !d.Enabled && !found.Restored {
		return out, nil
	}
	before, err := *found, error(nil)
	if found.AccountID != "" && found.AccountID != accountID {
		found.Conflict = true
		out.User = *found
		d.users[slices.IndexFunc(d.users, func(o cp.DirectoryUser) bool { return o.ID == found.ID })] = *found
	} else {
		found.Confirm()
		out, err = s.settle(*found, at, false)
	}
	out.Before = before
	if err == nil && out.User.AccountID != accountID {
		// Ninguém foi ligado: a conta é a de quem entrou, sem mudança.
		out.Account, out.Refused = s.withTeams(acc), out.User.Off()
		if out.Refused && s.lastAdmin(accountID) {
			return cp.DirectoryChange{}, cp.ErrLastAdmin
		}
	}
	return out, err
}

// ManagedAccounts são as contas que um provedor desliga e religa.
func (s *Store) ManagedAccounts(_ context.Context, provider string) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []string{}
	if d := s.directories[provider]; d != nil {
		for _, u := range d.users {
			if u.AccountID != "" && (u.DeletedAt == nil || s.users[u.AccountID].BlockedByProvider) {
				out = append(out, u.AccountID)
			}
		}
	}
	slices.Sort(out)
	return slices.Compact(out), nil
}

// SweepDirectoryUsers apaga os registros que não recusam mais ninguém.
func (s *Store) SweepDirectoryUsers(_ context.Context, provider string, at time.Time, keepFor time.Duration, keep int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.directories[provider]
	if d == nil {
		return nil
	}
	loose := slices.DeleteFunc(slices.Clone(d.users), func(u cp.DirectoryUser) bool { return u.DeletedAt == nil || u.AccountID != "" })
	slices.SortFunc(loose, func(a, b cp.DirectoryUser) int {
		return cmp.Or(b.DeletedAt.Compare(*a.DeletedAt), cmp.Compare(a.ID, b.ID))
	})
	excess := loose[min(keep, len(loose)):]
	all := slices.Clone(d.users)
	d.users = slices.DeleteFunc(d.users, func(u cp.DirectoryUser) bool {
		if u.DeletedAt == nil {
			return false
		}
		replaced := slices.ContainsFunc(all, func(o cp.DirectoryUser) bool {
			same := u.AccountID != "" && o.AccountID == u.AccountID || u.AccountID == "" && o.ExternalID == u.ExternalID
			return same && cmp.Or(o.CreatedAt.Compare(u.CreatedAt), cmp.Compare(o.ID, u.ID)) > 0
		})
		return replaced && !u.DeletedAt.After(at.Add(-cp.BrakeWindow)) ||
			u.AccountID == "" && !u.DeletedAt.After(at.Add(-keepFor)) ||
			slices.ContainsFunc(excess, func(o cp.DirectoryUser) bool { return o.ID == u.ID })
	})
	return nil
}

// ReleaseFromProvider desfaz o bloqueio do provedor.
func (s *Store) ReleaseFromProvider(_ context.Context, accountID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	acc, ok := s.users[accountID]
	if !ok {
		return cp.ErrNotFound
	}
	acc.BlockedByProvider, acc.Disabled = false, acc.BlockedByAdmin
	s.users[accountID] = acc
	s.dropAccess(accountID)
	return nil
}
