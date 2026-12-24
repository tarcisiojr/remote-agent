package chat

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"sync"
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
	// Depois de uma falha, o serviço que não respondeu espera restAfterDown, e a conversa que
	// ele recusou, restAfterRefusal.
	restAfterDown    = 30 * time.Second
	restAfterRefusal = 5 * time.Minute
	// maxRest é o máximo que se espera quando o serviço diz quanto.
	maxRest = 5 * time.Minute
	// maxNotices é quantos avisos uma pessoa recebe num serviço a cada rateWindow; os outros
	// esperam. Uma sandbox pode inventar quantos alertas quiser.
	maxNotices = 10
	// atOnce é quantas pessoas são avisadas ao mesmo tempo, e tellFor, até quando se começa
	// outro aviso para a mesma na volta: a sandbox que não responde só atrasa o dono.
	atOnce  = 16
	tellFor = 15 * time.Second
	// sweepBatch é quantas mensagens perdidas se contam por volta, em cada serviço.
	sweepBatch = 20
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
	var work sync.WaitGroup
	var swept error
	work.Go(func() { swept = s.sweep(ctx, outlets) })
	told := s.tellAll(ctx, outlets)
	work.Wait()
	return errors.Join(swept, told)
}

// sweep conta as mensagens que ficaram sem resposta. Cada uma só é dada por encerrada depois
// de a pessoa saber, ou quando já faz tempo demais para isso importar.
func (s *Service) sweep(ctx context.Context, outlets map[string]outlet) error {
	forgotten, err := s.Store.ForgetChatMessages(ctx, s.Now().UTC().Add(-keepMessages))
	if forgotten > 0 {
		s.Log.WarnContext(ctx, "mensagens do chat sem resposta foram esquecidas sem a pessoa saber", "quantas", forgotten)
	}
	errs := make([]error, len(outlets))
	var work sync.WaitGroup
	for i, id := range slices.Sorted(maps.Keys(outlets)) {
		work.Go(func() { errs[i] = s.sweepOne(ctx, outlets[id]) })
	}
	work.Wait()
	return errors.Join(append(errs, err)...)
}

func (s *Service) sweepOne(ctx context.Context, o outlet) error {
	service := o.p.ID()
	lost, err := s.Store.LostChatMessages(ctx, service, s.Now().UTC().Add(-lostAfter), s.restingIn(service), sweepBatch)
	started, told := time.Now(), map[Address]bool{}
	for _, m := range lost {
		at := Address{m.Channel, m.Thread}
		if !told[at] {
			if s.resting(service, m.Channel) || time.Since(started) > tellFor {
				continue
			}
			if _, err := s.send(ctx, o.p, o.secrets, at, Message{Text: "Não sei se a sua última mensagem neste fio chegou. Confira na sessão antes de mandar de novo."}); err != nil {
				continue
			}
			told[at] = true
		}
		err = errors.Join(err, s.Store.EndChatMessage(ctx, service, m.ID))
	}
	return err
}

// news é o que ainda não se contou de uma sandbox.
type news struct {
	sandbox  cp.Sandbox
	sessions []protocol.SessionInfo
}

func (s *Service) tellAll(ctx context.Context, outlets map[string]outlet) error {
	links, err := s.Store.ChatLinks(ctx, "")
	if err != nil || len(links) == 0 || len(outlets) == 0 {
		return err
	}
	live, err := s.live(ctx)
	if err != nil {
		return err
	}
	seen, failed, people := s.untold(ctx, links, live)
	// Cada volta começa por outra pessoa, e nenhuma espera pela sandbox de outra.
	order := slices.Sorted(maps.Keys(people))
	s.round++
	first := s.round % max(1, len(order))
	var mu sync.Mutex
	var work sync.WaitGroup
	slots := make(chan struct{}, atOnce)
	for _, id := range slices.Concat(order[first:], order[:first]) {
		slots <- struct{}{}
		work.Go(func() {
			defer func() { <-slots }()
			done, err := s.tellPerson(ctx, outlets, links, id, people[id])
			mu.Lock()
			defer mu.Unlock()
			failed = errors.Join(failed, err)
			for _, key := range done {
				seen[key] = true
			}
		})
	}
	work.Wait()
	s.told = seen
	return failed
}

func alertKey(sandboxID string, session protocol.SessionInfo) string {
	return sandboxID + "/" + session.Name + "/" + session.Alert.At.String()
}

// untold separa, por dono, os alertas que ainda se precisa contar. seen são os que não: já
// contados, velhos, de quem não ligou uma conta ou de uma sandbox que sumiu.
func (s *Service) untold(ctx context.Context, links []cp.ChatLink, live []cp.LiveSandbox) (seen map[string]bool, failed error, people map[string][]news) {
	seen, people = map[string]bool{}, map[string][]news{}
	for _, l := range live {
		var fresh []protocol.SessionInfo
		for _, session := range l.Sessions {
			if session.Alert == nil {
				continue
			}
			key := alertKey(l.ID, session)
			switch {
			case s.told[key] || s.Now().Sub(session.Alert.At) > alertLife:
				seen[key] = true
			case session.Attached > 0 && session.Alert.Kind != protocol.AlertDone: // a pessoa está vendo
			default:
				fresh = append(fresh, session)
			}
		}
		if len(fresh) == 0 {
			continue
		}
		sb, err := s.Store.GetSandbox(ctx, l.ID)
		if err != nil && !errors.Is(err, cp.ErrNotFound) {
			failed = errors.Join(failed, err)
			continue
		}
		if err == nil && slices.ContainsFunc(links, func(o cp.ChatLink) bool { return o.UserID == sb.OwnerID }) {
			people[sb.OwnerID] = append(people[sb.OwnerID], news{sb, fresh})
			continue
		}
		for _, session := range fresh {
			seen[alertKey(l.ID, session)] = true
		}
	}
	return seen, failed, people
}

// tellPerson conta à pessoa o que há de novo e devolve os alertas resolvidos. Uma sessão de
// cada sandbox por vez, a começar por outra a cada volta: a que tem muitas não esconde as outras.
func (s *Service) tellPerson(ctx context.Context, outlets map[string]outlet, links []cp.ChatLink, userID string, all []news) (done []string, err error) {
	user, err := s.Store.GetUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	if err := s.permit(ctx, user); err != nil {
		if errors.Is(err, cp.ErrForbidden) {
			err = nil
		}
		return nil, err
	}
	started, first, longest := time.Now(), s.round%len(all), 0
	for _, n := range all {
		longest = max(longest, len(n.sessions))
	}
	for i := range longest {
		for _, n := range slices.Concat(all[first:], all[:first]) {
			if i >= len(n.sessions) || !talksTo(user, n.sandbox) {
				continue
			}
			if time.Since(started) > tellFor {
				return done, nil
			}
			over, err := s.tell(ctx, outlets, links, user, n.sandbox, n.sessions[i])
			if err != nil {
				return done, err
			}
			if over {
				done = append(done, alertKey(n.sandbox.ID, n.sessions[i]))
			}
		}
	}
	return done, nil
}

// tell conta o alerta em cada conta ligada da pessoa. false se vale tentar de novo.
func (s *Service) tell(ctx context.Context, outlets map[string]outlet, links []cp.ChatLink, user cp.User, sb cp.Sandbox, session protocol.SessionInfo) (bool, error) {
	all := true
	for _, link := range links {
		o, on := outlets[link.Service]
		if link.UserID != user.ID || !on || !session.Alert.At.After(link.CreatedAt) {
			continue
		}
		if s.resting(link.Service, link.Channel) || !s.mayNotify(link, false) {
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
	release, err := s.hold(ctx, link.UserID, link.Service)
	if err != nil {
		return false, err
	}
	defer release()
	thread := cp.ChatThread{
		ID: ids.New("cht"), UserID: link.UserID, Service: link.Service, SandboxID: sb.ID, Session: session.Name, SessionCreatedAt: session.CreatedAt, Channel: link.Channel,
	}
	known, err := s.Store.ChatThreads(ctx, cp.ChatThreadFilter{UserID: link.UserID, Service: link.Service, SandboxID: sb.ID, Session: session.Name})
	if err != nil {
		return false, err
	}
	if i := slices.IndexFunc(known, func(k cp.ChatThread) bool { return k.SessionCreatedAt.Equal(session.CreatedAt) }); i >= 0 {
		thread = known[i]
	}
	if !unsaid(thread, session) {
		return true, nil
	}
	content, err := s.Platform.ChatContent(ctx, sb)
	if err != nil {
		return false, err
	}
	s.mayNotify(link, true)
	at, err := s.send(ctx, o.p, o.secrets, Address{thread.Channel, thread.Thread}, s.message(ctx, sb, session, content))
	if err != nil {
		return false, nil //nolint:nilerr // a falha está no canal, e o aviso espera o descanso
	}
	said(&thread, session, at)
	if err := s.Store.PutChatThread(ctx, thread); err != nil && !errors.Is(err, cp.ErrNotFound) {
		// Já saiu: tentar de novo repetiria o aviso a cada volta.
		s.Log.ErrorContext(ctx, "o fio do chat não foi guardado", "sandbox", sb.ID, "erro", err)
	}
	return true, nil
}

// unsaid diz se o alerta da sessão ainda precisa ir ao fio: um pedido do agente ou a resposta
// que a pessoa espera.
func unsaid(t cp.ChatThread, session protocol.SessionInfo) bool {
	if session.Alert == nil || t.Muted || t.ToldAt.Equal(session.Alert.At) {
		return false
	}
	if session.Alert.Kind == protocol.AlertDone {
		return t.Awaiting
	}
	return waits(session)
}

// said anota no fio que o alerta foi contado em at.
func said(t *cp.ChatThread, session protocol.SessionInfo, at Address) {
	t.Channel, t.Thread, t.ToldAt = at.Channel, at.Thread, session.Alert.At
	if session.Alert.Kind == protocol.AlertDone || session.Alert.Kind == protocol.AlertError {
		t.Awaiting = false
	}
}

// live são as sessões de agora, com as datas dos alertas como o banco as guarda: todo o
// pacote compara e grava as daqui.
func (s *Service) live(ctx context.Context) ([]cp.LiveSandbox, error) {
	list, err := s.Live.List(ctx)
	out := slices.Clone(list)
	for i, l := range out {
		out[i].Sessions = slices.Clone(l.Sessions)
		for j, session := range l.Sessions {
			if session.Alert != nil {
				alert := *session.Alert
				alert.At = cp.ChatTime(alert.At)
				out[i].Sessions[j].Alert = &alert
			}
		}
	}
	return out, err
}

// hold espera a vez na conversa da pessoa com o serviço. Quem recebe e quem avisa mexem nos
// mesmos fios: um de cada vez, nenhum toma por velha a resposta que o outro ia mandar. Só a
// réplica ativa faz as duas coisas.
func (s *Service) hold(ctx context.Context, userID, service string) (release func(), err error) {
	key := service + " " + userID
	s.mu.Lock()
	turn, ok := s.turns[key]
	if !ok {
		turn = make(chan struct{}, 1)
		s.turns[key] = turn
	}
	s.mu.Unlock()
	select {
	case turn <- struct{}{}:
		return func() { <-turn }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// mayNotify diz se cabe mais um aviso na conversa agora; take o conta.
func (s *Service) mayNotify(link cp.ChatLink, take bool) bool {
	key, now := conversation(link.Service, link.Channel), s.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	recent := slices.DeleteFunc(s.notices[key], func(at time.Time) bool { return now.Sub(at) >= rateWindow })
	if take {
		recent = append(recent, now)
	}
	if s.notices[key] = recent; len(recent) == 0 {
		delete(s.notices, key)
	}
	return len(recent) < maxNotices
}

func conversation(service, channel string) string { return service + " " + channel }

// resting diz se o serviço, ou a conversa, ainda descansa de uma falha.
func (s *Service) resting(service, channel string) bool {
	now := s.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	return now.Before(s.rest[service]) || now.Before(s.rest[conversation(service, channel)])
}

// restingIn são as conversas do serviço que descansam. Esquece os descansos que acabaram.
func (s *Service) restingIn(service string) []string {
	now := s.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	maps.DeleteFunc(s.rest, func(_ string, until time.Time) bool { return !now.Before(until) })
	var out []string
	for key := range s.rest {
		if channel, ok := strings.CutPrefix(key, conversation(service, "")); ok {
			out = append(out, channel)
		}
	}
	return out
}

// pause faz descansar o que falhou: a conversa, se o serviço pediu para mandar menos nela ou
// a recusou; o serviço inteiro, só se ele não respondeu.
func (s *Service) pause(service, channel string, err error) {
	key, wait := conversation(service, channel), restAfterRefusal
	if busy, ok := errors.AsType[*Busy](err); ok {
		wait = min(cmp.Or(busy.After, restAfterDown), maxRest)
	} else if errors.Is(err, ErrUnavailable) {
		key, wait = service, restAfterDown
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rest[key] = s.Now().Add(wait)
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
	if err != nil || !cp.ChatTime(r.At).Equal(session.Alert.At) {
		text, _ := outgoing(session.Alert.Text, maxQuote)
		return text, text != ""
	}
	text, cut := outgoing(r.Text, maxQuote)
	return text, cut || r.Truncated
}

// send manda a mensagem e anota no canal como foi.
func (s *Service) send(ctx context.Context, p Provider, secrets Secrets, to Address, m Message) (Address, error) {
	limited, cancel := context.WithTimeout(ctx, sendFor)
	defer cancel()
	at, err := p.Send(limited, secrets, to, m)
	noted := context.WithoutCancel(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return at, err // desistimos nós: não é falha do serviço
		}
		s.pause(p.ID(), to.Channel, err)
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
	// Cortado antes: a sandbox pode forjar um texto enorme, e procurar credenciais custa caro.
	text, long := shorten(text)
	// Os segredos depois dos invisíveis: um deles no meio de um segredo o esconderia da busca.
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
		if long {
			text += "…"
		}
		return text, long
	}
	return strings.TrimSpace(string([]rune(text)[:limit])) + "…", true
}

// shorten corta o texto que a sandbox não cortaria. A última palavra sai inteira: metade de uma
// credencial não seria reconhecida.
func shorten(text string) (string, bool) {
	if len(text) <= protocol.MaxReply {
		return text, false
	}
	text = text[:protocol.MaxReply]
	return text[:max(0, strings.LastIndexAny(text, " \n\t"))], true
}
