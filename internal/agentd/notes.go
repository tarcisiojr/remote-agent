package agentd

import (
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	"remote-agents/internal/protocol"
)

// SessionNotes guarda o que o agente pediu à pessoa pelo Platform MCP (uma
// pergunta, uma variável) e o mostra como alerta da sessão. Vale para qualquer
// agente; quando os hooks do Claude Code já trazem um alerta, o deles vale.
type SessionNotes struct {
	SessionManager

	mu    sync.Mutex
	notes map[string]*sessionNote
}

type sessionNote struct {
	alert *protocol.SessionAlert
	wants []string
}

// Note anota na sessão a pergunta (text) e a variável que ela espera (want).
func (n *SessionNotes) Note(session, text, want string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.notes == nil {
		n.notes = map[string]*sessionNote{}
	}
	note := n.notes[session]
	if note == nil {
		note = &sessionNote{}
		n.notes[session] = note
	}
	if text != "" {
		note.alert = &protocol.SessionAlert{Kind: protocol.AlertQuestion, Text: cleanTitle(strings.Join(strings.Fields(text), " ")), At: time.Now()}
	}
	if want != "" && !slices.Contains(note.wants, want) {
		note.wants = append(note.wants, want)
	}
}

// List acrescenta as anotações às sessões sem alerta e esquece as que fecharam.
func (n *SessionNotes) List(ctx context.Context) ([]protocol.SessionInfo, error) {
	sessions, err := n.SessionManager.List(ctx)
	if err != nil || ctx.Err() != nil {
		return sessions, err
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	open := map[string]bool{}
	for i, s := range sessions {
		open[s.Name] = true
		if note := n.notes[s.Name]; note != nil && s.Alert == nil && note.alert != nil {
			alert := *note.alert
			sessions[i].Alert = &alert
		}
	}
	for name := range n.notes {
		if !open[name] {
			delete(n.notes, name)
		}
	}
	return sessions, nil
}

// Input apaga o alerta quando a pessoa responde no terminal; a variável
// continua esperada até chegar.
func (n *SessionNotes) Input(session string, data []byte) {
	// Setas, rolagem e respostas automáticas do terminal começam com ESC.
	if len(data) == 0 || data[0] == 0x1b && len(data) > 1 {
		return
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if note := n.notes[session]; note != nil {
		note.alert = nil
	}
}

// WaitingFor devolve as sessões que esperam a variável e a dá por entregue a
// elas: quem chama vai avisá-las. O alerta do pedido também sai.
func (n *SessionNotes) WaitingFor(name string) []string {
	n.mu.Lock()
	defer n.mu.Unlock()
	var out []string
	for session, note := range n.notes {
		if i := slices.Index(note.wants, name); i >= 0 {
			note.wants = slices.Delete(note.wants, i, i+1)
			note.alert = nil
			out = append(out, session)
		}
	}
	slices.Sort(out)
	return out
}
