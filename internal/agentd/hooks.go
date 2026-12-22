package agentd

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"remote-agents/internal/claudecode"
	"remote-agents/internal/ids"
	"remote-agents/internal/protocol"
	"remote-agents/internal/shell"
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
	lines    map[string]*lineState
	replied  map[string]time.Time // a tecla com que a pessoa respondeu a um menu
}

// Reset apaga o estado da execução anterior. Os diários de atividade ficam:
// a pessoa revisa o que o agente fez mesmo depois de a sandbox voltar.
func (c *ClaudeHooks) Reset() {
	err := os.MkdirAll(c.Dir, 0o700)
	entries, _ := os.ReadDir(c.Dir)
	for _, e := range entries {
		if name := e.Name(); !strings.HasSuffix(name, ".log") && !strings.HasSuffix(name, ".log.1") {
			err = errors.Join(err, os.RemoveAll(filepath.Join(c.Dir, name)))
		}
	}
	if err != nil {
		c.Log.Warn("sem avisos das sessões", "erro", err)
	}
}

// withHooks acrescenta os hooks ao comando. Um --settings do blueprint não pode
// ser trocado pelo nosso, e "attach" liga a um agente já aberto.
func (c *ClaudeHooks) withHooks(command string) (hooked, file string) {
	if !claudecode.Starts(command) || strings.Contains(command, "--settings") {
		return command, ""
	}
	file = filepath.Join(c.Dir, ids.UUID())
	hooks := map[string]any{}
	for event, matcher := range hookEvents {
		hooks[event] = []any{map[string]any{"matcher": matcher, "hooks": []any{
			map[string]any{"type": "command", "command": shell.Quote(c.Agentd) + " hook " + shell.Quote(file), "timeout": 5},
		}}}
	}
	options := map[string]any{"hooks": hooks}
	// O Claude Code ainda pararia em dois avisos, à espera de uma pessoa: o do
	// próprio modo, que pede um ambiente isolado como a sandbox, e o dos servidores
	// MCP do repositório, que não fazem nada que o agente já não possa fazer.
	if claudecode.Autonomous(command) {
		options["skipDangerousModePermissionPrompt"] = true
		options["enableAllProjectMcpServers"] = true
	}
	settings, _ := json.Marshal(options) // só textos: não falha
	if err := os.WriteFile(file+".json", settings, 0o600); err != nil {
		c.Log.Warn("sessão sem avisos", "erro", err)
		return command, ""
	}
	return claudecode.WithOption(command, shell.Quote("--settings="+file+".json")), file
}

// Create abre a sessão com os hooks que avisam a plataforma.
func (c *ClaudeHooks) Create(ctx context.Context, name, command string, agent *protocol.SessionAgent) (string, error) {
	if command == "" {
		command = c.InitCommand
	}
	command, file := c.withHooks(command)
	name, err := c.SessionManager.Create(ctx, name, command, agent)
	if err != nil || file == "" {
		return name, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.files == nil {
		c.files, c.lines = map[string]string{}, map[string]*lineState{}
		c.answered, c.replied = map[string]time.Time{}, map[string]time.Time{}
	}
	c.files[name] = file
	return name, nil
}

// List acrescenta os alertas e esquece as sessões que terminaram.
func (c *ClaudeHooks) List(ctx context.Context) ([]protocol.SessionInfo, error) {
	c.mu.Lock()
	known := maps.Clone(c.files)
	c.mu.Unlock()
	// Fora da trava: cada tecla da pessoa passa por ela, e o tmux pode demorar.
	sessions, err := c.SessionManager.List(ctx)
	// Na parada da sandbox a lista pode vir incompleta.
	if err != nil || ctx.Err() != nil {
		return sessions, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	open := map[string]bool{}
	for i, s := range sessions {
		open[s.Name] = true
		if file := c.files[s.Name]; file != "" {
			state := readHookState(file)
			c.settled(s.Name, state)
			sessions[i].Alert = state.alert(c.answered[s.Name], time.Now())
			if !agentEnded(s.Preview) {
				sessions[i].Input = state.input(c.replied[s.Name])
			}
		}
	}
	for name, file := range known { // a aberta durante a lista não está em known
		if !open[name] && c.files[name] == file {
			_ = os.Remove(file)
			_ = os.Remove(file + ".json")
			delete(c.files, name)
			delete(c.lines, name)
			delete(c.answered, name)
			delete(c.replied, name)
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

// WaitingFor devolve as sessões que pediram a variável e ainda esperam por ela.
func (c *ClaudeHooks) WaitingFor(name string) []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []string
	for session, file := range c.files {
		if slices.Contains(readHookState(file).Wants, name) {
			out = append(out, session)
		}
	}
	slices.Sort(out)
	return out
}

// Input registra o que a pessoa digitou numa sessão. Uma tecla responde ao que
// estava esperando; o Claude Code só avisa depois que a ferramenta termina.
func (c *ClaudeHooks) Input(name string, data []byte) {
	c.noteDraft(name, data)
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

// Activity devolve o que os agentes fizeram nas sessões, do mais antigo ao
// mais novo, inclusive nas que já terminaram.
func (c *ClaudeHooks) Activity() []Activity {
	c.mu.Lock()
	sessions := map[string]string{}
	for name, file := range c.files {
		sessions[file] = name
	}
	c.mu.Unlock()
	return readJournals(c.Dir, func(file string) string { return sessions[file] })
}
