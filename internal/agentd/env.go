package agentd

import (
	"context"
	"errors"
	"fmt"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"remote-agents/internal/protocol"
)

// errNoEnvFile recusa variáveis quando o agentd não tem onde gravá-las.
var errNoEnvFile = errors.New("sandbox sem arquivo de variáveis")

// errNoNotes recusa anotações quando o agentd não as mostra.
var errNoNotes = errors.New("sandbox sem anotações de sessão")

// answerEnv grava a variável, responde ao Relay e avisa as sessões que pediram
// por ela. O valor não vai para o log.
func (a *Agent) answerEnv(ctx context.Context, conn *websocket.Conn, msg protocol.ControlMessage) {
	err := errNoEnvFile
	if a.cfg.Env != nil {
		err = a.cfg.Env.Set(msg.EnvName, msg.Text, msg.Unset)
	}
	reply := protocol.NewReply(msg.RequestID, "", "")
	if err != nil {
		reply.Error, reply.ErrorCode = err.Error(), protocol.ErrCodeInternal
		a.log.Warn("variável não gravada", "nome", msg.EnvName, "erro", err)
	}
	if werr := wsjson.Write(ctx, conn, reply); werr != nil {
		a.log.Warn("falha ao responder ao relay", "erro", werr)
	}
	if err == nil && !msg.Unset {
		a.notifyEnv(ctx, msg.EnvName)
	}
}

// errNoVariables recusa a busca quando o agentd não a faz.
var errNoVariables = errors.New("sandbox sem busca de variáveis")

// answerRefreshEnv busca as variáveis de agora e diz ao Relay se deu certo.
func (a *Agent) answerRefreshEnv(ctx context.Context, conn *websocket.Conn, msg protocol.ControlMessage) {
	reply := protocol.NewReply(msg.RequestID, "", "")
	if err := a.refreshEnv(ctx); err != nil {
		reply.Error, reply.ErrorCode = err.Error(), protocol.ErrCodeInternal
	}
	if err := wsjson.Write(ctx, conn, reply); err != nil {
		a.log.Warn("falha ao responder ao relay", "erro", err)
	}
}

// refreshEnv busca as variáveis e avisa as sessões que pediram uma das que chegaram.
func (a *Agent) refreshEnv(ctx context.Context) error {
	if a.cfg.RefreshEnv == nil {
		return errNoVariables
	}
	changed, err := a.cfg.RefreshEnv(ctx)
	if err != nil {
		a.log.Warn("variáveis não atualizadas", "erro", err)
		return err
	}
	for _, name := range changed {
		a.notifyEnv(ctx, name)
	}
	return nil
}

// notifyEnv digita nas sessões que pediram a variável que ela chegou, e como
// carregá-la: o agente segue sem a pessoa precisar voltar ao terminal.
func (a *Agent) notifyEnv(ctx context.Context, name string) {
	if a.cfg.WaitingFor == nil || a.cfg.Env == nil {
		return
	}
	text := fmt.Sprintf("A pessoa salvou a variável %s. Carregue no shell antes de usar: %s", name, a.cfg.Env.LoadCommand())
	for _, session := range a.cfg.WaitingFor(name) {
		cmdCtx, cancel := context.WithTimeout(ctx, commandTimeout)
		if err := a.sessions.SendInput(cmdCtx, session, text); err != nil {
			a.log.Warn("sessão não avisada da variável", "sessao", session, "erro", err)
		}
		cancel()
	}
}

// answerNote anota o pedido do agente na sessão e responde ao Relay. O alerta
// sai no próximo relatório, que vai logo.
func (a *Agent) answerNote(ctx context.Context, conn *websocket.Conn, msg protocol.ControlMessage) {
	reply := protocol.NewReply(msg.RequestID, "", "")
	if a.cfg.OnNote == nil {
		reply.Error, reply.ErrorCode = errNoNotes.Error(), protocol.ErrCodeInternal
	} else {
		a.cfg.OnNote(msg.Session, msg.Text, msg.EnvName)
	}
	if werr := wsjson.Write(ctx, conn, reply); werr != nil {
		a.log.Warn("falha ao responder ao relay", "erro", werr)
	}
	a.requestReport()
}
