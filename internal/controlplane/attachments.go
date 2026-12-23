package controlplane

import (
	"context"
	"io"
	"time"

	"remote-agents/internal/protocol"
)

// AttachmentSource lê os anexos que estão na sandbox ligada (o Relay). A sessão é a
// nascida em born: outra de mesmo nome tem os dela. Devolve ErrSandboxOutdated se a
// sandbox é de antes de os anexos dizerem a sessão, e ErrNotFound se o anexo não existe.
type AttachmentSource interface {
	Attachments(ctx context.Context, sandboxID, session string, born time.Time) ([]protocol.Attachment, error)
	// OpenAttachment abre o conteúdo; cancelar ctx o interrompe.
	OpenAttachment(ctx context.Context, sandboxID, session string, born time.Time, id string) (AttachmentFile, error)
}

// AttachmentFile é o conteúdo de um anexo. Ler menos que Size é uma falha.
type AttachmentFile struct {
	Body io.ReadCloser
	Size int64
}
