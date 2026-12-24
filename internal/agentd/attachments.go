package agentd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"remote-agents/internal/protocol"
)

// ErrNoAttachment indica um anexo que não existe na sessão, ou que não é um arquivo comum.
var ErrNoAttachment = errors.New("anexo não encontrado")

const (
	attachmentStamp     = "20060102-150405"
	attachmentChunkSize = 32 << 10
)

// sessionAttachments é a pasta dos anexos de uma sessão. O nome volta a ser usado
// depois que ela acaba: quando nasceu é o que separa uma da outra.
func sessionAttachments(session string, born time.Time) string {
	return fmt.Sprintf("%s-%d", session, born.Unix())
}

// uploadDir é onde gravar um anexo enviado na sessão. Sem sessão conhecida, ele fica
// na pasta de todas, que não aparece para quem acompanha.
func (a *Agent) uploadDir(ctx context.Context, session string) string {
	if session == "" {
		return a.cfg.AttachmentsDir
	}
	ctx, cancel := context.WithTimeout(ctx, commandTimeout)
	defer cancel()
	sessions, err := a.sessions.List(ctx)
	if err != nil {
		a.log.Warn("anexo gravado sem a sessão", "sessao", session, "erro", err)
	}
	for _, s := range sessions {
		if s.Name == session {
			return filepath.Join(a.cfg.AttachmentsDir, sessionAttachments(s.Name, s.CreatedAt))
		}
	}
	return a.cfg.AttachmentsDir
}

// openSessionAttachments abre a pasta dos anexos da sessão. Nada fora dela se alcança
// por ali: um link que o agente deixou não leva ao login dele.
func openSessionAttachments(dir, session string, born time.Time) (*os.Root, error) {
	all, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer all.Close()
	name := sessionAttachments(session, born)
	if info, err := all.Lstat(name); err != nil {
		return nil, err
	} else if !info.IsDir() {
		return nil, fs.ErrNotExist
	}
	return all.OpenRoot(name)
}

// listAttachments traz os anexos da sessão, do mais novo ao mais antigo.
func listAttachments(dir, session string, born time.Time) ([]protocol.Attachment, error) {
	out := []protocol.Attachment{}
	root, err := openSessionAttachments(dir, session, born)
	if errors.Is(err, fs.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	defer root.Close()
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return nil, err
	}
	for _, entry := range slices.Backward(entries) { // o nome começa pela data
		at, name, ok := parseAttachment(entry.Name())
		if !ok || !entry.Type().IsRegular() {
			continue
		}
		info, err := entry.Info()
		if err != nil || info.Size() > protocol.MaxUploadSize {
			continue // apagado agora, ou grande demais para ser um anexo
		}
		if out = append(out, protocol.Attachment{ID: entry.Name(), Name: name, Size: info.Size(), At: at}); len(out) == protocol.MaxAttachments {
			break
		}
	}
	return out, nil
}

// parseAttachment separa a data e o nome de um arquivo de createAttachment.
func parseAttachment(id string) (at time.Time, name string, ok bool) {
	if len(id) <= len(attachmentStamp)+1 || id[len(attachmentStamp)] != '-' || !protocol.ValidFilename(id) {
		return time.Time{}, "", false
	}
	at, err := time.Parse(attachmentStamp, id[:len(attachmentStamp)])
	return at, protocol.VisibleName(id[len(attachmentStamp)+1:]), err == nil
}

// openAttachment abre um anexo da sessão, se é um arquivo comum e cabe no limite.
func openAttachment(dir, session string, born time.Time, id string) (*os.File, int64, error) {
	if _, _, ok := parseAttachment(id); !ok {
		return nil, 0, ErrNoAttachment
	}
	root, err := openSessionAttachments(dir, session, born)
	if err != nil {
		return nil, 0, missing(err)
	}
	defer root.Close()
	seen, err := root.Lstat(id)
	if err != nil {
		return nil, 0, missing(err)
	}
	if !seen.Mode().IsRegular() {
		return nil, 0, ErrNoAttachment
	}
	return openSeen(root, id, seen)
}

// openSeen abre o arquivo que já se viu, e recusa outro que tenha tomado o lugar dele: um
// link para dentro da pasta também seria seguido.
func openSeen(root *os.Root, id string, seen fs.FileInfo) (*os.File, int64, error) {
	// O_NONBLOCK: se virou um FIFO desde então, abrir não espera quem escreva nele.
	f, err := root.OpenFile(id, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, 0, missing(err)
	}
	info, err := f.Stat()
	if err != nil || !os.SameFile(seen, info) || info.Size() > protocol.MaxUploadSize {
		_ = f.Close()
		return nil, 0, ErrNoAttachment
	}
	return f, info.Size(), nil
}

func missing(err error) error {
	if errors.Is(err, fs.ErrNotExist) {
		return ErrNoAttachment
	}
	return err
}

// answerAttachments responde os anexos de uma sessão.
func (a *Agent) answerAttachments(ctx context.Context, conn *websocket.Conn, msg protocol.ControlMessage) {
	reply := protocol.NewReply(msg.RequestID, msg.Session, "")
	list, err := listAttachments(a.cfg.AttachmentsDir, msg.Session, msg.SessionCreatedAt)
	if err == nil {
		reply.Data, err = json.Marshal(list)
	}
	if err != nil {
		a.log.Warn("anexos não listados", "sessao", msg.Session, "erro", err)
		reply.Error, reply.ErrorCode = "os anexos não puderam ser lidos", protocol.ErrCodeInternal
	}
	if err := wsjson.Write(ctx, conn, reply); err != nil {
		a.log.Warn("falha ao responder ao relay", "erro", err)
	}
}

// serveAttachment envia um anexo pelo fluxo: o tamanho, o conteúdo e o fim. Sem o fim,
// quem recebe sabe que faltou uma parte.
func (a *Agent) serveAttachment(ctx context.Context, msg protocol.ControlMessage) error {
	conn, err := a.dial(ctx, "/v1/agent/streams/"+msg.StreamID, dialTimeout)
	if err != nil {
		return err
	}
	defer conn.CloseNow()
	f, size, err := openAttachment(a.cfg.AttachmentsDir, msg.Session, msg.SessionCreatedAt, msg.Filename)
	if err != nil {
		if errors.Is(err, ErrNoAttachment) {
			_ = conn.Close(protocol.StatusAttachmentNotFound, "")
		}
		return err
	}
	defer f.Close()
	ctx = conn.CloseRead(ctx) // quem recebe desistiu
	if err := wsjson.Write(ctx, conn, protocol.UploadControl{Type: protocol.TypeAttachmentSize, Size: size}); err != nil {
		return err
	}
	buf := make([]byte, attachmentChunkSize)
	for left := size; left > 0; {
		n, err := f.Read(buf[:min(left, int64(len(buf)))])
		if err != nil { // inclusive o fim antes da hora: o arquivo encolheu
			return fmt.Errorf("lendo anexo: %w", err)
		}
		if err := conn.Write(ctx, websocket.MessageBinary, buf[:n]); err != nil {
			return err
		}
		left -= int64(n)
	}
	if err := wsjson.Write(ctx, conn, protocol.UploadControl{Type: protocol.TypeEOF}); err != nil {
		return err
	}
	return conn.Close(websocket.StatusNormalClosure, "")
}
