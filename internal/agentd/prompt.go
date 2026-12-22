package agentd

import (
	"context"
	"regexp"
	"time"

	"remote-agents/internal/protocol"
)

// Este arquivo diz, pelos hooks do Claude Code, se o agente espera uma instrução e
// se pode haver algo da pessoa na linha do terminal.

// input é o que o agente faria com um texto digitado agora (protocol.Input*). replied
// é quando a pessoa respondeu ao menu que estava aberto.
func (s hookState) input(replied time.Time) string {
	switch {
	case s.menu(replied):
		return protocol.InputWaiting
	case len(s.Pending) > 0 || s.Working: // com o menu respondido, a ferramenta roda
		return protocol.InputBusy
	case s.Finished != nil && s.Finished.Kind != protocol.AlertError:
		return protocol.InputReady
	}
	// Recém-aberta, interrompida, ou parada por um erro, que pode abrir um menu.
	return ""
}

// idle diz se um Enter agora enviaria a linha: nada roda, nem há um menu. Depois de um
// erro, o client pode abrir um.
func (s hookState) idle() bool {
	return !s.Working && len(s.Pending) == 0 && (s.Finished == nil || s.Finished.Kind != protocol.AlertError)
}

// menu diz se há um pedido na tela ainda sem resposta.
func (s hookState) menu(replied time.Time) bool {
	for _, n := range s.Pending {
		if n.At.After(replied) {
			return true
		}
	}
	return false
}

// automatic são as respostas que o próprio terminal dá, sem a pessoa: foco, posição do
// cursor, identificação, modos, cores e tamanho.
var automatic = regexp.MustCompile(`^(?:\x1b\[(?:[IO]|[?>=][0-9;]*c|\??[0-9]+(?:;[0-9]+)+R|\??[0-9;]*n|\??[0-9;]+\$y|\?[0-9]+u|[468];[0-9]+;[0-9]+t)` +
	`|\x1b\][0-9]+;(?:[0-9]+;)?rgba?:[0-9a-fA-F/]+(?:\x07|\x1b\\)|\x1bP[>!01][^\x1b]*\x1b\\)+$`)

// Teclas de um menu: as que andam nele, e as que respondem.
var (
	menuKeys   = regexp.MustCompile(`^(?:\x1b[\[O][A-D]|\t)*(?:[0-9\r]|\x1b|\x1b\[Z)?$`)
	menuAnswer = regexp.MustCompile(`(?:[0-9\r]|\x1b|\x1b\[Z)$`)
)

// submitWait é em quanto tempo o client avisa que recebeu a instrução de um Enter.
const submitWait = 5 * time.Second

// lineState é o que se sabe da linha onde a pessoa digita.
type lineState struct {
	// typed é a última entrada dela, menos as que não mexem na linha.
	typed time.Time
	// enter diz que essa entrada foi só um Enter, com o agente parado; empty, que a
	// linha ficou vazia depois dela.
	enter, empty bool
}

// settle dá a linha por vazia se o client recebeu uma instrução logo depois do Enter.
// O aviso sozinho não basta: ele também vem de uma mensagem que entra na fila e de um
// despertar agendado, que não mexem no que está escrito.
func (l *lineState) settle(s hookState) {
	if after := s.Started.Sub(l.typed); l.enter && after > 0 && after < submitWait {
		l.enter, l.empty = false, true
	}
}

// draft diz se pode haver algo na linha. Na dúvida, pode.
func (l *lineState) draft() bool { return !l.typed.IsZero() && !l.empty }

// settled é a linha da sessão, conferida com o estado de agora. Pede c.mu.
func (c *ClaudeHooks) settled(name string, s hookState) *lineState {
	l := c.lines[name]
	if l == nil {
		l = &lineState{}
		c.lines[name] = l
	}
	l.settle(s)
	return l
}

// noteDraft anota a entrada da pessoa que pode ter deixado algo na linha. Na dúvida,
// anota: setas trazem instruções antigas de volta. Só ficam de fora as respostas do
// terminal e as teclas de um menu aberto.
func (c *ClaudeHooks) noteDraft(name string, data []byte) {
	if len(data) == 0 || automatic.Match(data) {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	file, now := c.files[name], time.Now()
	if file == "" {
		return
	}
	s := readHookState(file)
	if menuKeys.Match(data) && s.menu(c.replied[name]) {
		if menuAnswer.Match(data) {
			c.replied[name] = now
		}
		return
	}
	c.lines[name] = &lineState{typed: now, enter: string(data) == "\r" && s.idle()}
}

// prompt é o estado da sessão para quem vai digitar nela.
func (c *ClaudeHooks) prompt(name string) Prompt {
	c.mu.Lock()
	defer c.mu.Unlock()
	file := c.files[name]
	if file == "" {
		return Prompt{}
	}
	s := readHookState(file)
	l := c.settled(name, s)
	p := Prompt{Input: s.input(c.replied[name]), Draft: l.draft(), Typed: l.typed}
	if s.Finished != nil {
		p.Since = s.Finished.At
	}
	return p
}

// leftover anota que a plataforma deixou, ou pode ter deixado, um texto na linha.
func (c *ClaudeHooks) leftover(name string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.files[name] != "" {
		c.lines[name] = &lineState{typed: time.Now()}
	}
}

// sent anota que a linha foi enviada inteira, se a pessoa não digitou nada desde typed.
func (c *ClaudeHooks) sent(name string, typed time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if l := c.lines[name]; l != nil && l.typed.Equal(typed) {
		l.enter, l.empty = false, true
	}
}

// SendInput digita como sempre. Se falha no meio, pode ter ficado algo na linha.
func (c *ClaudeHooks) SendInput(ctx context.Context, name, text string) error {
	err := c.SessionManager.SendInput(ctx, name, text)
	if err != nil {
		c.leftover(name)
	}
	return err
}

// Suggest acrescenta ao pedido o que os hooks dizem da sessão.
func (c *ClaudeHooks) Suggest(ctx context.Context, s Suggestion) (string, error) {
	c.mu.Lock()
	known := c.files[s.Session] != ""
	c.mu.Unlock()
	if !known { // outro client: quem o lê, se há alguém, já pôs Prompt
		return c.SessionManager.Suggest(ctx, s)
	}
	typed := c.prompt(s.Session).Typed
	s.Prompt = func() Prompt { return c.prompt(s.Session) }
	delivery, err := c.SessionManager.Suggest(ctx, s)
	switch {
	case err != nil:
	case delivery == protocol.DeliverySent:
		c.sent(s.Session, typed)
	default:
		c.leftover(s.Session)
	}
	return delivery, err
}
