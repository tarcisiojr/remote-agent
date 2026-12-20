package agentd

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"remote-agents/internal/protocol"
)

// approvalGrace evita alertar sobre um pedido que se resolve sozinho: o modo
// automático também o emite antes de recusar.
const approvalGrace = 2 * time.Second

// ClaudeHooks acompanha as sessões do Claude Code pelos hooks dele: se esperam
// uma decisão, se terminaram e qual é a conversa atual.
//
// Os arquivos ficam ao alcance do agente: tudo que vem deles é conferido, e eles
// nunca viram comando.
type ClaudeHooks struct {
	SessionManager
	// InitCommand é o agente das sessões abertas sem comando.
	InitCommand string
	// Dir recebe o estado das sessões; é esvaziado por Reset.
	Dir string
	// Agentd é o executável chamado pelos hooks.
	Agentd string
	Log    *slog.Logger

	mu       sync.Mutex
	files    map[string]string // arquivo de estado, por sessão
	answered map[string]time.Time
}

// Reset apaga o estado da execução anterior.
func (c *ClaudeHooks) Reset() {
	if err := errors.Join(os.RemoveAll(c.Dir), os.MkdirAll(c.Dir, 0o700)); err != nil {
		c.Log.Warn("sem avisos das sessões", "erro", err)
	}
}

func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// withHooks acrescenta os hooks ao comando. Um --settings do blueprint não pode
// ser trocado pelo nosso, e "attach" liga a um agente já aberto.
func (c *ClaudeHooks) withHooks(command string) (hooked, file string) {
	fields := strings.Fields(command)
	if len(fields) == 0 || fields[0] != "claude" || len(fields) > 1 && fields[1] == "attach" || strings.Contains(command, "--settings") {
		return command, ""
	}
	file = filepath.Join(c.Dir, newConversation())
	hooks := map[string]any{}
	for event, matcher := range hookEvents {
		hooks[event] = []any{map[string]any{"matcher": matcher, "hooks": []any{
			map[string]any{"type": "command", "command": quote(c.Agentd) + " hook " + quote(file), "timeout": 5},
		}}}
	}
	options := map[string]any{"hooks": hooks}
	if autonomous(command) {
		options["skipDangerousModePermissionPrompt"] = true
		options["enableAllProjectMcpServers"] = true
	}
	settings, _ := json.Marshal(options) // só textos: não falha
	if err := os.WriteFile(file+".json", settings, 0o600); err != nil {
		c.Log.Warn("sessão sem avisos", "erro", err)
		return command, ""
	}
	return withOption(command, quote("--settings="+file+".json")), file
}

// autonomous diz se quem abriu a sessão dispensou as aprovações. O Claude Code
// ainda pararia em dois avisos, à espera de uma pessoa: o do próprio modo, que
// pede um ambiente isolado como a sandbox, e o dos servidores MCP do
// repositório, que não fazem nada que o agente já não possa fazer. O prompt vem
// entre aspas, no fim, e não conta.
func autonomous(command string) bool {
	options, _, _ := strings.Cut(command, "'")
	return strings.Contains(strings.Join(strings.Fields(options), " "), "--permission-mode bypassPermissions")
}

// Create abre a sessão com os hooks que avisam a plataforma.
func (c *ClaudeHooks) Create(ctx context.Context, name, command string) (string, error) {
	if command == "" {
		command = c.InitCommand
	}
	command, file := c.withHooks(command)
	name, err := c.SessionManager.Create(ctx, name, command)
	if err != nil || file == "" {
		return name, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.files == nil {
		c.files, c.answered = map[string]string{}, map[string]time.Time{}
	}
	c.files[name] = file
	return name, nil
}

// List acrescenta os alertas e esquece as sessões que terminaram.
func (c *ClaudeHooks) List(ctx context.Context) ([]protocol.SessionInfo, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	sessions, err := c.SessionManager.List(ctx)
	// Na parada da sandbox a lista pode vir incompleta.
	if err != nil || ctx.Err() != nil {
		return sessions, err
	}
	open := map[string]bool{}
	for i, s := range sessions {
		open[s.Name] = true
		if file := c.files[s.Name]; file != "" {
			sessions[i].Alert = readHookState(file).alert(c.answered[s.Name], time.Now())
		}
	}
	for name, file := range c.files {
		if !open[name] {
			_ = os.Remove(file)
			_ = os.Remove(file + ".json")
			delete(c.files, name)
			delete(c.answered, name)
		}
	}
	return sessions, nil
}

// alert escolhe o que mostrar: a espera mais antiga ou o fim do turno.
func (s hookState) alert(answered, now time.Time) *protocol.SessionAlert {
	var oldest *notice
	for _, n := range s.Pending {
		if n.Kind == protocol.AlertApproval && now.Sub(n.At) < approvalGrace {
			continue
		}
		if oldest == nil || n.At.Before(oldest.At) {
			oldest = &n
		}
	}
	if oldest == nil {
		oldest = s.Finished
	}
	if oldest == nil || !protocol.ValidAlertKind(oldest.Kind) || !oldest.At.After(answered) {
		return nil
	}
	return &protocol.SessionAlert{Kind: oldest.Kind, Text: cleanTitle(oldest.Text), At: oldest.At}
}

// Input registra o que a pessoa digitou numa sessão. Uma tecla responde ao que
// estava esperando; o Claude Code só avisa depois que a ferramenta termina.
func (c *ClaudeHooks) Input(name string, data []byte) {
	// Setas, rolagem e respostas automáticas do terminal começam com ESC.
	if len(data) == 0 || data[0] == 0x1b && len(data) > 1 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.files[name] != "" {
		c.answered[name] = time.Now()
	}
}

// Conversation devolve a conversa atual da sessão, que muda com /clear e
// /resume; vazia se não se sabe.
func (c *ClaudeHooks) Conversation(name string) string {
	c.mu.Lock()
	file := c.files[name]
	c.mu.Unlock()
	if file == "" {
		return ""
	}
	if id := readHookState(file).Conversation; conversationPattern.MatchString(id) {
		return id
	}
	return ""
}
