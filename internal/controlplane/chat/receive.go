package chat

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/protocol"
)

const (
	// Uma conta pode mandar perMinute mensagens a cada rateWindow.
	perMinute  = 10
	rateWindow = time.Minute
	// handleFor é o prazo para tratar uma mensagem depois de confirmada ao serviço. A que
	// ficou sem fim em lostAfter, que é maior, se perdeu com o processo.
	handleFor = 45 * time.Second
	lostAfter = 2 * time.Minute
	// keepMessages é por quanto tempo uma entrega repetida é reconhecida.
	keepMessages = 24 * time.Hour
	// maxListed é quantas sessões cabem na resposta de "sessões".
	maxListed = 10
)

// Receive trata um pedido do serviço e devolve o que responder a ele. O serviço espera poucos
// segundos: a mensagem é reservada aqui e tratada depois. cp.ErrNotFound se o canal está
// desligado; ErrSignature se o pedido não é do serviço.
func (s *Service) Receive(ctx context.Context, service string, header http.Header, body []byte) (any, error) {
	p, err := s.provider(service)
	if err != nil {
		return nil, err
	}
	c, _, err := s.channel(ctx, service)
	if err != nil {
		return nil, err
	}
	if !c.Enabled {
		return nil, cp.ErrNotFound
	}
	secrets, err := s.secrets(ctx, c)
	if err != nil {
		return nil, err
	}
	now := s.Now().UTC()
	event, err := p.Receive(ctx, Request{Secrets: secrets, App: App{ID: c.Account, Name: c.Name}, Endpoint: s.endpoint(service), Header: header, Body: body, Now: now})
	if err != nil || event.Message == nil {
		return event.Reply, err
	}
	m := *event.Message
	if !m.Direct && !m.Mention {
		return event.Reply, nil // conversa dos outros
	}
	count, err := s.Store.TakeChatMessage(ctx, cp.ChatMessage{
		Service: service, ID: m.ID, Account: m.Account, Channel: m.At.Channel, Thread: m.At.Thread, ReceivedAt: now,
	}, now.Add(-rateWindow))
	if errors.Is(err, cp.ErrConflict) {
		return event.Reply, nil // o serviço repetiu a entrega
	}
	if err != nil {
		return nil, err // sem o 200, ele tenta de novo
	}
	t := &talk{Service: s, p: p, channel: c, secrets: secrets, m: m}
	s.GoFrom(ctx, handleFor, func(ctx context.Context) {
		s.note(ctx, service, true, false, "")
		t.handle(ctx, count)
	})
	return event.Reply, nil
}

// talk é o tratamento de uma mensagem.
type talk struct {
	*Service
	p       Provider
	channel cp.ChatChannel
	secrets Secrets
	m       Incoming
}

// handle responde à mensagem e a dá por encerrada. A que não teve resposta fica aberta, e
// sweep avisa a pessoa de que ela pode não ter chegado.
func (t *talk) handle(ctx context.Context, count int) {
	if count <= perMinute+1 {
		answer := Message{Text: "Mensagens demais em um minuto. Esta não chegou ao agente; espere um pouco e mande de novo."}
		if count <= perMinute {
			var err error
			if answer, err = t.answer(ctx); err != nil {
				t.Log.ErrorContext(ctx, "a mensagem do chat não foi tratada", "canal", t.p.ID(), "erro", err)
				answer = Message{Text: "Algo falhou aqui, e a mensagem não chegou ao agente. Mande de novo daqui a pouco."}
			}
		}
		// Com o prazo dela: quem gastou o seu esperando precisa saber que não chegou.
		if _, err := t.send(context.WithoutCancel(ctx), t.p, t.secrets, t.m.At, answer); err != nil {
			return
		}
	}
	if err := t.Store.EndChatMessage(ctx, t.p.ID(), t.m.ID); err != nil {
		t.Log.WarnContext(ctx, "a mensagem do chat não foi encerrada", "canal", t.p.ID(), "erro", err)
	}
}

// answer decide o que fazer com a mensagem. Um erro garante que nada chegou ao agente.
func (t *talk) answer(ctx context.Context) (Message, error) {
	if !t.m.Direct {
		return Message{Text: "Só converso em mensagem direta: aqui outras pessoas leriam a sessão."}, nil
	}
	link, err := t.Store.ChatAccount(ctx, t.p.ID(), t.m.Account)
	if errors.Is(err, cp.ErrNotFound) {
		if code, ok := parseCode(t.m.Text); ok {
			return t.link(ctx, code)
		}
		return Message{
			Text:  "Esta conta ainda não está ligada à plataforma. Em Configurações, Avisos, gere um código e mande-o aqui.",
			Links: []Link{{t.PublicURL, "Abrir a plataforma"}},
		}, nil
	}
	if err != nil {
		return Message{}, err
	}
	release, err := t.hold(ctx, link.UserID, t.p.ID())
	if err != nil {
		return Message{}, err
	}
	defer release()
	user, no, err := t.who(ctx, link)
	if err != nil || no != nil {
		return deref(no), err
	}
	threads, err := t.Store.ChatThreads(ctx, cp.ChatThreadFilter{UserID: user.ID, Service: t.p.ID(), Channel: t.m.At.Channel, Thread: t.m.At.Thread})
	if err != nil {
		return Message{}, err
	}
	if len(threads) == 1 && t.m.At.Thread != "" {
		return t.toSession(ctx, user, link, threads[0])
	}
	if code, ok := parseCode(t.m.Text); ok {
		return t.link(ctx, code)
	}
	if command(t.m.Text) == listCommand {
		return t.waiting(ctx, user)
	}
	return Message{Text: "Quando um agente seu precisar de você, abro um fio aqui; responda no fio, e a resposta vai para aquela sessão.\n" +
		"Fora de um fio, escreva “sessões” para ver as que esperam por você.\n" +
		"No fio, escreva “silenciar” para parar de acompanhar a sessão."}, nil
}

// who é a pessoa da conta ligada, se ela ainda pode conversar; senão, o que dizer a ela.
func (t *talk) who(ctx context.Context, link cp.ChatLink) (cp.User, *Message, error) {
	now, err := t.Store.ChatAccount(ctx, t.p.ID(), t.m.Account)
	if errors.Is(err, cp.ErrNotFound) || err == nil && now.UserID != link.UserID {
		return cp.User{}, &Message{Text: "Esta conta deixou de estar ligada à plataforma. A mensagem não chegou."}, nil
	}
	if err != nil {
		return cp.User{}, nil, err
	}
	user, err := t.Store.GetUser(ctx, link.UserID)
	if err != nil {
		return cp.User{}, nil, err
	}
	err = t.permit(ctx, user)
	text := "A sua conta na plataforma não pode usar agentes agora. A mensagem não chegou."
	switch {
	case err == nil:
		return user, nil, nil
	case errors.Is(err, errStale):
		text = "Faz tempo demais que você não entra na plataforma. A mensagem não chegou; saia e entre de novo nela para continuar por aqui."
	case !errors.Is(err, cp.ErrForbidden):
		return cp.User{}, nil, err
	}
	return cp.User{}, &Message{Text: text, Links: []Link{{t.PublicURL, "Abrir a plataforma"}}}, nil
}

func deref(m *Message) Message {
	if m == nil {
		return Message{}
	}
	return *m
}

// errStale recusa quem entra por um provedor de login e não entra há tempo demais: ela pode
// ter saído dele, e a plataforma não fica sabendo.
var errStale = fmt.Errorf("%w: falta um login recente", cp.ErrForbidden)

// permit confere se a pessoa pode, agora, conversar com os agentes dela. É o que se exige de
// um token de API, que também age sem o login.
func (s *Service) permit(ctx context.Context, user cp.User) error {
	if err := cp.CheckOperator(user); err != nil {
		return err
	}
	if user.MustChangePassword {
		return fmt.Errorf("%w: a senha precisa ser trocada", cp.ErrForbidden)
	}
	policy, err := s.Store.APITokenPolicy(ctx)
	if err != nil {
		return err
	}
	if policy.Stale(user, s.Now()) {
		return errStale
	}
	if user.SecondFactor {
		return nil
	}
	org, err := s.Store.Organization(ctx)
	if err != nil {
		return err
	}
	if cp.EffectiveLogin(org.Policy.Login).Demands(user) {
		return fmt.Errorf("%w: falta ligar o segundo fator que a organização exige", cp.ErrForbidden)
	}
	return nil
}

func (t *talk) link(ctx context.Context, code string) (Message, error) {
	link, err := t.Store.TakeChatCode(ctx, hashCode(code), cp.ChatLink{
		Service: t.p.ID(), Account: t.m.Account, Name: oneLine(t.m.Name, maxName), Channel: t.m.At.Channel, CreatedAt: t.Now().UTC().Truncate(time.Microsecond),
	})
	switch {
	case errors.Is(err, cp.ErrNotFound):
		return Message{Text: "O código não vale: ele dura 10 minutos e serve uma vez. Gere outro em Configurações, Avisos."}, nil
	case errors.Is(err, cp.ErrChatTaken):
		return Message{Text: "Esta conta já está ligada a outra pessoa. Ela precisa desfazer a ligação antes."}, nil
	case err != nil:
		return Message{}, err
	}
	user, err := t.Store.GetUser(ctx, link.UserID)
	if err != nil {
		return Message{}, err
	}
	id := accountID(t.m.Account)
	t.Platform.Audit(ctx, user, "chat.link", t.p.ID(), "conta "+id)
	t.Platform.Notify(user.ID, "Uma conta do "+t.p.Name()+" ("+id+") foi ligada à sua conta na plataforma, e pode conversar com os seus agentes. Se não foi você, desfaça em Configurações, Avisos, e troque a senha.")
	// O nome mostra a quem foi enganado, e mandou o código de outra pessoa, o que ele fez.
	return Message{
		Title: "Conta ligada",
		Text:  "Esta conversa agora é de " + oneLine(user.Name, maxName) + " (" + oneLine(user.Email, maxName) + ") na plataforma. Se não é você, desfaça em Configurações, Avisos.\nQuando um agente seu precisar de você, abro um fio aqui.",
	}, nil
}

type commandKind int

const (
	noCommand commandKind = iota
	listCommand
	muteCommand
)

// command reconhece um comando. O texto precisa ser só ele: uma frase vai para o agente.
func command(text string) commandKind {
	switch strings.ToLower(strings.Trim(strings.TrimSpace(text), "/.!")) {
	case "sessões", "sessoes":
		return listCommand
	case "silenciar", "parar de acompanhar":
		return muteCommand
	}
	return noCommand
}

// waiting lista as sessões da pessoa que esperam por ela.
func (t *talk) waiting(ctx context.Context, user cp.User) (Message, error) {
	live, err := t.live(ctx)
	if err != nil {
		return Message{}, err
	}
	out := Message{Title: "Esperam por você"}
	more := 0
	for _, l := range live {
		if !slices.ContainsFunc(l.Sessions, waits) {
			continue
		}
		sb, err := t.Store.GetSandbox(ctx, l.ID)
		if errors.Is(err, cp.ErrNotFound) || err == nil && !talksTo(user, sb) {
			continue
		}
		if err != nil {
			return Message{}, err
		}
		content, err := t.Platform.ChatContent(ctx, sb)
		if err != nil {
			return Message{}, err
		}
		for _, session := range l.Sessions {
			if !waits(session) {
				continue
			}
			if len(out.Links) == maxListed {
				more++
				continue
			}
			out.Links = append(out.Links, Link{t.Platform.SessionURL(sb.ID, session.Name), title(sb, session, content) + ": " + cp.ChatAlert(session.Alert.Kind)})
		}
	}
	if len(out.Links) == 0 {
		return Message{Text: "Nenhuma sessão sua espera por você."}, nil
	}
	if more > 0 {
		out.Text = fmt.Sprintf("As primeiras %d; há mais %d na plataforma.", maxListed, more)
	}
	return out, nil
}

func waits(s protocol.SessionInfo) bool { return s.Alert != nil && cp.ChatAlert(s.Alert.Kind) != "" }

// talksTo diz se a pessoa pode conversar com os agentes da sandbox pelo chat: só com os dela.
func talksTo(user cp.User, sb cp.Sandbox) bool {
	return sb.OwnerID == user.ID && !sb.Locked() && cp.Can(user, cp.OpenSandbox, sb.Resource())
}

// toSession leva a mensagem de um fio ao agente da sessão dele. Só com a vez de hold: o fio
// não muda por baixo.
func (t *talk) toSession(ctx context.Context, user cp.User, link cp.ChatLink, thread cp.ChatThread) (Message, error) {
	if command(t.m.Text) == muteCommand {
		thread.Muted, thread.Awaiting = true, false
		if err := t.Store.PutChatThread(ctx, thread); err != nil {
			return Message{}, err
		}
		t.Platform.Audit(ctx, user, "chat.mute", thread.SandboxID, t.where(thread))
		return Message{Text: "Não aviso mais desta sessão. Escreva neste fio para voltar a acompanhar."}, nil
	}
	sb, err := t.Store.GetSandbox(ctx, thread.SandboxID)
	if err != nil {
		return Message{}, err
	}
	open := []Link{{t.Platform.SessionURL(sb.ID, thread.Session), "Abrir a sessão"}}
	no := func(why string) (Message, error) {
		return Message{Text: why + " A mensagem não chegou.", Links: open}, nil
	}
	if !talksTo(user, sb) {
		return Message{Text: "Esta sessão não é mais sua. A mensagem não chegou."}, nil
	}
	content, err := t.Platform.ChatContent(ctx, sb)
	if err != nil {
		return Message{}, err
	}
	if !content {
		return no("As regras da organização ou do time não deixam conversar com esta sessão pelo chat; aqui vai só o aviso.")
	}
	if sb.State != cp.StateRunning {
		return no("A sandbox não está ligada; retome-a na plataforma.")
	}
	if t.m.Files {
		return no("Anexos não chegam ao agente por aqui; mande só o texto, ou anexe na sessão.")
	}
	line, err := cp.ChatLine(t.p.Name(), t.m.Text)
	if err != nil {
		return Message{Text: "A mensagem não chegou ao agente: " + strings.TrimPrefix(err.Error(), cp.ErrInvalidInput.Error()+": ") + "."}, nil
	}
	session, ok, err := t.session(ctx, thread)
	if err != nil {
		return Message{}, err
	}
	if !ok {
		return no(notTyped[protocol.ErrCodeSessionNotFound])
	}
	if code := refusal(session.Input); code != "" {
		return no(notTyped[code])
	}
	// O que o agente disse e ainda não veio para cá sairia de vista com a mensagem nova.
	missed := ""
	if unsaid(thread, session) && (session.Alert.Kind == protocol.AlertDone || session.Attached == 0) {
		if t.sayFirst(ctx, sb, session, &thread) {
			// Levou um tempo, e o acesso pode ter acabado nele.
			if _, no, err := t.who(ctx, link); err != nil || no != nil {
				return deref(no), err
			}
		} else {
			missed = " O que o agente disse antes dela não pôde vir para cá; leia na sessão."
		}
	}
	// Antes de digitar: a resposta pode vir logo. O alerta que já está na tela é do turno
	// anterior, e não é a resposta a esta mensagem.
	asked := thread
	asked.Awaiting, asked.Muted = true, false
	if session.Alert != nil {
		asked.ToldAt = session.Alert.At
	}
	if err := t.Store.PutChatThread(ctx, asked); err != nil {
		return Message{}, err
	}
	delivery, err := t.Typist.SuggestInput(ctx, sb.ID, thread.Session, thread.SessionCreatedAt, line, false)
	if refused, is := errors.AsType[*cp.NotTypedError](err); is {
		if err := t.Store.PutChatThread(ctx, thread); err != nil {
			t.Log.WarnContext(ctx, "o fio do chat não voltou ao que era", "erro", err)
		}
		why, known := notTyped[refused.Code]
		if !known {
			why = notTyped[protocol.ErrCodeAgentUnknown]
		}
		return no(why)
	}
	if err != nil { // pode trazer o que a sandbox disse: só o tipo vai para o registro
		t.Log.WarnContext(ctx, "não se sabe se a mensagem do chat chegou", "sandbox", sb.ID, "erro", fmt.Sprintf("%T", err))
		delivery = cp.DeliveryUnknown
	}
	switch delivery {
	case cp.DeliverySent:
		t.Platform.Audit(ctx, user, "chat.message", sb.ID, t.where(thread))
		if missed != "" {
			return Message{Text: "Entregue. A resposta do agente chega neste fio." + missed, Links: open}, nil
		}
		return Message{Text: "Entregue. A resposta do agente chega neste fio."}, nil
	case cp.DeliveryUnsent:
		t.Platform.Audit(ctx, user, "chat.message", sb.ID, t.where(thread)+", sem o Enter")
		return Message{Text: "A mensagem está na linha do terminal, mas não foi enviada: algo mudou na sessão nesse instante. Confira lá." + missed, Links: open}, nil
	}
	t.Platform.Audit(ctx, user, "chat.message", sb.ID, t.where(thread)+", entrega incerta")
	return Message{Text: "Não sei se a mensagem chegou ao agente. Confira na sessão antes de mandar de novo." + missed, Links: open}, nil
}

// sayFirst manda o que o agente disse antes da mensagem que vai entrar, e anota no fio.
func (t *talk) sayFirst(ctx context.Context, sb cp.Sandbox, session protocol.SessionInfo, thread *cp.ChatThread) bool {
	if t.resting(t.p.ID(), thread.Channel) {
		return false
	}
	at, err := t.send(ctx, t.p, t.secrets, Address{thread.Channel, thread.Thread}, t.message(ctx, sb, session, true))
	if err != nil {
		return false
	}
	said(thread, session, at)
	if err := t.Store.PutChatThread(ctx, *thread); err != nil {
		t.Log.ErrorContext(ctx, "o fio do chat não foi guardado", "sandbox", sb.ID, "erro", err)
	}
	return true
}

// where é a sessão e o canal, para a auditoria.
func (t *talk) where(thread cp.ChatThread) string {
	return "sessão " + thread.Session + ", pelo " + t.p.Name()
}

// session acha a sessão do fio entre as abertas.
func (s *Service) session(ctx context.Context, thread cp.ChatThread) (protocol.SessionInfo, bool, error) {
	live, err := s.live(ctx)
	if err != nil {
		return protocol.SessionInfo{}, false, err
	}
	for _, l := range live {
		if l.ID != thread.SandboxID {
			continue
		}
		for _, session := range l.Sessions {
			if session.Name == thread.Session && session.CreatedAt.Equal(thread.SessionCreatedAt) {
				return session, true, nil
			}
		}
	}
	return protocol.SessionInfo{}, false, nil
}

// refusal é por que nada pode ser digitado agora. Quem digita confere de novo, na sandbox.
func refusal(input string) string {
	switch input {
	case protocol.InputReady:
		return ""
	case protocol.InputBusy:
		return protocol.ErrCodeAgentBusy
	case protocol.InputWaiting:
		return protocol.ErrCodeAgentWaiting
	}
	return protocol.ErrCodeAgentUnknown
}

// notTyped explica cada recusa de cp.NotTypedError.
var notTyped = map[string]string{
	protocol.ErrCodeAgentBusy:       "O agente está trabalhando; mande de novo quando ele terminar.",
	protocol.ErrCodeAgentWaiting:    "O agente espera a resposta a um pedido dele, que só pode ser dada na sessão.",
	protocol.ErrCodeAgentUnknown:    "Não dá para saber se o agente espera uma instrução, e por isso nada é digitado: o programa dele pode não informar isso.",
	protocol.ErrCodeDraft:           "Há um texto por enviar na linha do terminal, e o seu se juntaria a ele.",
	protocol.ErrCodeSessionNotFound: "Esta sessão não está mais aberta.",
}
