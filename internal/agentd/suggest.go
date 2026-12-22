package agentd

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"remote-agents/internal/protocol"
)

// Prompt é o que o adaptador do client sabe da linha onde se digita. Um client que a
// plataforma não sabe ler fica com o valor zero, e nada é digitado nele.
type Prompt struct {
	// Input é o que o agente faria com um texto agora (protocol.Input*).
	Input string
	// Since é quando ele parou.
	Since time.Time
	// Draft diz que pode haver algo da pessoa na linha.
	Draft bool
	// Typed é a última entrada dela.
	Typed time.Time
}

// Suggestion é um texto que o dono aceitou de outra pessoa.
type Suggestion struct {
	Session string
	// Born é quando a sessão nasceu: outra de mesmo nome não serve.
	Born time.Time
	Text string
	// LineEmpty é a palavra do dono de que a linha está vazia.
	LineEmpty bool
	// Prompt lê o estado de agora; quem o preenche é o adaptador do client.
	Prompt func() Prompt
}

// Recusas de Suggest.
var (
	ErrAgentBusy    = errors.New("o agente está trabalhando")
	ErrAgentWaiting = errors.New("o agente espera uma resposta")
	ErrAgentUnknown = errors.New("não dá para saber se o agente está pronto para receber texto")
	ErrDraft        = errors.New("a linha do terminal pode ter um texto")
)

// startWait é quanto se espera o agente começar depois do Enter. turnWait é quanto se
// espera a vez de digitar.
const (
	startWait = 3 * time.Second
	turnWait  = 4 * time.Second
)

// refusal diz por que não digitar agora, se há um porquê.
func (p Prompt) refusal(lineEmpty bool) error {
	switch {
	case p.Input == protocol.InputBusy:
		return ErrAgentBusy
	case p.Input == protocol.InputWaiting:
		return ErrAgentWaiting
	case p.Input != protocol.InputReady:
		return ErrAgentUnknown
	case p.Draft && !lineEmpty:
		return ErrDraft
	}
	return nil
}

// same diz se nada mudou: nem o agente, nem a linha.
func (p Prompt) same(o Prompt) bool {
	return p.Input == o.Input && p.Since.Equal(o.Since) && p.Typed.Equal(o.Typed)
}

// Suggest digita s.Text e tecla Enter, só com o agente parado à espera de uma
// instrução. Um erro garante que nada foi digitado; sem erro, a entrega
// (protocol.Delivery*) diz o que houve.
func (t *TmuxSessions) Suggest(ctx context.Context, s Suggestion) (string, error) {
	if s.Prompt == nil {
		return "", ErrAgentUnknown
	}
	turn, cancel := context.WithTimeout(ctx, turnWait)
	defer cancel()
	done, err := t.startTyping(turn, s.Session)
	if err != nil {
		return "", ErrAgentBusy // outro texto está sendo digitado
	}
	defer done()
	pane, err := t.paneOf(ctx, s.Session, s.Born)
	if err != nil {
		return "", err
	}
	before := s.Prompt()
	if err := before.refusal(s.LineEmpty); err != nil {
		return "", err
	}
	buffer := "sugestao-" + s.Session
	text := s.Text
	if rest, ok := strings.CutSuffix(text, ";"); ok {
		text = rest + `\;` // o tmux leria o último como fim do comando
	}
	if _, err := t.run(ctx, "set-buffer", "-b", buffer, "--", text); err != nil {
		return "", err
	}
	if now := s.Prompt(); !now.same(before) {
		_, _ = t.run(ctx, "delete-buffer", "-b", buffer)
		if err := now.refusal(s.LineEmpty); err != nil {
			return "", err
		}
		return "", ErrDraft
	}
	// Com -p, o client que pede colagem protegida sabe onde o texto começa e acaba.
	if _, err := t.run(ctx, "paste-buffer", "-p", "-d", "-b", buffer, "-t", pane); err != nil {
		return protocol.DeliveryUnknown, nil
	}
	select {
	case <-ctx.Done():
		return protocol.DeliveryUnsent, nil
	case <-time.After(enterDelay):
	}
	// Um pedido, uma tecla ou uma colagem nesse meio-tempo: o Enter responderia, ou
	// enviaria, outra coisa.
	if !s.Prompt().same(before) {
		return protocol.DeliveryUnsent, nil
	}
	if _, err := t.run(ctx, "send-keys", "-t", pane, "Enter"); err != nil {
		return protocol.DeliveryUnknown, nil
	}
	for start := time.Now(); time.Since(start) < startWait && ctx.Err() == nil; time.Sleep(50 * time.Millisecond) {
		if now := s.Prompt(); now.Input != before.Input || !now.Since.Equal(before.Since) {
			return protocol.DeliverySent, nil
		}
	}
	return protocol.DeliveryUnknown, nil
}

// paneOf acha o terminal da sessão nascida em born. Mirar nele, e não no nome, deixa
// de fora outra sessão que tome o nome no meio.
func (t *TmuxSessions) paneOf(ctx context.Context, name string, born time.Time) (string, error) {
	sessions, err := t.List(ctx)
	if err != nil {
		return "", err
	}
	i := slices.IndexFunc(sessions, func(o protocol.SessionInfo) bool { return o.Name == name && o.CreatedAt.Equal(born) })
	if i < 0 {
		return "", fmt.Errorf("%w: %s", ErrSessionNotFound, name)
	}
	if agentEnded(sessions[i].Preview) {
		return "", ErrAgentUnknown
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	ids := strings.Split(t.created[name], ",") // ver paneFormat
	if len(ids) != 3 {
		return "", fmt.Errorf("%w: %s", ErrSessionNotFound, name)
	}
	return ids[1], nil
}
