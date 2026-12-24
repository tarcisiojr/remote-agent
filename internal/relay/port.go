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
	port, err := strconv.Atoi(r.PathValue("port"))
	if err != nil || !protocol.ValidPort(port) {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "porta inválida")
		return
	}
	if !s.hub.Has(r.PathValue("id")) {
		writeError(w, http.StatusNotFound, codeSandboxNotFound, ErrSandboxNotFound.Error())
		return
	}
	s.rawStream(w, r, protocol.NewOpenPort(ids.Hex(16), port))
}

// handleEditor liga um WebSocket do control plane ao servidor SSH do agentd, para o editor da
// pessoa, e conta a conexão na lista de sandboxes. Vale o mesmo de handlePort.
func (s *Server) handleEditor(w http.ResponseWriter, r *http.Request) {
	sandboxID := r.PathValue("id")
	if !s.requires(w, sandboxID, protocol.FeatureEditor) {
		return
	}
	defer s.hub.openEditor(sandboxID)()
	s.rawStream(w, r, protocol.NewOpenEditor(ids.Hex(16)))
}

// rawStream pede ao agentd o fluxo de msg e o liga a quem chamou, sem olhar os bytes.
func (s *Server) rawStream(w http.ResponseWriter, r *http.Request, msg protocol.ControlMessage) {
	sandboxID := r.PathValue("id")
	client, err := websocket.Accept(w, r, nil)
	if err != nil {
		s.log.WarnContext(r.Context(), "handshake do fluxo recusado", "tipo", msg.Type, "erro", err)
		return
	}
	defer client.CloseNow()
	client.SetReadLimit(streamReadLimit)

	ps, err := s.hub.requestStream(r.Context(), sandboxID, msg)
	if err != nil {
		client.Close(websocket.StatusTryAgainLater, "sandbox indisponível")
		return
	}
	defer s.hub.cancelStream(msg.StreamID)
	defer close(ps.abandoned)

	agent, err := s.awaitStream(r.Context(), ps)
	if err != nil {
		client.Close(websocket.StatusTryAgainLater, "a sandbox não respondeu a tempo")
		return
	}
	defer close(agent.done)
	if err := pipe(r.Context(), client, agent.conn, nil); err != nil {
		s.log.DebugContext(r.Context(), "fluxo encerrado com erro", "sandbox", sandboxID, "tipo", msg.Type, "porta", msg.Port, "erro", err)
	}
}
