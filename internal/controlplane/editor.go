package controlplane

import (
	"context"
	"fmt"
	"time"
)

// Prazo do acesso de um editor, em segundos.
const (
	defaultEditorSeconds = 8 * 3600
	MinEditorSeconds     = 15 * 60
	MaxEditorSeconds     = 12 * 3600
)

// Check confere os valores.
func (r SandboxRules) Check() error {
	if r.EditorSeconds != nil && (*r.EditorSeconds < MinEditorSeconds || *r.EditorSeconds > MaxEditorSeconds) {
		return fmt.Errorf("%w: o acesso pelo editor vai de 15 minutos a 12 horas", ErrInvalidInput)
	}
	return r.checkWebEditor()
}

// EditorOffError recusa o editor onde as regras o desligam.
type EditorOffError struct{ Origin PolicyOrigin }

func (e *EditorOffError) Error() string {
	return e.Origin.who() + " não deixa abrir as sandboxes no editor"
}

// EditorTerms é o que vale para um editor na sandbox agora.
type EditorTerms struct {
	// TeamID é o time da sandbox. Quem sai dele leva a sandbox, e o acesso de antes não segue.
	TeamID string
	// Lasts é por quanto tempo um acesso vale.
	Lasts time.Duration
}

// CheckEditor confere que a pessoa pode usar o editor dela na sandbox agora.
func (s *Service) CheckEditor(ctx context.Context, userID, sandboxID string) (EditorTerms, error) {
	sb, err := s.GetAs(ctx, userID, ConnectEditor, sandboxID)
	if err != nil {
		return EditorTerms{}, err
	}
	if sb.State != StateRunning {
		return EditorTerms{}, fmt.Errorf("%w: a sandbox está %s", ErrConflict, sb.State)
	}
	p, err := s.PolicyFor(ctx, sb.TeamID)
	if err != nil {
		return EditorTerms{}, err
	}
	if !p.Sandbox.Editor.Value {
		return EditorTerms{}, &EditorOffError{p.Sandbox.Editor.Origin}
	}
	return EditorTerms{sb.TeamID, time.Duration(p.Sandbox.EditorSeconds.Value) * time.Second}, nil
}

// ErrEditorOutdated recusa o editor na sandbox cujo agentd é de antes dele.
var ErrEditorOutdated = fmt.Errorf("%w: esta sandbox é de uma versão anterior da plataforma e não atende editores; crie uma sandbox nova", ErrConflict)
