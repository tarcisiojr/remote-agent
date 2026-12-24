package agentd

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"remote-agents/internal/protocol"
)

// ErrNoReply diz que não há resposta do agente a mostrar: ele trabalha, espera por um pedido
// ou é um client que não a informa.
var ErrNoReply = errors.New("a sessão não tem uma resposta do agente")

// Reply é a resposta com que o agente terminou o turno desta sessão.
func (c *ClaudeHooks) Reply(name string) (protocol.Reply, error) {
	c.mu.Lock()
	file := c.files[name]
	c.mu.Unlock()
	if file == "" {
		return protocol.Reply{}, ErrNoReply
	}
	state := readHookState(file)
	if state.Finished == nil || state.Reply == "" {
		return protocol.Reply{}, ErrNoReply
	}
	text := cutText(state.Reply, protocol.MaxReply) // o arquivo fica ao alcance do agente
	return protocol.Reply{Text: text, At: state.Finished.At, Truncated: state.ReplyCut || len(text) < len(state.Reply)}, nil
}

// WithReplies responde aos pedidos de protocol.ReplyPath e passa os outros adiante.
func (c *ClaudeHooks) WithReplies(next func(context.Context, string) (json.RawMessage, error)) func(context.Context, string) (json.RawMessage, error) {
	return func(ctx context.Context, path string) (json.RawMessage, error) {
		session, ok := protocol.ReplySession(path)
		if !ok {
			return next(ctx, path)
		}
		reply, err := c.Reply(session)
		if err != nil {
			return nil, err
		}
		return json.Marshal(reply)
	}
}

// cutText corta o texto em limit bytes, sem partir um caractere.
func cutText(s string, limit int) string {
	if len(s) > limit {
		s = s[:limit]
	}
	return strings.ToValidUTF8(s, "")
}
