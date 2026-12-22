package agentd

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode"

	"remote-agents/internal/claudecode"
	"remote-agents/internal/protocol"
)

const (
	backgroundRefresh = 10 * time.Second
	backgroundTimeout = 10 * time.Second
)

// ClaudeBackground soma às sessões do tmux as que o Claude Code mantém em
// segundo plano (claude --bg), que de outro modo ficariam invisíveis.
//
// Elas aparecem como "bg-<id>". Para abrir uma, o control plane cria uma
// sessão com esse nome que roda "claude attach <id>".
type ClaudeBackground struct {
	SessionManager
	Log *slog.Logger
	// Claude executa o CLI e Active diz se vale a pena chamá-lo; nil usa os
	// reais. Cada chamada carrega o CLI inteiro, daí o cuidado.
	Claude func(ctx context.Context, args ...string) ([]byte, error)
	Active func() bool

	mu     sync.Mutex
	cached []protocol.SessionInfo
	at     time.Time
}

type claudeAgent struct {
	ID        string `json:"id"`
	Kind      string `json:"kind"`
	Name      string `json:"name"`
	Status    string `json:"status"`
	StartedAt int64  `json:"startedAt"`
}

// List devolve as sessões do tmux e as em segundo plano que não estão abertas.
func (c *ClaudeBackground) List(ctx context.Context) ([]protocol.SessionInfo, error) {
	sessions, err := c.SessionManager.List(ctx)
	if err != nil {
		return nil, err
	}
	for _, bg := range c.background(ctx) {
		opened := false
		for i := range sessions {
			if sessions[i].Name == bg.Name {
				sessions[i].Title, opened = bg.Title, true
			}
		}
		if !opened && len(sessions) < protocol.MaxSessionsReport {
			sessions = append(sessions, bg)
		}
	}
	return sessions, nil
}

// Kill encerra a sessão; nas de segundo plano, também o agente por trás dela.
func (c *ClaudeBackground) Kill(ctx context.Context, name string) error {
	id, ok := protocol.BackgroundID(name)
	if !ok {
		return c.SessionManager.Kill(ctx, name)
	}
	if _, err := c.claude(ctx, "stop", id); err != nil {
		return fmt.Errorf("encerrando a sessão em segundo plano: %w", err)
	}
	c.mu.Lock()
	c.at = time.Time{}
	c.mu.Unlock()
	// O "claude attach" pode já ter saído sozinho com o fim do agente.
	_ = c.SessionManager.Kill(ctx, name)
	return nil
}

// background consulta o Claude Code no máximo a cada backgroundRefresh. Uma
// falha mantém a última lista: as sessões do tmux não dependem dela.
func (c *ClaudeBackground) background(ctx context.Context) []protocol.SessionInfo {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.active() {
		c.cached = nil
		return nil
	}
	if time.Since(c.at) < backgroundRefresh {
		return c.cached
	}
	c.at = time.Now()
	ctx, cancel := context.WithTimeout(ctx, backgroundTimeout)
	defer cancel()
	out, err := c.claude(ctx, "agents", "--json")
	var agents []claudeAgent
	if err == nil {
		err = json.Unmarshal(out, &agents)
	}
	if err != nil {
		c.Log.Warn("sessões em segundo plano não listadas", "erro", err)
		return c.cached
	}
	c.cached = c.toSessions(agents)
	return c.cached
}

func (c *ClaudeBackground) toSessions(agents []claudeAgent) []protocol.SessionInfo {
	previous := map[string]time.Time{}
	for _, s := range c.cached {
		previous[s.Name] = s.LastActivity
	}
	var out []protocol.SessionInfo
	for _, a := range agents {
		name := protocol.BackgroundPrefix + a.ID
		if _, ok := protocol.BackgroundID(name); a.Kind != "background" || !ok {
			continue
		}
		started := time.UnixMilli(a.StartedAt).UTC()
		last, seen := previous[name]
		if !seen {
			last = started
		}
		if a.Status == "busy" {
			last = c.at.UTC()
		}
		out = append(out, protocol.SessionInfo{
			Name: name, Title: cleanTitle(a.Name), Background: true,
			CreatedAt: started, LastActivity: last, Busy: a.Status == "busy", Preview: []string{},
		})
	}
	return out
}

// cleanTitle tira caracteres de controle e limita o título, escrito pelo agente.
func cleanTitle(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, s)
	if r := []rune(s); len(r) > protocol.MaxTitleLength {
		s = string(r[:protocol.MaxTitleLength])
	}
	return strings.TrimSpace(s)
}

func (c *ClaudeBackground) active() bool {
	if c.Active != nil {
		return c.Active()
	}
	return claudeDaemonRunning("/proc")
}

func (c *ClaudeBackground) claude(ctx context.Context, args ...string) ([]byte, error) {
	if c.Claude != nil {
		return c.Claude(ctx, args...)
	}
	return exec.CommandContext(ctx, claudecode.Binary, args...).Output()
}

// claudeDaemonRunning procura o supervisor que o Claude Code só inicia quando
// há sessões em segundo plano ("claude daemon run").
func claudeDaemonRunning(proc string) bool {
	files, _ := filepath.Glob(filepath.Join(proc, "[0-9]*", "cmdline"))
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			continue // o processo terminou durante a busca
		}
		args := strings.Split(string(data), "\x00")
		if len(args) > 2 && filepath.Base(args[0]) == claudecode.Binary && args[1] == "daemon" && args[2] == "run" {
			return true
		}
	}
	return false
}
