package relay

import (
	"context"
	"fmt"
	"net/http"
	"strconv"

	"github.com/coder/websocket"

	"remote-agents/internal/ids"
	"remote-agents/internal/protocol"
)

// handleTerminal liga o WebSocket do navegador ao terminal de uma sessão.
func (s *Server) handleTerminal(w http.ResponseWriter, r *http.Request) {
	sandboxID, session := r.PathValue("id"), r.PathValue("name")
	if !protocol.ValidID(session) {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "nome de sessão inválido")
		return
	}
	cols, rows, err := parseSize(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, err.Error())
		return
	}
	if !s.hub.Has(sandboxID) {
		writeError(w, http.StatusNotFound, codeSandboxNotFound, ErrSandboxNotFound.Error())
		return
	}
	streamID := ids.Hex(16)

	browser, err := websocket.Accept(w, r, &websocket.AcceptOptions{OriginPatterns: s.cfg.AllowedOrigins})
	if err != nil {
		s.log.WarnContext(r.Context(), "handshake do navegador recusado", "erro", err)
		return
	}
	defer browser.CloseNow()
	browser.SetReadLimit(streamReadLimit)

	msg := protocol.NewOpenTerminal(streamID, session, cols, rows)
	ps, err := s.hub.requestStream(r.Context(), sandboxID, msg)
	if err != nil {
		browser.Close(websocket.StatusTryAgainLater, "sandbox indisponível")
		return
	}
	defer s.hub.cancelStream(streamID)
	defer close(ps.abandoned)

	s.bridge(r.Context(), browser, ps, sandboxID, session)
}

// bridge espera o agentd abrir o fluxo e repassa os frames até o fim do terminal.
func (s *Server) bridge(ctx context.Context, browser *websocket.Conn, ps *pendingStream, sandboxID, session string) {
	agent, err := s.awaitStream(ctx, ps)
	if err != nil {
		browser.Close(websocket.StatusTryAgainLater, "a sandbox não respondeu a tempo")
		return
	}
	defer close(agent.done)

	s.terminals.Add(1)
	defer s.terminals.Add(-1)
	s.log.InfoContext(ctx, "terminal aberto", "sandbox", sandboxID, "sessao", session)
	key := seatKey{sandboxID, session}
	// Antes de repassar: a tecla do dono não divide a linha com a de quem conduzia.
	// O Enter que retoma também não segue: ele enviaria o que a pessoa deixou escrito.
	owner := &tap{gone: s.seats.sit(key, browser), frame: func(typ websocket.MessageType, data []byte) bool {
		took := typ == websocket.MessageBinary && protocol.TypedInput(data) && s.seats.typed(key)
		return !took || !protocol.EnterInput(data)
	}}
	if err := pipe(ctx, browser, agent.conn, owner); err != nil {
		s.log.InfoContext(ctx, "terminal encerrado com erro", "sandbox", sandboxID, "sessao", session, "erro", err)
		return
	}
	s.log.InfoContext(ctx, "terminal encerrado", "sandbox", sandboxID, "sessao", session)
}

// parseSize lê cols e rows da query string, com valores padrão quando ausentes.
func parseSize(r *http.Request) (cols, rows uint16, err error) {
	cols, err = parseDim(r.URL.Query().Get("cols"), protocol.DefaultTerminalCols)
	if err != nil {
		return 0, 0, err
	}
	rows, err = parseDim(r.URL.Query().Get("rows"), protocol.DefaultTerminalRows)
	if err != nil {
		return 0, 0, err
	}
	if !protocol.ValidSize(cols, rows) {
		return 0, 0, fmt.Errorf("tamanho de terminal inválido: %dx%d", cols, rows)
	}
	return cols, rows, nil
}

func parseDim(raw string, def uint16) (uint16, error) {
	if raw == "" {
		return def, nil
	}
	v, err := strconv.ParseUint(raw, 10, 16)
	if err != nil {
		return 0, fmt.Errorf("dimensão de terminal inválida: %q", raw)
	}
	return uint16(v), nil
}
