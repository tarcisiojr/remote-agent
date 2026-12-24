package controlplane

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"time"
	"unicode/utf8"
)

// Este arquivo tem o que se guarda da conversa pelos serviços de chat (ADR 0060). O pacote
// chat recebe e manda as mensagens; o texto delas nunca é guardado.

// ChatChannel é um serviço de chat ligado por quem administra. Os segredos ficam no cofre.
type ChatChannel struct {
	Service string
	Enabled bool
	// Account é o app, como o serviço o conhece: só ele pode mandar mensagens. Name o
	// mostra a quem administra.
	Account, Name string
	UpdatedAt     time.Time
	// ReceivedAt e SentAt são a última mensagem que chegou e a última que saiu; FailedAt e
	// Failure, a última falha.
	ReceivedAt, SentAt, FailedAt *time.Time
	Failure                      string
}

// ChatLink é a conta de chat que a pessoa provou ser dela. Só há uma por serviço.
type ChatLink struct {
	UserID, Service string
	// Account é a conta no serviço, e Name, como ele a mostra (pode faltar).
	Account, Name string
	// Channel é a conversa direta dela com o app.
	Channel   string
	CreatedAt time.Time
}

// ChatThread é o fio de uma sessão na conversa direta do dono dela.
type ChatThread struct {
	ID, UserID, Service string
	SandboxID, Session  string
	// SessionCreatedAt separa esta sessão de outra que tome o nome dela.
	SessionCreatedAt time.Time
	Channel, Thread  string
	// ToldAt é a data do último alerta contado no fio, como a sandbox a disse.
	ToldAt time.Time
	// Awaiting diz que a pessoa escreveu ao agente e espera a resposta dele aqui.
	Awaiting bool
	// Muted diz que ela não quer mais acompanhar a sessão.
	Muted bool
}

// ChatMessage é uma mensagem recebida, sem o texto: o bastante para não aceitá-la duas vezes
// e para avisar no fio se ela se perdeu.
type ChatMessage struct {
	Service, ID, Account, Channel, Thread string
	ReceivedAt                            time.Time
}

// ChatThreadFilter escolhe fios; campo vazio não filtra.
type ChatThreadFilter struct {
	UserID, Service, SandboxID, Session, Channel, Thread string
	Awaiting                                             bool
}

// ChatTime é a data como o banco a guarda. A sandbox data os alertas em nanossegundos: sem
// isto, a data lida de volta nunca seria a mesma, e o aviso se repetiria.
func ChatTime(t time.Time) time.Time { return t.UTC().Truncate(time.Microsecond) }

// ErrChatTaken recusa a conta de chat que já é de outra pessoa.
var ErrChatTaken = errors.New("esta conta de chat já está ligada a outra pessoa")

// ChatStore guarda os canais, as contas ligadas e os fios. Os fios somem com a conta ligada e
// com a sandbox.
type ChatStore interface {
	// ChatChannels traz os serviços configurados, por nome.
	ChatChannels(ctx context.Context) ([]ChatChannel, error)
	// PutChatChannel grava a configuração e mantém o que se sabe do funcionamento. Trocar de
	// Account apaga as contas ligadas: são de outro app.
	PutChatChannel(ctx context.Context, c ChatChannel) error
	DeleteChatChannel(ctx context.Context, service string) error
	// NoteChatChannel guarda quando chegou, saiu ou falhou (failure) a última mensagem.
	NoteChatChannel(ctx context.Context, service string, received, sent bool, failure string, at time.Time) error

	// PutChatCode troca o código da pessoa no serviço. Só o hash é guardado. ErrForbidden se a
	// conta está bloqueada ou com a senha por trocar.
	PutChatCode(ctx context.Context, userID, service, hash string, expires time.Time) error
	// TakeChatCode gasta o código e liga a conta a quem o gerou, no lugar da que ela tinha.
	// ErrNotFound se ele não existe ou venceu em l.CreatedAt; ErrChatTaken se a conta é de
	// outra pessoa, e o código fica gasto.
	TakeChatCode(ctx context.Context, hash string, l ChatLink) (ChatLink, error)
	// ChatLinks traz as contas da pessoa; vazio, as de todos.
	ChatLinks(ctx context.Context, userID string) ([]ChatLink, error)
	// ChatAccount acha a conta pelo que o serviço diz dela.
	ChatAccount(ctx context.Context, service, account string) (ChatLink, error)
	DeleteChatLink(ctx context.Context, userID, service string) error

	ChatThreads(ctx context.Context, f ChatThreadFilter) ([]ChatThread, error)
	// PutChatThread cria o fio da sessão ou troca o que muda nele. ErrNotFound se a conta
	// ligada ou a sandbox sumiu.
	PutChatThread(ctx context.Context, t ChatThread) error

	// TakeChatMessage reserva a mensagem e conta as da mesma conta desde since, com ela.
	// ErrConflict se já foi recebida.
	TakeChatMessage(ctx context.Context, m ChatMessage, since time.Time) (int, error)
	// EndChatMessage diz que a mensagem teve resposta.
	EndChatMessage(ctx context.Context, service, id string) error
	// LostChatMessages traz até limit mensagens do serviço sem resposta desde stuck, das mais
	// antigas, fora as das conversas em except. Elas continuam assim até EndChatMessage.
	LostChatMessages(ctx context.Context, service string, stuck time.Time, except []string, limit int) ([]ChatMessage, error)
	// ForgetChatMessages apaga as recebidas antes de old, com ou sem resposta, e diz quantas
	// ficaram sem.
	ForgetChatMessages(ctx context.Context, old time.Time) (int, error)
}

// ChatLine é a linha que o agente recebe de quem escreve pelo chat. O começo diz de onde ela
// veio e impede que o texto seja lido como comando do client, como "/" ou "!".
func ChatLine(service, text string) (string, error) {
	text, ok := VisibleLine(text)
	line := "Mensagem pelo " + service + ": " + text
	switch {
	case !ok:
		return "", fmt.Errorf("%w: o texto tem caracteres que não aparecem para quem lê, como os que juntam emojis; tire-os e envie de novo", ErrInvalidInput)
	case text == "":
		return "", fmt.Errorf("%w: a mensagem não tem texto; anexos não chegam ao agente por aqui", ErrInvalidInput)
	case utf8.RuneCountInString(text) > MaxSuggestionLength || len(line) > maxSuggestionBytes:
		return "", fmt.Errorf("%w: a mensagem pode ter até %d caracteres", ErrInvalidInput, MaxSuggestionLength)
	case LooksLikeSecret(text):
		return "", fmt.Errorf("%w: o texto parece ter uma credencial; apague-a do chat, troque-a e envie sem ela", ErrInvalidInput)
	}
	return line, nil
}

// ChatContent diz se o que se conversa nas sessões da sandbox pode sair para o chat: a
// organização permite, e cada time de onde ela veio pode recusar.
func (s *Service) ChatContent(ctx context.Context, sb Sandbox) (bool, error) {
	org, err := s.store.Organization(ctx)
	if err != nil {
		return false, err
	}
	var teams []Sharing
	for _, id := range sb.ShareTeams() {
		t, err := s.store.GetTeam(ctx, id)
		if errors.Is(err, ErrNotFound) {
			return false, nil // o time que decidiria não existe mais, ou são vários
		}
		if err != nil {
			return false, err
		}
		teams = append(teams, t.Policy.Sharing)
	}
	return EffectiveSharing(org.Policy.Sharing, teams...).ChatContent.Value, nil
}

// ChatTitle é como a sandbox aparece no chat. Sem content, só o nome que uma pessoa deu a
// ela: o que o agente escolhe conta do trabalho.
func ChatTitle(sb Sandbox, content bool) string {
	if content || sb.TitleByUser {
		return cmp.Or(sb.Title, sb.ID)
	}
	if sb.RepoURL == "" {
		return sb.ID
	}
	return RepoName(sb.RepoURL)
}

// ChatAlert diz o que um alerta pede da pessoa; vazio, ele não pede nada.
func ChatAlert(kind string) string { return alertNotice[kind] }

// ChatServiceOf acha o canal do serviço.
func ChatServiceOf(list []ChatChannel, service string) (ChatChannel, bool) {
	i := slices.IndexFunc(list, func(c ChatChannel) bool { return c.Service == service })
	if i < 0 {
		return ChatChannel{}, false
	}
	return list[i], true
}
