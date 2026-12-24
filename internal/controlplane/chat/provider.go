// Package chat leva a conversa com uma sessão para os serviços de chat (ADR 0060): avisa a
// pessoa de que o agente precisa dela, entrega a ele o que ela responde e devolve ao fio o
// que ele disse. O que é de cada serviço fica num Provider; este pacote decide quem pode
// falar com que sessão e o que pode sair.
package chat

import (
	"context"
	"errors"
	"net/http"
	"time"
)

// Provider é um serviço de chat. Ele confere e traduz; não decide nada sobre pessoas e
// sessões. Os endereços com que fala são dele, nunca os de um pedido.
type Provider interface {
	// ID identifica o serviço na API e no banco; Name é como a pessoa o conhece.
	ID() string
	Name() string
	// SecretNames são os segredos que quem administra precisa informar.
	SecretNames() []string
	// Probe confere os segredos no serviço e diz de que app eles são.
	Probe(ctx context.Context, secrets Secrets) (App, error)
	// Receive confere que o pedido é do serviço, para este endereço, e recente, e só então o
	// lê. ErrSignature se não for. O que prende o pedido ao app muda com o serviço.
	Receive(ctx context.Context, req Request) (Event, error)
	// Send manda a mensagem e devolve onde ela ficou. Sem to.Thread, ela começa um fio.
	Send(ctx context.Context, secrets Secrets, to Address, m Message) (Address, error)
}

// Secrets são os segredos do canal, pelo nome.
type Secrets map[string]string

// App é o app do canal, como o serviço o conhece.
type App struct {
	// ID muda se quem administra trocar de app: as contas ligadas não valem no outro.
	ID, Name string
}

// Request é um pedido recebido do serviço.
type Request struct {
	Secrets Secrets
	App     App
	// Endpoint é o endereço público em que ele chegou.
	Endpoint string
	Header   http.Header
	Body     []byte
	Now      time.Time
}

// Event é o que o serviço contou. Sem Message, não há nada a fazer além de responder.
type Event struct {
	// Reply é o que responder no próprio pedido, em JSON; nil responde vazio.
	Reply   any
	Message *Incoming
}

// Incoming é uma mensagem de uma pessoa. O texto é dado de fora.
type Incoming struct {
	// ID é o mesmo quando o serviço repete a entrega.
	ID string
	// Account é a conta de quem escreveu, e Name, como o serviço a mostra.
	Account, Name string
	At            Address
	// Direct diz que só a pessoa e o app veem a conversa.
	Direct bool
	// Mention diz que, numa conversa com mais gente, alguém chamou o app. Sem isso, a
	// mensagem não é para ele.
	Mention bool
	Text    string
	// Files diz que ela traz anexos, que não são lidos.
	Files bool
}

// Address é onde uma mensagem fica: a conversa e o fio.
type Address struct{ Channel, Thread string }

// Message é o que a plataforma manda. O Provider escreve cada parte como texto: nada nelas
// vira menção, link ou formatação do serviço, a não ser o próprio Link.
type Message struct {
	// Title vem em destaque, antes de Text.
	Title, Text string
	// Quote é o que o agente disse.
	Quote string
	// Links vão no fim, um por linha.
	Links []Link
}

// Link é um endereço da plataforma.
type Link struct{ URL, Label string }

var (
	// ErrSignature recusa o pedido que o serviço não assinou, ou que é antigo demais.
	ErrSignature = errors.New("a assinatura do pedido não confere")
	// ErrUnavailable diz que o serviço não respondeu, ou pediu para esperar: vale tentar de
	// novo. Ver também Busy. Os outros erros de Send são recusas.
	ErrUnavailable = errors.New("o serviço de chat não respondeu")
)

// Busy é o serviço pedindo para mandar menos nesta conversa. As outras seguem.
type Busy struct {
	// After é quanto ele pediu para esperar; 0, ele não disse.
	After time.Duration
}

func (*Busy) Error() string { return "o serviço de chat pediu para esperar: mensagens demais" }

// Unwrap deixa quem não distingue tratá-lo como uma falha passageira.
func (*Busy) Unwrap() error { return ErrUnavailable }

// Refused é a recusa do serviço, com um motivo que pode ser mostrado: nunca traz segredo.
type Refused struct{ Reason string }

func (r *Refused) Error() string { return "o serviço de chat recusou: " + r.Reason }
