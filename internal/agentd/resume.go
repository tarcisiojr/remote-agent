package agentd

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"remote-agents/internal/claudecode"
	"remote-agents/internal/ids"
	"remote-agents/internal/protocol"
)

// ClaudeResume reabre, com a mesma conversa, as sessões do Claude Code que
// estavam abertas quando a sandbox parou.
//
// Só entram as sessões abertas com o comando padrão do Claude (InitCommand): as
// tarefas autônomas têm permissões próprias, e quem as continua é o control
// plane. As de outros agentes passam direto.
type ClaudeResume struct {
	SessionManager
	// InitCommand é o Claude Code das sessões: o do blueprint, com as opções
	// dele, ou só o executável quando o blueprint usa outro agente.
	InitCommand string
	// Default é o agente das sessões abertas sem comando, que pode não ser o
	// Claude; vazio, é InitCommand.
	Default string
	// StatePath guarda quais sessões estão abertas; fica num volume da sandbox.
	StatePath string
	// ConfigDir é a pasta do Claude Code, onde ficam as conversas.
	ConfigDir string
	// Current diz qual é a conversa atual de uma sessão; vazia se não se sabe.
	Current func(session string) string
	Log     *slog.Logger
	// Agents são os agentes cadastrados desta sandbox: a sessão de um deles volta
	// com a instalação e o login dele.
	Agents []protocol.SessionAgent
	// MovedFrom, quando a plataforma trocou de sandbox e pediu que o agentd
	// continuasse, é a sandbox anterior: a conversa mais recente volta na sessão
	// em que estava, já com o aviso da troca. Só na primeira vez.
	MovedFrom string

	mu    sync.Mutex
	known []savedSession
}

// savedSession não guarda o comando nem os caminhos do agente, só o id dele: o agente consegue escrever neste arquivo,
// e um comando vindo dele abriria um shell para quem abrisse a sessão.
type savedSession struct {
	Name         string `json:"name"`
	Conversation string `json:"conversation"`
	Agent        string `json:"agent,omitempty"`
}

var conversationPattern = regexp.MustCompile(`^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)

// resumable informa se o comando é o agente do blueprint, com ou sem prompt.
func (c *ClaudeResume) resumable(command string) bool {
	return claudecode.WithoutPrompt(command) == strings.TrimSpace(c.InitCommand)
}

// Create abre a sessão com uma conversa de id conhecido, para poder retomá-la.
func (c *ClaudeResume) Create(ctx context.Context, name, command string, agent *protocol.SessionAgent) (string, error) {
	if command == "" {
		command = cmp.Or(c.Default, c.InitCommand)
	}
	if !c.resumable(command) {
		return c.SessionManager.Create(ctx, name, command, agent)
	}
	conversation := ids.UUID()
	name, err := c.SessionManager.Create(ctx, name, claudecode.WithOption(command, claudecode.NewConversation(conversation)), agent)
	if err == nil {
		c.mu.Lock()
		defer c.mu.Unlock()
		saved := savedSession{Name: name, Conversation: conversation}
		if agent != nil {
			saved.Agent = agent.ID
		}
		c.known = append(c.known, saved)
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
	saved = validSessions(saved)
	moved := c.takeMove()
	latest := c.latest(saved)
	for _, s := range saved {
		// Sem nenhuma mensagem, a conversa não chegou a ser gravada.
		option := claudecode.NewConversation(s.Conversation)
		if c.transcript(s.Conversation) != "" {
			option = claudecode.Resume(s.Conversation)
		}
		command := claudecode.WithOption(c.InitCommand, option)
		if moved && s.Conversation == latest {
			command = claudecode.WithPrompt(command, c.movedPrompt())
		}
		if _, err := c.SessionManager.Create(ctx, s.Name, command, c.agent(s.Agent)); err != nil {
			c.Log.Warn("sessão não retomada", "sessao", s.Name, "erro", err)
			continue
		}
		c.known = append(c.known, s)
	}
	if moved && latest == "" {
		c.continueLatest(ctx)
	}
	c.save()
}

// agent é o agente cadastrado com o id; nil para os da plataforma e para o que
// não é desta sandbox (o arquivo pode ter sido mexido).
func (c *ClaudeResume) agent(id string) *protocol.SessionAgent {
	for _, a := range c.Agents {
		if a.ID == id {
			return &a
		}
	}
	return nil
}

// validSessions descarta o que não pode ter vindo do agentd: o arquivo fica num
// volume em que o agente escreve.
func validSessions(saved []savedSession) []savedSession {
	valid := []savedSession{}
	for _, s := range saved[:min(len(saved), protocol.MaxSessionsReport)] {
		if protocol.ValidID(s.Name) && conversationPattern.MatchString(s.Conversation) {
			valid = append(valid, s)
		}
	}
	return valid
}

// transcript é o arquivo da conversa; vazio se ela não foi gravada.
func (c *ClaudeResume) transcript(conversation string) string {
	files, _ := filepath.Glob(filepath.Join(c.ConfigDir, "projects", "*", conversation+".jsonl"))
	if len(files) == 0 {
		return ""
	}
	return files[0]
}

// latest é a conversa gravada mais recentemente entre as sessões guardadas: a
// do agente que pediu a troca.
func (c *ClaudeResume) latest(saved []savedSession) string {
	var newest string
	var when time.Time
	for _, s := range saved {
		info, err := os.Stat(c.transcript(s.Conversation))
		if err == nil && info.ModTime().After(when) {
			newest, when = s.Conversation, info.ModTime()
		}
	}
	return newest
}

// takeMove diz se esta é a primeira partida depois da troca e marca que não é
// mais: a variável da troca fica na sandbox, e o aviso não pode se repetir.
func (c *ClaudeResume) takeMove() bool {
	if c.MovedFrom == "" || !protocol.ValidID(c.MovedFrom) {
		return false
	}
	marker := filepath.Join(filepath.Dir(c.StatePath), "trocada-de-"+c.MovedFrom)
	if _, err := os.Stat(marker); err == nil {
		return false
	}
	if err := os.WriteFile(marker, nil, 0o600); err != nil {
		c.Log.Warn("não foi possível marcar a troca de sandbox", "erro", err)
	}
	return true
}

// continueLatest abre uma sessão com a conversa mais recente da pasta, quando
// nenhuma sessão guardada a tinha (ex.: o agente rodava fora delas).
func (c *ClaudeResume) continueLatest(ctx context.Context) {
	command := claudecode.WithPrompt(claudecode.WithOption(c.InitCommand, claudecode.Continue), c.movedPrompt())
	if _, err := c.SessionManager.Create(ctx, "continua", command, nil); err != nil {
		c.Log.Warn("conversa não continuada depois da troca", "erro", err)
	}
}

func (c *ClaudeResume) movedPrompt() string {
	return "Você está numa sandbox nova, com mais recursos, no lugar de " + c.MovedFrom +
		". O workspace e esta conversa vieram junto. Confira o que estava em andamento e siga de onde parou."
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
