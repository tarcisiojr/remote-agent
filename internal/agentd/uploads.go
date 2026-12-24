package agentd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"remote-agents/internal/protocol"
)

// ErrUploadRejected indica um anexo que não respeitou o tamanho anunciado ou o protocolo.
var ErrUploadRejected = errors.New("anexo recusado")

const maxNameAttempts = 100

// serveUpload recebe um anexo pelo fluxo indicado e responde com o caminho gravado.
func (a *Agent) serveUpload(ctx context.Context, msg protocol.ControlMessage) error {
	conn, err := a.dial(ctx, "/v1/agent/streams/"+msg.StreamID, dialTimeout)
	if err != nil {
		return err
	}
	defer conn.CloseNow()
	conn.SetReadLimit(streamReadLimit)

	path, err := receiveUpload(ctx, conn, a.uploadDir(ctx, msg.Session), msg)
	if err != nil {
		_ = wsjson.Write(ctx, conn, protocol.UploadControl{Type: protocol.TypeUploadError, Message: err.Error()})
		conn.Close(websocket.StatusNormalClosure, "")
		return err
	}
	a.log.Info("anexo recebido", "arquivo", path, "bytes", msg.Size)
	if err := wsjson.Write(ctx, conn, protocol.UploadControl{Type: protocol.TypeUploadDone, Path: path}); err != nil {
		return err
	}
	conn.Close(websocket.StatusNormalClosure, "")
	return nil
}

// receiveUpload grava os frames binários num arquivo novo até receber o EOF.
// Em qualquer erro o arquivo parcial é removido.
func receiveUpload(ctx context.Context, conn *websocket.Conn, dir string, msg protocol.ControlMessage) (path string, err error) {
	f, path, err := createAttachment(dir, msg.Filename, time.Now().UTC())
	if err != nil {
		return "", err
	}
	defer func() {
		if cerr := f.Close(); err == nil && cerr != nil {
			err = cerr
		}
		if err != nil {
			_ = os.Remove(f.Name()) // path já foi zerado pelo return do erro
		}
	}()

	var total int64
	for {
		typ, data, rerr := conn.Read(ctx)
		if rerr != nil {
			return "", fmt.Errorf("lendo anexo: %w", rerr)
		}
		if typ == websocket.MessageText {
			if !isEOF(data) {
				return "", fmt.Errorf("%w: controle inesperado", ErrUploadRejected)
			}
			break
		}
		total += int64(len(data))
		if total > msg.Size {
			return "", fmt.Errorf("%w: mais bytes que o anunciado (%d)", ErrUploadRejected, msg.Size)
		}
		if _, werr := f.Write(data); werr != nil {
			return "", fmt.Errorf("gravando anexo: %w", werr)
		}
	}
	if total != msg.Size {
		return "", fmt.Errorf("%w: recebidos %d de %d bytes", ErrUploadRejected, total, msg.Size)
	}
	return path, nil
}

func isEOF(data []byte) bool {
	var ctl protocol.UploadControl
	return json.Unmarshal(data, &ctl) == nil && ctl.Type == protocol.TypeEOF
}

// createAttachment cria o arquivo com nome "AAAAMMDD-HHMMSS-nome", sem
// sobrescrever: se já existir, acrescenta um contador.
func createAttachment(dir, filename string, now time.Time) (*os.File, string, error) {
	if !protocol.ValidFilename(filename) {
		return nil, "", fmt.Errorf("%w: nome %q", ErrUploadRejected, filename)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, "", fmt.Errorf("criando diretório de anexos: %w", err)
	}
	stamp := now.Format(attachmentStamp)
	for i := 0; i < maxNameAttempts; i++ {
		name := stamp + "-" + filename
		if i > 0 {
			name = fmt.Sprintf("%s-%d-%s", stamp, i, filename)
		}
		path := filepath.Join(dir, name)
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			return f, path, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return nil, "", fmt.Errorf("criando anexo: %w", err)
		}
	}
	return nil, "", fmt.Errorf("%w: nomes esgotados para %q", ErrUploadRejected, filename)
}
