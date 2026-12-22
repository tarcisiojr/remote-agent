package controlplane

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
)

// WorkspaceReader pergunta à sandbox ligada o que mudou no workspace (o
// Relay). out recebe o JSON do agentd.
type WorkspaceReader interface {
	Workspace(ctx context.Context, sandboxID, path string, out any) error
}

// UseWorkspace liga a consulta das mudanças. Sem ela, Changes responde que a
// sandbox não informa.
func (s *Service) UseWorkspace(w WorkspaceReader) { s.workspace = w }

// Changes devolve o que mudou no workspace da sandbox da pessoa: com path
// vazio, os commits, os arquivos e o diário do agente; com path, o diff do
// arquivo. O JSON vem do agentd e é repassado como texto: a interface não o
// interpreta como HTML.
func (s *Service) Changes(ctx context.Context, user User, sandboxID, path string) (json.RawMessage, error) {
	sb, err := s.Get(ctx, user, ReadWorkspace, sandboxID)
	if err != nil {
		return nil, err
	}
	if sb.State != StateRunning {
		return nil, fmt.Errorf("%w: ligue a sandbox para ver as mudanças", ErrConflict)
	}
	if s.workspace == nil {
		return nil, fmt.Errorf("%w: esta instalação não consulta as mudanças", ErrConflict)
	}
	var out json.RawMessage
	err = s.workspace.Workspace(ctx, sb.ID, path, &out)
	var status interface{ HTTPStatus() int }
	switch {
	case errors.As(err, &status) && status.HTTPStatus() == http.StatusNotFound:
		return nil, fmt.Errorf("%w: %s", ErrNotFound, err)
	case err != nil:
		return nil, fmt.Errorf("%w: a sandbox não respondeu: %s", ErrConflict, err)
	case len(out) == 0 || out[0] != '{':
		return nil, fmt.Errorf("%w: a sandbox respondeu sem as mudanças; recrie-a para atualizar o agentd", ErrConflict)
	}
	return out, nil
}
