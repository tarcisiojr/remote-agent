package agentd

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"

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
	Log       *slog.Logger

	mu    sync.Mutex
	known []savedSession
}

// savedSession não guarda o comando: o agente consegue escrever neste arquivo,
// e um comando vindo dele abriria um shell para quem abrisse a sessão.
type savedSession struct {
	Name         string `json:"name"`
	Conversation string `json:"conversation"`
	// opened é a conversa com que a sessão abriu: dá nome ao arquivo em que o
	// agente avisa qual é a atual.
	opened string
}

var conversationPattern = regexp.MustCompile(`^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)

// newConversation sorteia o id (UUID v4) de uma conversa do Claude Code.
func newConversation() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b) // não falha desde o Go 1.24
	b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}

// withOption põe uma opção logo depois de "claude".
func withOption(command, option string) string {
	return "claude " + option + strings.TrimPrefix(strings.TrimSpace(command), "claude")
}

// noticeDir recebe, por sessão, o aviso do agente sobre a conversa atual.
func (c *ClaudeResume) noticeDir() string { return c.StatePath + ".d" }

func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// command monta o comando da sessão. O hook SessionStart roda quando o agente
// muda de conversa (/clear, /resume), o que de fora não dá para saber.
func (c *ClaudeResume) command(command, option, conversation string) string {
	if !strings.Contains(command, "--settings") {
		settings, _ := json.Marshal(map[string]any{"hooks": map[string]any{"SessionStart": []any{map[string]any{
			"hooks": []any{map[string]any{"type": "command", "command": "cat > " + quote(filepath.Join(c.noticeDir(), conversation))}},
		}}}}) // só textos: não falha
		option = quote("--settings="+string(settings)) + " " + option
	}
	return withOption(command, option+conversation)
}

// current lê o aviso do agente; sem um aviso válido, vale a conversa conhecida.
func (c *ClaudeResume) current(s savedSession) string {
	data, err := os.ReadFile(filepath.Join(c.noticeDir(), s.opened))
	if err != nil {
		return s.Conversation
	}
	var notice struct {
		Conversation string `json:"session_id"`
		Subagent     string `json:"agent_id"`
	}
	if json.Unmarshal(data, &notice) != nil || notice.Subagent != "" || !conversationPattern.MatchString(notice.Conversation) {
		return s.Conversation
	}
	return notice.Conversation
}

// resumable informa se o comando é o agente do blueprint, com ou sem prompt.
func (c *ClaudeResume) resumable(command string) bool {
	base, _, _ := strings.Cut(strings.TrimSpace(command), " $'") // o prompt vem entre aspas ANSI-C
	return base == strings.TrimSpace(c.InitCommand)
}

// Create abre a sessão com uma conversa de id conhecido, para poder retomá-la.
func (c *ClaudeResume) Create(ctx context.Context, name, command string) (string, error) {
	if command == "" {
		command = c.InitCommand
	}
	if !c.resumable(command) {
		return c.SessionManager.Create(ctx, name, command)
	}
	conversation := newConversation()
	if err := os.MkdirAll(c.noticeDir(), 0o700); err != nil {
		c.Log.Warn("mudanças de conversa não serão acompanhadas", "erro", err)
	}
	name, err := c.SessionManager.Create(ctx, name, c.command(command, "--session-id=", conversation))
	if err == nil {
		c.mu.Lock()
		defer c.mu.Unlock()
		c.known = append(c.known, savedSession{Name: name, Conversation: conversation, opened: conversation})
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
			_ = os.Remove(filepath.Join(c.noticeDir(), s.opened))
			changed = true
			continue
		}
		if now := c.current(s); now != s.Conversation {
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
	// Avisos da execução anterior já estão na lista.
	if err := errors.Join(os.RemoveAll(c.noticeDir()), os.MkdirAll(c.noticeDir(), 0o700)); err != nil {
		c.Log.Warn("mudanças de conversa não serão acompanhadas", "erro", err)
	}
	for _, s := range saved[:min(len(saved), protocol.MaxSessionsReport)] {
		if !protocol.ValidID(s.Name) || !conversationPattern.MatchString(s.Conversation) {
			continue
		}
		// Sem nenhuma mensagem, a conversa não chegou a ser gravada.
		option := "--session-id="
		if files, _ := filepath.Glob(filepath.Join(c.ConfigDir, "projects", "*", s.Conversation+".jsonl")); len(files) > 0 {
			option = "--resume="
		}
		if _, err := c.SessionManager.Create(ctx, s.Name, c.command(c.InitCommand, option, s.Conversation)); err != nil {
			c.Log.Warn("sessão não retomada", "sessao", s.Name, "erro", err)
			continue
		}
		s.opened = s.Conversation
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
