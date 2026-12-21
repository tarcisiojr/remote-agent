package controlplane

import (
	"context"
	"errors"
	"testing"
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
		if err != nil || got != c.want {
			t.Errorf("%s: %q %v; quero %q", name, got, err, c.want)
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
	ctx := context.Background()
	svc := &Service{store: agentStore{custom: []Agent{launcher}}}
	for command, want := range map[string]string{
		"claude":              "claude $'faça o deploy\\n'",
		"claude --model opus": "claude --model opus $'faça o deploy\\n'",
		"opencode":            "opencode --prompt $'faça o deploy\\n'",
		"acme launch claude":  "acme launch claude",
		"desconhecido --x":    "desconhecido --x $'faça o deploy\\n'",
	} {
		if got, err := svc.AgentWithPrompt(ctx, command, "faça o deploy\n"); err != nil || got != want {
			t.Errorf("%q: %s %v", command, got, err)
		}
	}
	broken := &Service{store: agentStore{customErr: errors.New("banco fora")}}
	if _, err := broken.AgentWithPrompt(ctx, "claude", "x"); err == nil {
		t.Error("sem o catálogo, não monta")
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
		if got, err := svc.sessionAgentCommand(ctx, Blueprint{SessionInit: "claude"}, agent); err != nil || got != want {
			t.Errorf("%q: %s %v", agent, got, err)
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
