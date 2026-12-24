package memstore

import (
	"cmp"
	"context"
	"slices"
	"time"

	cp "remote-agents/internal/controlplane"
)

// chatData é a conversa pelos serviços de chat.
type chatData struct {
	channels []cp.ChatChannel
	codes    []chatCode
	links    []cp.ChatLink
	threads  []cp.ChatThread
	messages []chatMessage
}

type chatCode struct {
	userID, service, hash string
	expires               time.Time
}

type chatMessage struct {
	cp.ChatMessage
	done bool
}

// ChatChannels traz os serviços configurados, por nome.
func (s *Store) ChatChannels(context.Context) ([]cp.ChatChannel, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.chat.channels), nil
}

func (s *Store) chatChannel(service string) int {
	return slices.IndexFunc(s.chat.channels, func(c cp.ChatChannel) bool { return c.Service == service })
}

// PutChatChannel grava a configuração do canal.
func (s *Store) PutChatChannel(_ context.Context, c cp.ChatChannel) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.chatChannel(c.Service)
	if i < 0 {
		c.ReceivedAt, c.SentAt, c.FailedAt, c.Failure = nil, nil, nil, ""
		s.chat.channels = append(s.chat.channels, c)
		slices.SortFunc(s.chat.channels, func(a, b cp.ChatChannel) int { return cmp.Compare(a.Service, b.Service) })
		return nil
	}
	old := s.chat.channels[i]
	if old.Account != c.Account {
		s.dropChat(c.Service)
	}
	c.ReceivedAt, c.SentAt, c.FailedAt, c.Failure = old.ReceivedAt, old.SentAt, old.FailedAt, old.Failure
	s.chat.channels[i] = c
	return nil
}

// dropChat apaga as contas ligadas ao serviço, com os códigos e os fios.
func (s *Store) dropChat(service string) {
	s.chat.codes = slices.DeleteFunc(s.chat.codes, func(c chatCode) bool { return c.service == service })
	s.chat.links = slices.DeleteFunc(s.chat.links, func(l cp.ChatLink) bool { return l.Service == service })
	s.chat.threads = slices.DeleteFunc(s.chat.threads, func(t cp.ChatThread) bool { return t.Service == service })
}

// DeleteChatChannel apaga o canal, com as contas ligadas a ele.
func (s *Store) DeleteChatChannel(_ context.Context, service string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.chatChannel(service)
	if i < 0 {
		return cp.ErrNotFound
	}
	s.chat.channels = slices.Delete(s.chat.channels, i, i+1)
	s.dropChat(service)
	return nil
}

// NoteChatChannel guarda como vai o canal.
func (s *Store) NoteChatChannel(_ context.Context, service string, received, sent bool, failure string, at time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.chatChannel(service)
	if i < 0 {
		return nil
	}
	c := &s.chat.channels[i]
	if received {
		c.ReceivedAt = &at
	}
	if sent {
		c.SentAt = &at
	}
	if failure != "" {
		c.FailedAt, c.Failure = &at, failure
	}
	return nil
}

// PutChatCode troca o código da pessoa no serviço.
func (s *Store) PutChatCode(_ context.Context, userID, service, hash string, expires time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	u, ok := s.users[userID]
	if !ok || s.chatChannel(service) < 0 {
		return cp.ErrNotFound
	}
	if u.Disabled || u.MustChangePassword {
		return cp.ErrForbidden
	}
	s.chat.codes = slices.DeleteFunc(s.chat.codes, func(c chatCode) bool { return c.userID == userID && c.service == service })
	s.chat.codes = append(s.chat.codes, chatCode{userID, service, hash, expires})
	return nil
}

// TakeChatCode gasta o código e liga a conta a quem o gerou.
func (s *Store) TakeChatCode(_ context.Context, hash string, l cp.ChatLink) (cp.ChatLink, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.IndexFunc(s.chat.codes, func(c chatCode) bool { return c.hash == hash && c.service == l.Service })
	if i < 0 || !s.chat.codes[i].expires.After(l.CreatedAt) {
		return l, cp.ErrNotFound
	}
	l.UserID = s.chat.codes[i].userID
	s.chat.codes = slices.Delete(s.chat.codes, i, i+1)
	for i, old := range s.chat.links {
		if old.Service != l.Service || old.Account != l.Account {
			continue
		}
		if old.UserID != l.UserID {
			return l, cp.ErrChatTaken
		}
		old.Name, old.Channel = l.Name, l.Channel
		s.chat.links[i] = old
		return l, nil
	}
	s.dropChatLink(l.UserID, l.Service)
	s.chat.links = append(s.chat.links, l)
	slices.SortFunc(s.chat.links, func(a, b cp.ChatLink) int {
		return cmp.Or(cmp.Compare(a.UserID, b.UserID), cmp.Compare(a.Service, b.Service))
	})
	return l, nil
}

// dropChatLink desfaz a ligação, com os fios dela, e diz se havia uma.
func (s *Store) dropChatLink(userID, service string) bool {
	before := len(s.chat.links)
	s.chat.links = slices.DeleteFunc(s.chat.links, func(l cp.ChatLink) bool { return l.UserID == userID && l.Service == service })
	s.chat.threads = slices.DeleteFunc(s.chat.threads, func(t cp.ChatThread) bool { return t.UserID == userID && t.Service == service })
	return len(s.chat.links) < before
}

// ChatLinks traz as contas da pessoa; vazio, as de todos.
func (s *Store) ChatLinks(_ context.Context, userID string) ([]cp.ChatLink, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.DeleteFunc(slices.Clone(s.chat.links), func(l cp.ChatLink) bool { return userID != "" && l.UserID != userID }), nil
}

// ChatAccount acha a conta pelo que o serviço diz dela.
func (s *Store) ChatAccount(_ context.Context, service, account string) (cp.ChatLink, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, l := range s.chat.links {
		if l.Service == service && l.Account == account {
			return l, nil
		}
	}
	return cp.ChatLink{}, cp.ErrNotFound
}

// DeleteChatLink desfaz a ligação, com os fios dela.
func (s *Store) DeleteChatLink(_ context.Context, userID, service string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.dropChatLink(userID, service) {
		return cp.ErrNotFound
	}
	return nil
}

// ChatThreads traz os fios.
func (s *Store) ChatThreads(_ context.Context, f cp.ChatThreadFilter) ([]cp.ChatThread, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	is := func(want, got string) bool { return want == "" || want == got }
	out := []cp.ChatThread{}
	for _, t := range s.chat.threads {
		if is(f.UserID, t.UserID) && is(f.Service, t.Service) && is(f.SandboxID, t.SandboxID) && is(f.Session, t.Session) &&
			is(f.Channel, t.Channel) && is(f.Thread, t.Thread) && (!f.Awaiting || t.Awaiting) {
			out = append(out, t)
		}
	}
	slices.SortFunc(out, func(a, b cp.ChatThread) int { return cmp.Compare(a.ID, b.ID) })
	return out, nil
}

// PutChatThread cria o fio da sessão ou troca o que muda nele.
func (s *Store) PutChatThread(_ context.Context, t cp.ChatThread) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	t.ToldAt, t.SessionCreatedAt = cp.ChatTime(t.ToldAt), cp.ChatTime(t.SessionCreatedAt) // como o Postgres
	linked := slices.ContainsFunc(s.chat.links, func(l cp.ChatLink) bool { return l.UserID == t.UserID && l.Service == t.Service })
	if _, ok := s.sandboxes[t.SandboxID]; !ok || !linked {
		return cp.ErrNotFound
	}
	i := slices.IndexFunc(s.chat.threads, func(o cp.ChatThread) bool {
		return o.UserID == t.UserID && o.Service == t.Service && o.SandboxID == t.SandboxID && o.Session == t.Session && o.SessionCreatedAt.Equal(t.SessionCreatedAt)
	})
	if i < 0 {
		s.chat.threads = append(s.chat.threads, t)
		return nil
	}
	t.ID = s.chat.threads[i].ID
	s.chat.threads[i] = t
	return nil
}

// TakeChatMessage reserva a mensagem e conta as da mesma conta desde since.
func (s *Store) TakeChatMessage(_ context.Context, m cp.ChatMessage, since time.Time) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 1
	for _, o := range s.chat.messages {
		if o.Service == m.Service && o.ID == m.ID {
			return 0, cp.ErrConflict
		}
		if o.Service == m.Service && o.Account == m.Account && o.ReceivedAt.After(since) {
			n++
		}
	}
	s.chat.messages = append(s.chat.messages, chatMessage{ChatMessage: m})
	return n, nil
}

// EndChatMessage diz que a mensagem teve resposta.
func (s *Store) EndChatMessage(_ context.Context, service, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, m := range s.chat.messages {
		if m.Service == service && m.ID == id {
			s.chat.messages[i].done = true
			return nil
		}
	}
	return cp.ErrNotFound
}

// LostChatMessages traz as que ficaram sem resposta, das mais antigas.
func (s *Store) LostChatMessages(_ context.Context, service string, stuck time.Time, except []string, limit int) ([]cp.ChatMessage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var lost []cp.ChatMessage
	for _, m := range s.chat.messages {
		if !m.done && m.Service == service && !m.ReceivedAt.After(stuck) && !slices.Contains(except, m.Channel) {
			lost = append(lost, m.ChatMessage)
		}
	}
	slices.SortFunc(lost, func(a, b cp.ChatMessage) int {
		return cmp.Or(a.ReceivedAt.Compare(b.ReceivedAt), cmp.Compare(a.ID, b.ID))
	})
	return lost[:min(limit, len(lost))], nil
}

// ForgetChatMessages apaga as recebidas antes de old.
func (s *Store) ForgetChatMessages(_ context.Context, old time.Time) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	open := 0
	s.chat.messages = slices.DeleteFunc(s.chat.messages, func(m chatMessage) bool {
		gone := m.ReceivedAt.Before(old)
		if gone && !m.done {
			open++
		}
		return gone
	})
	return open, nil
}
