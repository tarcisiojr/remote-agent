package controlplane

import (
	"context"
	"errors"
	"testing"
)

// agentStore só responde os agentes homologados.
type agentStore struct {
	ServiceStore
	settings *AgentSettings
	err      error
}

func (a agentStore) AgentSettings(context.Context) (*AgentSettings, error) { return a.settings, a.err }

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

func TestPromptNoFormatoDeCadaAgente(t *testing.T) {
	for command, want := range map[string]string{
		"claude":              "claude $'faça o deploy\\n'",
		"claude --model opus": "claude --model opus $'faça o deploy\\n'",
		"opencode":            "opencode --prompt $'faça o deploy\\n'",
	} {
		if got := WithAgentPrompt(command, "faça o deploy\n"); got != want {
			t.Errorf("%q: %s", command, got)
		}
	}
}
