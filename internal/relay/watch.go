package relay

import (
	"context"
	"net/http"

	"github.com/coder/websocket"

	"remote-agents/internal/ids"
	"remote-agents/internal/protocol"
)

// watchReadLimit é o maior frame aceito de quem só acompanha. Nada do que ele
// envia é usado; um frame maior fecha a conexão.
const watchReadLimit = 4 << 10

// handleWatch envia a tela de uma sessão a quem só pode ver. Quem decide se a
// pessoa pode é o control plane, o único que chama esta rota.
func (s *Server) handleWatch(w http.ResponseWriter, r *http.Request) {
	sandboxID, session := r.PathValue("id"), r.PathValue("name")
	if !protocol.ValidID(session) {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "nome de sessão inválido")
		return
	}
	if !s.requires(w, sandboxID, protocol.FeatureWatch) {
		return
	}
	viewer, err := websocket.Accept(w, r, nil)
	if err != nil {
		s.log.WarnContext(r.Context(), "handshake de quem acompanha recusado", "erro", err)
		return
	}
	defer viewer.CloseNow()
	viewer.SetReadLimit(watchReadLimit)

	streamID := ids.Hex(16)
	ps, err := s.hub.requestStream(r.Context(), sandboxID, protocol.NewWatchTerminal(streamID, session))
	if err != nil {
		viewer.Close(websocket.StatusTryAgainLater, "sandbox indisponível")
		return
	}
	defer s.hub.cancelStream(streamID)
	defer close(ps.abandoned)
	agent, err := s.awaitStream(r.Context(), ps)
	if err != nil {
		viewer.Close(websocket.StatusTryAgainLater, "a sandbox não respondeu a tempo")
		return
	}
	defer close(agent.done)

	s.terminals.Add(1)
	defer s.terminals.Add(-1)
	s.log.InfoContext(r.Context(), "acompanhamento aberto", "sandbox", sandboxID, "sessao", session)
	err = watch(r.Context(), viewer, agent.conn)
	s.log.InfoContext(r.Context(), "acompanhamento encerrado", "sandbox", sandboxID, "sessao", session, "motivo", err)
}

// watch copia da sandbox para quem vê, e só nesse sentido: o outro é lido para
// saber quando a pessoa saiu, e o conteúdo se perde aqui.
func watch(ctx context.Context, viewer, agent *websocket.Conn) error {
	go func() {
		for {
			if _, _, err := viewer.Read(ctx); err != nil {
				agent.Close(websocket.StatusNormalClosure, "")
				return
			}
		}
	}()
	for {
		typ, data, err := agent.Read(ctx)
		if err != nil {
			code := websocket.CloseStatus(err)
			switch code {
			case websocket.StatusNormalClosure, protocol.StatusSessionNotFound:
			default: // caiu sem se despedir, ou o tmux não abriu
				code = websocket.StatusTryAgainLater
			}
			viewer.Close(code, "")
			return err
		}
		if err := viewer.Write(ctx, typ, data); err != nil {
			agent.Close(websocket.StatusNormalClosure, "")
			return err
		}
	}
}
