package controlplane

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Este arquivo diz o que é uma sugestão numa sessão compartilhada e que texto ela
// aceita. O pacote sharing as recebe e as entrega.

// SuggestionState é a resposta a uma sugestão.
type SuggestionState string

// Estados. Só SuggestionPending muda; uma aceita que não foi digitada volta a ele.
const (
	SuggestionPending   SuggestionState = "pending"
	SuggestionAccepted  SuggestionState = "accepted"
	SuggestionRefused   SuggestionState = "refused"
	SuggestionExpired   SuggestionState = "expired"
	SuggestionWithdrawn SuggestionState = "withdrawn"
)

// SuggestionDelivery é o que houve com a sugestão aceita; vazia nas outras.
type SuggestionDelivery string

// Entregas.
const (
	DeliverySending SuggestionDelivery = "sending"
	// DeliverySent chegou, e o agente começou a trabalhar.
	DeliverySent SuggestionDelivery = "sent"
	// DeliveryUnsent está na linha do terminal, sem o Enter.
	DeliveryUnsent SuggestionDelivery = "unsent"
	// DeliveryUnknown não se sabe se chegou. Nunca é repetida.
	DeliveryUnknown SuggestionDelivery = "unknown"
	// DeliveryCopied é a que o dono levou para colar ele mesmo.
	DeliveryCopied SuggestionDelivery = "copied"
)

// Suggestion é o texto que alguém convidado quer mandar ao agente do dono.
type Suggestion struct {
	ID      string
	ShareID string
	// SessionCreatedAt é a sessão em que ela foi escrita; ver SessionShare.
	SessionCreatedAt time.Time
	// Text é a linha inteira, com o nome de quem sugeriu: o que o dono vê é o que o
	// agente recebe. Digest é o SHA-256 dela.
	Text       string
	Digest     string
	State      SuggestionState
	Delivery   SuggestionDelivery
	CreatedAt  time.Time
	ExpiresAt  time.Time
	AnsweredAt *time.Time
}

// SuggestionStatus é onde uma sugestão está.
type SuggestionStatus struct {
	State    SuggestionState
	Delivery SuggestionDelivery
}

// Status é onde a sugestão está.
func (s Suggestion) Status() SuggestionStatus { return SuggestionStatus{s.State, s.Delivery} }

// SuggestionLimits é quanto se pode sugerir. PerHour conta também as retiradas, em
// todas as sessões.
type SuggestionLimits struct{ PendingPerShare, PendingPerSession, PerHour int }

// Recusas de PutSuggestion.
var (
	ErrTooManySuggestions = errors.New("sugestões demais")
	ErrSuggestionRepeated = errors.New("a mesma sugestão já espera resposta")
)

// SuggestionFilter escolhe sugestões; campo vazio não filtra.
type SuggestionFilter struct{ ID, ShareID, SandboxID, Session string }

// SuggestionStore guarda as sugestões. O fim do convite apaga as dele.
type SuggestionStore interface {
	// PutSuggestion grava uma sugestão nova. ErrNotFound se o convite não existe, não
	// deixa sugerir ou é de outra sessão; ErrTooManySuggestions acima de limits;
	// ErrSuggestionRepeated se a mesma já espera.
	PutSuggestion(ctx context.Context, s Suggestion, limits SuggestionLimits) error
	// Suggestions traz as sugestões, da mais antiga para a mais nova.
	Suggestions(ctx context.Context, f SuggestionFilter) ([]Suggestion, error)
	// PendingSuggestions conta as que esperam resposta em now, por sandbox e sessão.
	PendingSuggestions(ctx context.Context, sandboxIDs []string, now time.Time) (map[[2]string]int, error)
	// MoveSuggestion leva a sugestão de um estado a outro, e só um pedido consegue:
	// ErrConflict se ela já não está em from, se digest (opcional) não é o dela ou se
	// saiu de pending depois do prazo. Voltar a pending apaga a data da resposta.
	MoveSuggestion(ctx context.Context, id, digest string, from, to SuggestionStatus, now time.Time) (Suggestion, error)
	// SweepSuggestions vence as que passaram do prazo, dá por desconhecida a entrega
	// que não terminou desde stuck e apaga as respondidas antes de old.
	SweepSuggestions(ctx context.Context, now, stuck, old time.Time) error
}

// Tamanhos de uma sugestão: o texto, em caracteres, a linha inteira, em bytes, e o
// nome de quem o escreveu.
const (
	MaxSuggestionLength = 2000
	maxSuggestionBytes  = 8 << 10
	maxVisibleName      = 60
)

// invisible são os caracteres que HiddenRune deixa passar e ainda assim não se
// veem, ou que cada programa mostra de um jeito.
func invisible(r rune) bool {
	switch r {
	case '\u034f', '\u115f', '\u1160', '\u17b4', '\u17b5', '\u2028', '\u2029', '\u2800', '\u3164', '\uffa0', '\U00016fe4', '\U0001d159', utf8.RuneError:
		return true
	}
	return unicode.In(r, unicode.Variation_Selector, unicode.Co, unicode.Cn)
}

// colored é o que pede a versão colorida do emoji antes dele.
const colored = '\ufe0f'

// takesColor diz se r é um símbolo que pode ter a versão colorida. Depois de outro
// caractere, ou repetido, colored não aparece.
func takesColor(r rune) bool {
	return strings.ContainsRune("©®‼⁉ℹ〰", r) || r >= '\u2000' && !invisible(r) && unicode.In(r, unicode.So, unicode.Sm)
}

// hasHidden diz se a linha tem algo que quem lê não veria.
func hasHidden(line string) bool {
	var last rune
	for _, r := range line {
		if (HiddenRune(r) || invisible(r)) && (r != colored || !takesColor(last)) {
			return true
		}
		last = r
	}
	return false
}

// VisibleLine é o texto numa linha só, com cada espaço em branco valendo um espaço.
// false se ele tem algo que quem lê não veria.
func VisibleLine(text string) (string, bool) {
	blank := func(r rune) bool { return r == '\n' || r == '\r' || r == '\t' || unicode.Is(unicode.Zs, r) }
	line := strings.Join(strings.FieldsFunc(text, blank), " ")
	return line, utf8.ValidString(text) && !hasHidden(line)
}

// visibleName é o nome de uma pessoa sem nada que não se veja, para um texto que vai
// ao agente.
func visibleName(name string) string {
	name = strings.Map(func(r rune) rune {
		if r != '\r' && (HiddenRune(r) || invisible(r)) {
			return -1
		}
		return r
	}, name)
	name, _ = VisibleLine(name)
	if r := []rune(name); len(r) > maxVisibleName {
		name = strings.TrimSpace(string(r[:maxVisibleName]))
	}
	if name == "" {
		return "colega"
	}
	return name
}

// SuggestionLine é o que vai ao agente. O nome no começo diz de quem é o texto, e
// impede que ele comece com um sinal de comando do client, como "/" ou "!".
func SuggestionLine(name, text string) (line, digest string, err error) {
	text, ok := VisibleLine(text)
	line = "Sugestão de " + visibleName(name) + ": " + text
	switch {
	case !ok:
		return "", "", fmt.Errorf("%w: o texto tem caracteres que não aparecem para quem lê, como os que juntam emojis; tire-os e envie de novo", ErrInvalidInput)
	case text == "":
		return "", "", fmt.Errorf("%w: escreva a sugestão", ErrInvalidInput)
	case utf8.RuneCountInString(text) > MaxSuggestionLength || len(line) > maxSuggestionBytes:
		return "", "", fmt.Errorf("%w: a sugestão pode ter até %d caracteres", ErrInvalidInput, MaxSuggestionLength)
	case LooksLikeSecret(text):
		return "", "", fmt.Errorf("%w: o texto parece ter uma credencial; tire-a e envie de novo", ErrInvalidInput)
	}
	sum := sha256.Sum256([]byte(line))
	return line, hex.EncodeToString(sum[:]), nil
}

// Typist digita sugestões nas sessões (implementado pelo cliente do Relay).
type Typist interface {
	// SuggestInput entrega text ao agente, se ele estiver parado à espera de uma
	// instrução na sessão nascida em born. lineEmpty é a palavra do dono de que a
	// linha do terminal está vazia. *NotTypedError garante que nada foi digitado; com
	// qualquer outro erro, não se sabe.
	SuggestInput(ctx context.Context, sandboxID, session string, born time.Time, text string, lineEmpty bool) (SuggestionDelivery, error)
}

// NotTypedError é a recusa de quem digitaria, antes de tocar no terminal. Code é um
// dos códigos de protocol.
type NotTypedError struct{ Code string }

func (e *NotTypedError) Error() string { return "nada foi digitado: " + e.Code }
