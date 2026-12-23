package relay

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"remote-agents/internal/ids"
	"remote-agents/internal/protocol"
)

const (
	uploadChunkSize    = 32 << 10
	uploadReplyTimeout = 30 * time.Second
)

var errUploadRejected = errors.New("anexo recusado pela sandbox")

// handleUpload recebe um anexo (corpo bruto, nome em ?name=, sessão em ?session=) e o repassa ao agentd,
// que grava o arquivo e devolve o caminho dentro da sandbox.
func (s *Server) handleUpload(w http.ResponseWriter, r *http.Request) {
	sandboxID, filename, session := r.PathValue("id"), r.URL.Query().Get("name"), r.URL.Query().Get("session")
	if !protocol.ValidFilename(filename) {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "nome de arquivo inválido")
		return
	}
	if session != "" && !protocol.ValidID(session) {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "nome de sessão inválido")
		return
	}
	if r.ContentLength <= 0 {
		writeError(w, http.StatusLengthRequired, codeLengthRequired, "informe o tamanho do arquivo (Content-Length)")
		return
	}
	if r.ContentLength > protocol.MaxUploadSize {
		writeError(w, http.StatusRequestEntityTooLarge, codeTooLarge, "o arquivo passa do limite de 25 MB")
		return
	}
	if !s.hub.Has(sandboxID) {
		writeError(w, http.StatusNotFound, codeSandboxNotFound, ErrSandboxNotFound.Error())
		return
	}
	path, err := s.forwardUpload(r.Context(), sandboxID, session, filename, r.ContentLength,
		http.MaxBytesReader(w, r.Body, protocol.MaxUploadSize))
	switch {
	case err == nil:
		writeJSON(w, http.StatusCreated, map[string]string{"path": path})
	case errors.Is(err, errUploadRejected):
		writeError(w, http.StatusUnprocessableEntity, codeUploadRejected, err.Error())
	case errors.Is(err, errStreamTimeout), errors.Is(err, context.DeadlineExceeded):
		writeError(w, http.StatusGatewayTimeout, codeAgentTimeout, "a sandbox não respondeu a tempo")
	default:
		s.log.WarnContext(r.Context(), "falha ao repassar anexo", "sandbox", sandboxID, "erro", err)
		writeError(w, http.StatusBadGateway, codeAgentError, "falha ao enviar o anexo para a sandbox")
	}
}

// forwardUpload abre um fluxo de upload com o agentd, envia o conteúdo e lê a resposta.
func (s *Server) forwardUpload(ctx context.Context, sandboxID, session, filename string, size int64, body io.Reader) (string, error) {
	streamID := ids.Hex(16)
	ps, err := s.hub.requestStream(ctx, sandboxID, protocol.NewOpenUpload(streamID, session, filename, size))
	if err != nil {
		return "", err
	}
	defer s.hub.cancelStream(streamID)
	defer close(ps.abandoned)

	agent, err := s.awaitStream(ctx, ps)
	if err != nil {
		return "", err
	}
	defer close(agent.done)
	defer agent.conn.Close(websocket.StatusNormalClosure, "")

	if err := sendChunks(ctx, agent.conn, body); err != nil {
		return "", err
	}
	return readUploadReply(ctx, agent.conn)
}

// sendChunks envia o corpo em frames binários e termina com o EOF de controle.
func sendChunks(ctx context.Context, conn *websocket.Conn, body io.Reader) error {
	buf := make([]byte, uploadChunkSize)
	for {
		n, err := body.Read(buf)
		if n > 0 {
			if werr := conn.Write(ctx, websocket.MessageBinary, buf[:n]); werr != nil {
				return werr
			}
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("lendo o corpo do upload: %w", err)
		}
	}
	return wsjson.Write(ctx, conn, protocol.UploadControl{Type: protocol.TypeEOF})
}

func readUploadReply(ctx context.Context, conn *websocket.Conn) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, uploadReplyTimeout)
	defer cancel()
	var reply protocol.UploadControl
	if err := wsjson.Read(ctx, conn, &reply); err != nil {
		return "", fmt.Errorf("lendo resposta do upload: %w", err)
	}
	switch reply.Type {
	case protocol.TypeUploadDone:
		return reply.Path, nil
	case protocol.TypeUploadError:
		return "", fmt.Errorf("%w: %s", errUploadRejected, reply.Message)
	default:
		return "", fmt.Errorf("resposta de upload inesperada: %q", reply.Type)
	}
}
