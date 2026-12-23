package relay

import (
	"net/http"
	"strconv"

	"github.com/coder/websocket"

	"remote-agents/internal/ids"
	"remote-agents/internal/protocol"
)

// handlePort liga um WebSocket do control plane a uma porta TCP da sandbox, para
// o preview. Os frames binários carregam os bytes da conexão, sem interpretação.
// Só o control plane chama (token da API): é ele que confere quem pode abrir.
func (s *Server) handlePort(w http.ResponseWriter, r *http.Request) {
	sandboxID := r.PathValue("id")
	port, err := strconv.Atoi(r.PathValue("port"))
	if err != nil || !protocol.ValidPort(port) {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "porta inválida")
		return
	}
	if !s.hub.Has(sandboxID) {
		writeError(w, http.StatusNotFound, codeSandboxNotFound, ErrSandboxNotFound.Error())
		return
	}
	client, err := websocket.Accept(w, r, nil)
	if err != nil {
		s.log.WarnContext(r.Context(), "handshake do preview recusado", "erro", err)
		return
	}
	defer client.CloseNow()
	client.SetReadLimit(streamReadLimit)

	streamID := ids.Hex(16)
	ps, err := s.hub.requestStream(r.Context(), sandboxID, protocol.NewOpenPort(streamID, port))
	if err != nil {
		client.Close(websocket.StatusTryAgainLater, "sandbox indisponível")
		return
	}
	defer s.hub.cancelStream(streamID)
	defer close(ps.abandoned)

	agent, err := s.awaitStream(r.Context(), ps)
	if err != nil {
		client.Close(websocket.StatusTryAgainLater, "a sandbox não respondeu a tempo")
		return
	}
	defer close(agent.done)
	if err := pipe(r.Context(), client, agent.conn, nil); err != nil {
		s.log.DebugContext(r.Context(), "preview encerrado com erro", "sandbox", sandboxID, "porta", port, "erro", err)
	}
}
