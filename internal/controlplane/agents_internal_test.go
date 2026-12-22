package controlplane

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"
)

// agentStore só responde os agentes homologados e os cadastrados.
type agentStore struct {
	ServiceStore
	settings  *AgentSettings
	custom    []Agent
	err       error
	customErr error
}

func (a agentStore) AgentSettings(context.Context) (*AgentSettings, error) { return a.settings, a.err }
func (a agentStore) CustomAgents(context.Context) ([]Agent, error)         { return a.custom, a.customErr }

func TestComandoDaSessaoSegueOAgenteEscolhido(t *testing.T) {
	ctx := context.Background()
	only := func(def string, ids ...string) *Service {
		return &Service{store: agentStore{settings: &AgentSettings{Enabled: ids, Default: def}}}
	}
	all := &Service{store: agentStore{}}
	claudeOpus := Blueprint{SessionInit: "claude --model opus"}
	for name, c := range map[string]struct {
		svc   *Service
		bp    Blueprint
		agent string
		want  string
	}{
		"sem escolha, o do blueprint com as opções":   {all, claudeOpus, "", "claude --model opus"},
		"o mesmo do blueprint mantém as opções":       {all, claudeOpus, "claude", "claude --model opus"},
		"outro agente, sem as opções do blueprint":    {all, claudeOpus, "opencode", "opencode"},
		"blueprint sem agente usa o padrão":           {all, Blueprint{}, "", "claude"},
		"padrão escolhido pelo administrador":         {only("opencode", "opencode", "claude"), Blueprint{}, "", "opencode"},
		"agente do blueprint desligado cai no padrão": {only("opencode", "opencode"), claudeOpus, "", "opencode"},
	} {
		got, err := c.svc.sessionAgentCommand(ctx, c.bp, c.agent)
		if err != nil || got.Command != c.want {
			t.Errorf("%s: %+v %v; quero %q", name, got, err, c.want)
		}
	}
	for name, c := range map[string]struct {
		svc   *Service
		agent string
	}{
		"agente desconhecido":   {all, "aider"},
		"agente não homologado": {only("claude", "claude"), "opencode"},
	} {
		if _, err := c.svc.sessionAgentCommand(ctx, Blueprint{}, c.agent); !errors.Is(err, ErrInvalidInput) {
			t.Errorf("%s: %v", name, err)
		}
	}
	broken := &Service{store: agentStore{err: errors.New("banco fora")}}
	if _, err := broken.sessionAgentCommand(ctx, Blueprint{}, ""); err == nil {
		t.Error("sem ler a homologação, não abre a sessão")
	}
}

// A cópia vem antes do original na lista, que é por nome.
func TestCopiaNaoTomaOLugarDoOriginalNoBlueprint(t *testing.T) {
	now := time.Now()
	agent := func(id, name string, created time.Time) Agent {
		return Agent{ID: id, Name: name, Args: []string{"acme"}, Command: "acme", Custom: true, CreatedAt: created,
			Login: []string{"acme", "login"}}
	}
	original := agent("acme", "Acme", time.Time{}) // de antes de a data existir
	older, copied := agent("acme-producao", "Acme produção", now), agent("acme-homologacao", "Acme homologação", now.Add(time.Hour))
	fromClaude := Agent{ID: "a-claude", Name: "A Claude", Args: []string{"claude"}, Command: "claude", Base: "claude", Custom: true, CreatedAt: now}
	bp := Blueprint{SessionInit: "acme --modo rápido"}
	for name, c := range map[string]struct {
		custom    []Agent
		enabled   []string
		def       string
		bp        Blueprint
		agent     string
		want      string
		command   string
		ambiguous bool
	}{
		"cópia fora da homologação":           {[]Agent{older, copied}, []string{"claude", older.ID}, "claude", bp, "", older.ID, bp.SessionInit, false},
		"original é o padrão":                 {[]Agent{older, copied}, []string{older.ID, copied.ID}, older.ID, bp, "", older.ID, bp.SessionInit, true},
		"cópia é o padrão":                    {[]Agent{older, copied}, []string{older.ID, copied.ID}, copied.ID, bp, "", copied.ID, bp.SessionInit, true},
		"nenhum é o padrão":                   {[]Agent{older, copied}, []string{"claude", older.ID, copied.ID}, "claude", bp, "", older.ID, bp.SessionInit, true},
		"original sem data":                   {[]Agent{original, older}, []string{"claude", original.ID, older.ID}, "claude", bp, "", original.ID, bp.SessionInit, true},
		"só a cópia homologada":               {[]Agent{older, copied}, []string{"claude", copied.ID}, "claude", bp, "", copied.ID, bp.SessionInit, true},
		"cópia escolhida, original desligado": {[]Agent{older, copied}, []string{"claude", copied.ID}, "claude", Blueprint{}, copied.ID, copied.ID, "acme", true},
		"login dela, original desligado":      {[]Agent{older, copied}, []string{"claude", copied.ID}, "claude", Blueprint{}, copied.ID + "-login", copied.ID + "-login", "acme login", true},
		"original escolhido, cópia desligada": {[]Agent{older, copied}, []string{"claude", older.ID}, "claude", Blueprint{}, older.ID, older.ID, "acme", false},
		"cópia do Claude, ele desligado":      {[]Agent{fromClaude}, []string{fromClaude.ID}, fromClaude.ID, Blueprint{}, "", fromClaude.ID, `claude --mcp-config="$AGENTD_MCP_CONFIG"`, true},
		"nenhum homologado":                   {[]Agent{older, copied}, []string{"claude"}, "claude", bp, "", "claude", "claude", false},
		"escolhido leva as opções":            {[]Agent{older, copied}, []string{"claude", older.ID, copied.ID}, "claude", bp, older.ID, older.ID, bp.SessionInit, true},
		"a cópia também":                      {[]Agent{older, copied}, []string{"claude", older.ID, copied.ID}, "claude", bp, copied.ID, copied.ID, bp.SessionInit, true},
		"login de dois iguais":                {[]Agent{older, copied}, []string{older.ID, copied.ID}, older.ID, bp, copied.ID + "-login", copied.ID + "-login", "acme login", true},
		"agente da plataforma":                {[]Agent{fromClaude}, []string{"opencode", "claude", fromClaude.ID}, "opencode", Blueprint{SessionInit: "claude --model opus"}, "", "claude", "claude --model opus", true},
		"cópia dele fala com a plataforma": {[]Agent{fromClaude}, []string{"opencode", "claude", fromClaude.ID}, "opencode", Blueprint{SessionInit: "claude --model opus"},
			fromClaude.ID, fromClaude.ID, `claude --model opus --mcp-config="$AGENTD_MCP_CONFIG"`, true},
	} {
		svc := &Service{store: agentStore{custom: c.custom, settings: &AgentSettings{Enabled: c.enabled, Default: c.def}}}
		got, err := svc.sessionAgentCommand(context.Background(), c.bp, c.agent)
		if err != nil || got.agent.ID != c.want || got.Command != c.command || got.Ambiguous != c.ambiguous {
			t.Errorf("%s: %s %q ambíguo=%v %v; quero %s %q", name, got.agent.ID, got.Command, got.Ambiguous, err, c.want, c.command)
		}
	}
}

func TestSoComandoExatoDeAgenteEntraNoBlueprint(t *testing.T) {
	for command, want := range map[string]bool{
		"claude": true, "opencode": true,
		"claude && bash": false, "claude --model opus": false, " claude": false, "bash": false, "": false,
	} {
		if KnownAgentCommand(command) != want {
			t.Errorf("%q: %v", command, !want)
		}
	}
}

// launcher é um agente cadastrado: um launcher da empresa que abre o Claude Code.
var launcher = Agent{
	ID: "acme", Name: "Acme", Args: []string{"acme", "launch", "claude"}, Command: "acme launch claude",
	Base: "claude", Prompt: PromptNone, Custom: true,
}

func TestPromptNoFormatoDeCadaAgente(t *testing.T) {
	catalog := append(slices.Clone(builtinAgents), launcher)
	for command, want := range map[string]string{
		"claude":              "claude $'faça o deploy\\n'",
		"claude --model opus": "claude --model opus $'faça o deploy\\n'",
		"opencode":            "opencode --prompt $'faça o deploy\\n'",
		"acme launch claude":  "acme launch claude",
		"desconhecido --x":    "desconhecido --x $'faça o deploy\\n'",
	} {
		var a Agent
		if found := agentsOfCommand(catalog, command); len(found) > 0 {
			a = found[0]
		}
		if got := withPrompt(a, command, "faça o deploy\n"); got != want {
			t.Errorf("%q: %s", command, got)
		}
	}
}

func TestLauncherRecebeAConfiguracaoDaPlataforma(t *testing.T) {
	ctx := context.Background()
	svc := &Service{store: agentStore{
		custom:   []Agent{launcher, {ID: "solo", Args: []string{"solo"}, Command: "solo", Custom: true}},
		settings: &AgentSettings{Enabled: []string{"acme", "solo"}, Default: "acme"},
	}}
	for agent, want := range map[string]string{
		"":     `acme launch claude --mcp-config="$AGENTD_MCP_CONFIG"`,
		"solo": "solo",
	} {
		if got, err := svc.sessionAgentCommand(ctx, Blueprint{SessionInit: "claude"}, agent); err != nil || got.Command != want {
			t.Errorf("%q: %+v %v", agent, got, err)
		}
	}
	broken := &Service{store: agentStore{customErr: errors.New("banco fora")}}
	if _, err := broken.sessionAgentCommand(ctx, Blueprint{}, ""); err == nil {
		t.Error("sem o catálogo, não abre")
	}
}

func TestComandoComAspasSoOndePrecisa(t *testing.T) {
	if got := commandLine([]string{"acme", "--model=x/y", "a b", "it's"}); got != `acme --model=x/y 'a b' 'it'\''s'` {
		t.Fatal(got)
	}
}
