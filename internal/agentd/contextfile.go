package agentd

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"remote-agents/internal/protocol"
)

// ContextFile é o arquivo de instruções que os agentes leem. As partes chegam
// em momentos diferentes (o perfil, da rede; os avisos, do preparo), e cada
// mudança regrava o arquivo inteiro sem perder as outras.
type ContextFile struct {
	Path string
	// Text são as instruções da instalação e do blueprint; Org, só as primeiras,
	// para o perfil entrar logo depois delas.
	Text, Org string

	mu      sync.Mutex
	profile string
	notes   []string
}

// Write grava as instruções de agora.
func (f *ContextFile) Write() error { return f.change(func() {}) }

// Add acrescenta um aviso ao fim.
func (f *ContextFile) Add(note string) error {
	return f.change(func() { f.notes = append(f.notes, note) })
}

// SetProfile troca as instruções dos perfis; vazio as tira.
func (f *ContextFile) SetProfile(text string) error {
	return f.change(func() { f.profile = text })
}

func (f *ContextFile) change(edit func()) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	edit()
	text := protocol.InsertProfile(f.Text, f.Org, f.profile)
	for _, note := range f.notes {
		text = JoinNote(text, note)
	}
	path := f.Path
	if path == "" {
		path = DefaultContextPath
	}
	if strings.TrimSpace(text) == "" {
		// Sem nada a dizer, só apaga o que tiver ficado de antes.
		if info, err := os.Stat(path); err != nil || info.Size() == 0 {
			return nil
		}
		text = ""
	} else {
		text += "\n"
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("criando a pasta do contexto: %w", err)
	}
	// Somente leitura, o arquivo guardaria para sempre o que alguém pôs nele.
	if info, err := os.Lstat(path); err == nil && info.Mode().IsRegular() && info.Mode()&0o600 != 0o600 {
		if err := os.Chmod(path, info.Mode().Perm()|0o600); err != nil {
			return fmt.Errorf("liberando o contexto: %w", err)
		}
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		return fmt.Errorf("gravando o contexto: %w", err)
	}
	return nil
}
