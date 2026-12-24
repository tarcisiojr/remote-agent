package protocol

import (
	"strings"
	"time"
)

// ReplyPath é o caminho que, num pedido TypeWorkspace, pede a resposta com que o agente
// terminou o último turno da sessão. Um agentd anterior o procura entre os arquivos mudados e
// responde que não existe, como em TrialPath.
func ReplyPath(session string) string { return replyPrefix + session }

const (
	reservedPrefix = "remote-agents:"
	replyPrefix    = reservedPrefix + "reply/"
)

// ReplySession é a sessão de um ReplyPath; false se path é outra coisa.
func ReplySession(path string) (string, bool) {
	session, ok := strings.CutPrefix(path, replyPrefix)
	return session, ok && ValidID(session)
}

// ReservedPath diz se path é um pedido da plataforma, e não um arquivo do workspace.
func ReservedPath(path string) bool { return strings.HasPrefix(path, reservedPrefix) }

// MaxReply é quanto da resposta do agente se guarda, em bytes.
const MaxReply = 12 << 10

// Reply é a resposta com que o agente terminou o turno.
type Reply struct {
	Text string `json:"text"`
	// At é a data do alerta deste fim de turno (SessionAlert.At).
	At time.Time `json:"at"`
	// Truncated diz que o texto foi cortado em MaxReply.
	Truncated bool `json:"truncated,omitempty"`
}
