package chat

import (
	"cmp"
	"context"
	"errors"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/cilog"
	"remote-agents/internal/ids"
	"remote-agents/internal/protocol"
)

const (
	// alertLife é até quando um alerta ainda vale um aviso.
	alertLife = 24 * time.Hour
	// Depois de uma falha, o serviço que não respondeu espera restAfterDown, e a pessoa cuja
	// conversa ele recusou, restAfterRefusal.
	restAfterDown    = 30 * time.Second
	restAfterRefusal = 5 * time.Minute
	// sendFor é quanto se espera o serviço por uma mensagem, e readFor, a sandbox pela
	// resposta do agente.
	sendFor = 10 * time.Second
	readFor = 10 * time.Second
	// maxQuote e maxName são quantos caracteres do agente e de um nome vão ao chat.
	maxQuote = 3000
	maxName  = 120
)

// Watch avisa as pessoas até ctx acabar.
func (s *Service) Watch(ctx context.Context, every time.Duration) {
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		if err := s.Pass(ctx); err != nil && ctx.Err() == nil {
			s.Log.WarnContext(ctx, "os avisos pelo chat falharam", "erro", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// outlet é um canal ligado.
type outlet struct {
	p       Provider
	secrets Secrets
}

// Pass conta às pessoas o que mudou nas sessões delas, e a quem mandou uma mensagem que se
// perdeu, que ela pode não ter chegado.
func (s *Service) Pass(ctx context.Context) error {
	channels, err := s.Store.ChatChannels(ctx)
	if err != nil {
		return err
	}
	outlets := map[string]outlet{}
	for _, c := range channels {
		p, err := s.provider(c.Service)
		if err != nil || !c.Enabled {
			continue
		}
		secrets, err := s.secrets(ctx, c)
		if err != nil {
			return err
		}
		outlets[c.Service] = outlet{p, secrets}
	}
	return errors.Join(s.sweep(ctx, outlets), s.tellAll(ctx, outlets))
}

func (s *Service) sweep(ctx context.Context, outlets map[string]outlet) error {
	now := s.Now().UTC()
	lost, err := s.Store.LostChatMessages(ctx, now.Add(-lostAfter), now.Add(-keepMessages))
	for _, m := range lost {
		if o, ok := outlets[m.Service]; ok {
			_, _ = s.send(ctx, o.p, o.secrets, Address{m.Channel, m.Thread}, Message{Text: "Não sei se a sua última mensagem neste fio chegou. Confira na sessão antes de mandar de novo."})
		}
	}
	return err
}

func (s *Service) tellAll(ctx context.Context, outlets map[string]outlet) error {
	links, err := s.Store.ChatLinks(ctx, "")
	if err != nil || len(links) == 0 || len(outlets) == 0 {
		return err
	}
	live, err := s.Live.List(ctx)
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	var failed error
	for _, l := range live {
		for _, session := range l.Sessions {
			if session.Alert == nil {
				continue
			}
			key := l.ID + "/" + session.Name + "/" + session.Alert.At.String()
			if s.told[key] {
				seen[key] = true
				continue
			}
			if session.Attached > 0 && session.Alert.Kind != protocol.AlertDone {
				continue // a pessoa está vendo
			}
			done, err := s.tell(ctx, outlets, links, l.ID, session)
			failed = errors.Join(failed, err)
			seen[key] = done && err == nil
		}
	}
	s.told = seen
	return failed
}

// tell conta o alerta em cada conta ligada do dono da sandbox. false se vale tentar de novo.
func (s *Service) tell(ctx context.Context, outlets map[string]outlet, links []cp.ChatLink, sandboxID string, session protocol.SessionInfo) (bool, error) {
	now := s.Now()
	if now.Sub(session.Alert.At) > alertLife {
		return true, nil
	}
	sb, err := s.Store.GetSandbox(ctx, sandboxID)
	if errors.Is(err, cp.ErrNotFound) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	all := true
	for _, link := range links {
		o, on := outlets[link.Service]
		if link.UserID != sb.OwnerID || !on || !session.Alert.At.After(link.CreatedAt) {
			continue
		}
		if now.Before(s.rest[link.Service]) || now.Before(s.rest[link.Service+"/"+link.UserID]) {
			all = false
			continue
		}
		done, err := s.tellOne(ctx, o, link, sb, session)
		if err != nil {
			return false, err
		}
		all = all && done
	}
	return all, nil
}

func (s *Service) tellOne(ctx context.Context, o outlet, link cp.ChatLink, sb cp.Sandbox, session protocol.SessionInfo) (bool, error) {
	user, err := s.Store.GetUser(ctx, link.UserID)
	if err != nil {
		return false, err
	}
	if err := s.permit(ctx, user); err != nil || !talksTo(user, sb) {
		if errors.Is(err, cp.ErrForbidden) {
			err = nil
		}
		return false, err
	}
	thread := cp.ChatThread{
		ID: ids.New("cht"), UserID: user.ID, Service: link.Service, SandboxID: sb.ID, Session: session.Name, SessionCreatedAt: session.CreatedAt, Channel: link.Channel,
	}
	known, err := s.find(ctx, thread)
	if err != nil {
		return false, err
	}
	if known != nil {
		thread = *known
	}
	ended := session.Alert.Kind == protocol.AlertDone
	if thread.Muted || thread.ToldAt.Equal(session.Alert.At) || ended && !thread.Awaiting || !ended && !waits(session) {
		return true, nil
	}
	content, err := s.Platform.ChatContent(ctx, sb)
	if err != nil {
		return false, err
	}
	at, err := s.send(ctx, o.p, o.secrets, Address{thread.Channel, thread.Thread}, s.message(ctx, sb, session, content))
	if err != nil {
		if errors.Is(err, ErrUnavailable) {
			s.rest[link.Service] = s.Now().Add(restAfterDown)
		} else {
			s.rest[link.Service+"/"+link.UserID] = s.Now().Add(restAfterRefusal)
		}
		return false, nil
	}
	before := thread.ToldAt
	err = s.change(ctx, thread, func(o *cp.ChatThread) {
		if known != nil && !o.ToldAt.Equal(before) {
			return // a pessoa escreveu enquanto isto saía, e espera por outra resposta
		}
		o.Channel, o.Thread, o.ToldAt = at.Channel, at.Thread, session.Alert.At
		if ended || session.Alert.Kind == protocol.AlertError {
			o.Awaiting = false
		}
	})
	if err != nil && !errors.Is(err, cp.ErrNotFound) {
		// Já saiu: tentar de novo repetiria o aviso a cada volta.
		s.Log.ErrorContext(ctx, "o fio do chat não foi guardado", "sandbox", sb.ID, "erro", err)
	}
	return true, nil
}

// find acha o fio da sessão, como está no banco.
func (s *Service) find(ctx context.Context, t cp.ChatThread) (*cp.ChatThread, error) {
	list, err := s.Store.ChatThreads(ctx, cp.ChatThreadFilter{UserID: t.UserID, Service: t.Service, SandboxID: t.SandboxID, Session: t.Session})
	for _, o := range list {
		if o.SessionCreatedAt.Equal(t.SessionCreatedAt) {
			return &o, err
		}
	}
	return nil, err
}

// change troca o fio a partir do que está no banco: quem recebe e quem avisa mexem nele ao
// mesmo tempo. Só a réplica ativa faz as duas coisas.
func (s *Service) change(ctx context.Context, t cp.ChatThread, fn func(*cp.ChatThread)) error {
	s.threads.Lock()
	defer s.threads.Unlock()
	now, err := s.find(ctx, t)
	if err != nil {
		return err
	}
	if now != nil {
		t = *now
	}
	fn(&t)
	return s.Store.PutChatThread(ctx, t)
}

func (s *Service) message(ctx context.Context, sb cp.Sandbox, session protocol.SessionInfo, content bool) Message {
	m := Message{Title: title(sb, session, content), Links: []Link{{s.Platform.SessionURL(sb.ID, session.Name), "Abrir a sessão"}}}
	if session.Alert.Kind == protocol.AlertDone {
		m.Text = "O agente respondeu. As regras não deixam a resposta sair para o chat; leia na sessão."
		if content {
			var cut bool
			m.Text = "O agente respondeu:"
			m.Quote, cut = s.reply(ctx, sb.ID, session)
			switch {
			case m.Quote == "":
				m.Text = "O agente terminou, sem um texto para mostrar aqui."
			case cut:
				m.Text = "O agente respondeu. Este é o começo; o resto está na sessão:"
			}
		}
		return m
	}
	m.Text = "O agente " + cp.ChatAlert(session.Alert.Kind) + "."
	switch {
	case content && session.Input == protocol.InputReady:
		m.Text += " Responda neste fio ou na sessão."
	case session.Input == protocol.InputWaiting:
		m.Text += " Isto só se responde na sessão."
	}
	if content {
		m.Quote, _ = outgoing(session.Alert.Text, maxQuote)
	}
	return m
}

// reply é a resposta do agente e se ela veio cortada. Uma sandbox antiga só tem a primeira
// linha, que vem no alerta.
func (s *Service) reply(ctx context.Context, sandboxID string, session protocol.SessionInfo) (string, bool) {
	ctx, cancel := context.WithTimeout(ctx, readFor)
	defer cancel()
	var r protocol.Reply
	err := s.Replies.Workspace(ctx, sandboxID, protocol.ReplyPath(session.Name), &r)
	if err != nil || !r.At.Equal(session.Alert.At) {
		text, _ := outgoing(session.Alert.Text, maxQuote)
		return text, text != ""
	}
	text, cut := outgoing(r.Text, maxQuote)
	return text, cut || r.Truncated
}

// send manda a mensagem e anota no canal como foi.
func (s *Service) send(ctx context.Context, p Provider, secrets Secrets, to Address, m Message) (Address, error) {
	ctx, cancel := context.WithTimeout(ctx, sendFor)
	defer cancel()
	at, err := p.Send(ctx, secrets, to, m)
	noted := context.WithoutCancel(ctx)
	if err != nil {
		s.Log.WarnContext(ctx, "a mensagem não saiu para o chat", "canal", p.ID(), "motivo", reason(err))
		s.note(noted, p.ID(), false, false, reason(err))
		return at, err
	}
	s.note(noted, p.ID(), false, true, "")
	return at, nil
}

// title é a sandbox e a sessão. O assunto da sessão é o agente que dá: só vai com o conteúdo.
func title(sb cp.Sandbox, session protocol.SessionInfo, content bool) string {
	name := session.Name
	if content {
		name = cmp.Or(session.Title, name)
	}
	return oneLine(cp.ChatTitle(sb, content)+" · "+name, maxName)
}

// oneLine deixa um nome numa linha, sem segredo nem caractere que não se vê.
func oneLine(text string, limit int) string {
	text, _ = outgoing(strings.Join(strings.Fields(text), " "), limit)
	return text
}

// outgoing prepara um texto de dentro para sair: sem o que parece credencial e sem o que quem
// lê não veria. Diz se cortou.
func outgoing(text string, limit int) (string, bool) {
	// Os segredos por último: um caractere invisível no meio de um o esconderia da busca.
	text = strings.Map(func(r rune) rune {
		switch {
		case r == '\n':
			return r
		case r == '\t' || unicode.Is(unicode.Zs, r):
			return ' '
		case cp.HiddenRune(r) || protocol.Invisible(r):
			return -1
		}
		return r
	}, strings.ToValidUTF8(text, ""))
	text = strings.TrimSpace(cilog.HideSecrets(text))
	if utf8.RuneCountInString(text) <= limit {
		return text, false
	}
	return strings.TrimSpace(string([]rune(text)[:limit])) + "…", true
}
