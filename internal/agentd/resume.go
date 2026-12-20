package agentd

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"

	"remote-agents/internal/claudecode"
	"remote-agents/internal/ids"
	"remote-agents/internal/protocol"
)

// ClaudeResume reabre, com a mesma conversa, as sessões do Claude Code que
// estavam abertas quando a sandbox parou.
//
// Só entram as sessões abertas com o agente do blueprint (InitCommand): as
// tarefas autônomas têm permissões próprias, e quem as continua é o control plane.
type ClaudeResume struct {
	SessionManager
	// InitCommand é o agente do blueprint, com as opções dele.
	InitCommand string
	// StatePath guarda quais sessões estão abertas; fica num volume da sandbox.
	StatePath string
	// ConfigDir é a pasta do Claude Code, onde ficam as conversas.
	ConfigDir string
	// Current diz qual é a conversa atual de uma sessão; vazia se não se sabe.
	Current func(session string) string
	Log     *slog.Logger

	mu    sync.Mutex
	known []savedSession
}

// savedSession não guarda o comando: o agente consegue escrever neste arquivo,
// e um comando vindo dele abriria um shell para quem abrisse a sessão.
type savedSession struct {
	Name         string `json:"name"`
	Conversation string `json:"conversation"`
}

var conversationPattern = regexp.MustCompile(`^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)

// resumable informa se o comando é o agente do blueprint, com ou sem prompt.
func (c *ClaudeResume) resumable(command string) bool {
	return claudecode.WithoutPrompt(command) == strings.TrimSpace(c.InitCommand)
}

// Create abre a sessão com uma conversa de id conhecido, para poder retomá-la.
func (c *ClaudeResume) Create(ctx context.Context, name, command string) (string, error) {
	if command == "" {
		command = c.InitCommand
	}
	if !c.resumable(command) {
		return c.SessionManager.Create(ctx, name, command)
	}
	conversation := ids.UUID()
	name, err := c.SessionManager.Create(ctx, name, claudecode.WithOption(command, claudecode.NewConversation(conversation)))
	if err == nil {
		c.mu.Lock()
		defer c.mu.Unlock()
		c.known = append(c.known, savedSession{Name: name, Conversation: conversation})
		c.save()
	}
	return name, err
}

// List esquece as sessões que terminaram, que não devem voltar, e acompanha a
// conversa das abertas.
func (c *ClaudeResume) List(ctx context.Context) ([]protocol.SessionInfo, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	sessions, err := c.SessionManager.List(ctx)
	// Na parada da sandbox a lista pode vir incompleta.
	if err != nil || ctx.Err() != nil {
		return sessions, err
	}
	open := map[string]bool{}
	for _, s := range sessions {
		open[s.Name] = true
	}
	kept := []savedSession{}
	changed := false
	for _, s := range c.known {
		if !open[s.Name] {
			changed = true
			continue
		}
		if now := c.Current(s.Name); now != "" && now != s.Conversation {
			s.Conversation, changed = now, true
		}
		kept = append(kept, s)
	}
	if changed {
		c.known = kept
		c.save()
	}
	return sessions, nil
}

// Restore reabre as sessões guardadas. O conteúdo do arquivo é conferido, e o
// comando é sempre o do blueprint.
func (c *ClaudeResume) Restore(ctx context.Context) {
	data, err := os.ReadFile(c.StatePath)
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	var saved []savedSession
	if err == nil {
		err = json.Unmarshal(data, &saved)
	}
	if err != nil {
		c.Log.Warn("sessões anteriores ilegíveis", "erro", err)
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, s := range saved[:min(len(saved), protocol.MaxSessionsReport)] {
		if !protocol.ValidID(s.Name) || !conversationPattern.MatchString(s.Conversation) {
			continue
		}
		// Sem nenhuma mensagem, a conversa não chegou a ser gravada.
		option := claudecode.NewConversation(s.Conversation)
		if files, _ := filepath.Glob(filepath.Join(c.ConfigDir, "projects", "*", s.Conversation+".jsonl")); len(files) > 0 {
			option = claudecode.Resume(s.Conversation)
		}
		if _, err := c.SessionManager.Create(ctx, s.Name, claudecode.WithOption(c.InitCommand, option)); err != nil {
			c.Log.Warn("sessão não retomada", "sessao", s.Name, "erro", err)
			continue
		}
		c.known = append(c.known, s)
	}
	c.save()
}

// save grava a lista; uma falha só impede a retomada, não a sessão.
func (c *ClaudeResume) save() {
	data, err := json.Marshal(c.known)
	if err == nil {
		err = os.WriteFile(c.StatePath+".tmp", data, 0o600)
	}
	if err == nil {
		err = os.Rename(c.StatePath+".tmp", c.StatePath)
	}
	if err != nil {
		c.Log.Warn("sessões abertas não foram guardadas", "erro", err)
	}
}
