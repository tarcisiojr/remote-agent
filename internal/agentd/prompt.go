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
	switch {
	case file == "":
	case menuKeys.Match(data) && readHookState(file).menu(c.replied[name]):
		if menuAnswer.Match(data) {
			c.replied[name] = now
		}
	default:
		c.typed[name] = now
	}
}

// prompt é o estado da sessão para quem vai digitar nela.
func (c *ClaudeHooks) prompt(name string) Prompt {
	c.mu.Lock()
	defer c.mu.Unlock()
	file := c.files[name]
	if file == "" {
		return Prompt{}
	}
	s, typed := readHookState(file), c.typed[name]
	p := Prompt{Input: s.input(c.replied[name]), Draft: typed.After(s.Started), Typed: typed}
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
		c.typed[name] = time.Now()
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
	s.Prompt = func() Prompt { return c.prompt(s.Session) }
	delivery, err := c.SessionManager.Suggest(ctx, s)
	if err == nil && delivery != protocol.DeliverySent {
		c.leftover(s.Session)
	}
	return delivery, err
}
