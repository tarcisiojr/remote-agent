package relay

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/coder/websocket"

	"remote-agents/internal/ids"
	"remote-agents/internal/protocol"
)

var (
	errNoAttachment = errors.New("anexo não encontrado")
	errAttachment   = errors.New("resposta inesperada da sandbox")
)

// handleAttachments lista os anexos enviados numa sessão, a que nasceu em ?born=.
func (s *Server) handleAttachments(w http.ResponseWriter, r *http.Request) {
	born, _ := time.Parse(time.RFC3339Nano, r.URL.Query().Get("born"))
	msg := func(requestID string) protocol.ControlMessage {
		return protocol.NewAttachments(requestID, r.PathValue("name"), born)
	}
	if err := msg("x").Validate(); err != nil {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "informe a sessão e quando ela começou")
		return
	}
	if !s.requires(w, r.PathValue("id"), protocol.FeatureAttachments) {
		return
	}
	if reply, ok := s.sessionCommand(w, r, msg); ok {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(reply.Data)
	}
}

// handleAttachment repassa o conteúdo de um deles. Se a sandbox para no meio, a conexão
// é abortada: quem recebe não toma um pedaço pelo arquivo inteiro.
func (s *Server) handleAttachment(w http.ResponseWriter, r *http.Request) {
	sandboxID := r.PathValue("id")
	born, _ := time.Parse(time.RFC3339Nano, r.URL.Query().Get("born"))
	msg := protocol.NewOpenAttachment(ids.Hex(16), r.PathValue("name"), born, r.PathValue("file"))
	if err := msg.Validate(); err != nil {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "informe a sessão, quando ela começou e o anexo")
		return
	}
	if !s.requires(w, sandboxID, protocol.FeatureAttachments) {
		return
	}
	ps, err := s.hub.requestStream(r.Context(), sandboxID, msg)
	if err != nil {
		writeError(w, http.StatusBadGateway, codeAgentError, "falha ao falar com a sandbox")
		return
	}
	defer s.hub.cancelStream(msg.StreamID)
	defer close(ps.abandoned)
	agent, err := s.awaitStream(r.Context(), ps)
	if err != nil {
		writeError(w, http.StatusGatewayTimeout, codeAgentTimeout, "a sandbox não respondeu a tempo")
		return
	}
	defer close(agent.done)
	defer agent.conn.CloseNow()

	size, err := readAttachmentSize(r.Context(), agent.conn)
	switch {
	case errors.Is(err, errNoAttachment):
		writeError(w, http.StatusNotFound, codeAttachmentNotFound, err.Error())
		return
	case err != nil:
		writeError(w, http.StatusBadGateway, codeAgentError, "a sandbox não enviou o anexo")
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
	if err := copyAttachment(r.Context(), w, agent.conn, size); err != nil {
		s.log.WarnContext(r.Context(), "anexo interrompido", "sandbox", sandboxID, "erro", err)
		panic(http.ErrAbortHandler)
	}
}

func readAttachmentSize(ctx context.Context, conn *websocket.Conn) (int64, error) {
	ctx, cancel := context.WithTimeout(ctx, uploadReplyTimeout)
	defer cancel()
	ctl, _, err := readAttachmentFrame(ctx, conn)
	switch {
	case websocket.CloseStatus(err) == protocol.StatusAttachmentNotFound:
		return 0, errNoAttachment
	case err != nil:
		return 0, err
	case ctl.Type != protocol.TypeAttachmentSize || ctl.Size < 0 || ctl.Size > protocol.MaxUploadSize:
		return 0, errAttachment
	}
	return ctl.Size, nil
}

// copyAttachment repassa exatamente size bytes, e só termina bem com o fim anunciado.
func copyAttachment(ctx context.Context, w http.ResponseWriter, conn *websocket.Conn, size int64) error {
	left := size
	for {
		ctl, data, err := readAttachmentFrame(ctx, conn)
		if err != nil {
			return err
		}
		if data == nil {
			if ctl.Type != protocol.TypeEOF || left != 0 {
				return fmt.Errorf("%w: %q, faltando %d bytes", errAttachment, ctl.Type, left)
			}
			return nil
		}
		if left -= int64(len(data)); left < 0 {
			return fmt.Errorf("%w: mais bytes que o anunciado", errAttachment)
		}
		if _, err := w.Write(data); err != nil {
			return err
		}
	}
}

// readAttachmentFrame lê um controle ou um pedaço do conteúdo: data só é nil num controle.
func readAttachmentFrame(ctx context.Context, conn *websocket.Conn) (ctl protocol.UploadControl, data []byte, err error) {
	typ, data, err := conn.Read(ctx)
	switch {
	case err != nil:
		return ctl, nil, err
	case typ == websocket.MessageBinary:
		return ctl, data, nil
	}
	return ctl, nil, json.Unmarshal(data, &ctl)
}
