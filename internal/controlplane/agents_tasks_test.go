package controlplane_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/cptest"
)

const conversa = "3f2a7c1e-0000-4000-8000-000000000001"

func TestComandoDaTarefaPeloAgenteEscolhido(t *testing.T) {
	ctx := context.Background()
	e := cptest.Setup(t, nil, nil)
	for _, a := range []cp.Agent{
		{ID: "acme", Name: "Acme", Args: []string{"acme", "launch", "claude"}, Base: "claude", Prompt: cp.PromptNone},
		{ID: "mudo", Name: "Mudo", Args: []string{"mudo"}, Prompt: cp.PromptNone, Login: []string{"mudo", "login"}},
	} {
		if _, err := e.Svc.SaveAgent(ctx, e.Admin, a, true); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.Svc.SetAgents(ctx, e.Admin, &cp.AgentSettings{Enabled: []string{"claude", "opencode", "acme", "mudo"}, Default: "claude"}); err != nil {
		t.Fatal(err)
	}
	sb := cptest.RunningSandbox(t, e)

	for name, c := range map[string]struct {
		req  cp.TaskCommandRequest
		want string
	}{
		"padrão, conversa nova": {
			cp.TaskCommandRequest{PermissionMode: "bypassPermissions", Conversation: conversa, Prompt: "faça"},
			"claude --session-id=" + conversa + " --permission-mode bypassPermissions $'faça'",
		},
		"Claude retoma pelo id": {
			cp.TaskCommandRequest{Agent: "claude", PermissionMode: "default", Conversation: conversa, Resume: true, Prompt: "siga", Fresh: "contexto"},
			"claude --resume=" + conversa + " $'siga'",
		},
		"launcher do Claude": {
			cp.TaskCommandRequest{Agent: "acme", PermissionMode: "auto", Conversation: conversa, Prompt: "faça"},
			`acme launch claude --mcp-config="$AGENTD_MCP_CONFIG" --session-id=` + conversa + " --permission-mode auto $'faça'",
		},
		"OpenCode começa": {
			cp.TaskCommandRequest{Agent: "opencode", PermissionMode: "bypassPermissions", Conversation: conversa, Prompt: "faça", Fresh: "contexto"},
			"opencode --prompt $'faça'",
		},
		"OpenCode retoma com o contexto": {
			cp.TaskCommandRequest{Agent: "opencode", Conversation: conversa, Resume: true, Prompt: "siga", Fresh: "contexto e siga"},
			"opencode --prompt $'contexto e siga'",
		},
		"OpenCode sem contexto": {
			cp.TaskCommandRequest{Agent: "opencode", Resume: true, Prompt: "siga"},
			"opencode --prompt $'siga'",
		},
	} {
		if got, err := e.Svc.TaskCommand(ctx, sb, c.req); err != nil || got.Command != c.want {
			t.Errorf("%s:\n got %+v %v\nwant %q", name, got, err, c.want)
		}
	}
	for _, agent := range []string{"mudo", "nada"} {
		if _, err := e.Svc.TaskCommand(ctx, sb, cp.TaskCommandRequest{Agent: agent, Prompt: "faça"}); !errors.Is(err, cp.ErrInvalidInput) {
			t.Errorf("%s não executa tarefas: %v", agent, err)
		}
	}
}

func TestAgenteQueExecutaTarefas(t *testing.T) {
	ctx := context.Background()
	e := cptest.Setup(t, nil, nil)
	for _, a := range []cp.Agent{
		{ID: "acme", Name: "Acme", Args: []string{"acme", "launch", "claude"}, Base: "claude", Prompt: cp.PromptNone},
		{ID: "mudo", Name: "Mudo", Args: []string{"mudo"}, Prompt: cp.PromptNone, Login: []string{"mudo", "login"}},
		{ID: "fora", Name: "Fora", Args: []string{"fora"}, Prompt: cp.PromptArgument},
	} {
		if _, err := e.Svc.SaveAgent(ctx, e.Admin, a, true); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.Svc.SetAgents(ctx, e.Admin, &cp.AgentSettings{Enabled: []string{"claude", "opencode", "acme", "mudo"}, Default: "claude"}); err != nil {
		t.Fatal(err)
	}
	for _, ok := range []string{"", "claude", "opencode", "acme"} {
		if err := e.Svc.CheckTaskAgent(ctx, ok); err != nil {
			t.Errorf("%q executa tarefas: %v", ok, err)
		}
	}
	for _, bad := range []string{"fora", "nada", "mudo", "mudo-login"} {
		if err := e.Svc.CheckTaskAgent(ctx, bad); !errors.Is(err, cp.ErrInvalidInput) {
			t.Errorf("%q não executa tarefas: %v", bad, err)
		}
	}
}

func TestAgenteAbreSessaoComOutroAgente(t *testing.T) {
	ctx := context.Background()
	e := cptest.Setup(t, nil, nil)
	if _, err := e.Svc.SaveAgent(ctx, e.Admin, cp.Agent{ID: "mudo", Name: "Mudo", Args: []string{"mudo"}, Prompt: cp.PromptNone, Login: []string{"mudo", "login"}}, true); err != nil {
		t.Fatal(err)
	}
	if err := e.Svc.SetAgents(ctx, e.Admin, &cp.AgentSettings{Enabled: []string{"claude", "opencode", "mudo"}, Default: "claude"}); err != nil {
		t.Fatal(err)
	}
	sb := cptest.RunningSandbox(t, e)
	if cmd, _, err := e.Svc.AgentSessionCommand(ctx, sb.ID, "opencode", "revise os testes"); err != nil || cmd.Command != "opencode --prompt $'revise os testes'" {
		t.Fatalf("sessão com o OpenCode: %+v %v", cmd, err)
	}
	if cmd, _, err := e.Svc.AgentSessionCommand(ctx, sb.ID, "", ""); err != nil || cmd.Command != "claude" {
		t.Fatalf("sem escolha, o padrão: %+v %v", cmd, err)
	}
	for _, bad := range []string{"mudo-login", "aider"} {
		_, _, err := e.Svc.AgentSessionCommand(ctx, sb.ID, bad, "")
		if !errors.Is(err, cp.ErrInvalidInput) || !strings.Contains(err.Error(), "claude, opencode, mudo") {
			t.Errorf("%s: o erro lista os homologados: %v", bad, err)
		}
	}
}

func TestContinuaAConversaMaisRecente(t *testing.T) {
	ctx := context.Background()
	e := cptest.Setup(t, nil, nil)
	sb := cptest.RunningSandbox(t, e)
	if got, err := e.Svc.ContinueCommand(ctx, sb, "mudou"); err != nil || got.Command != "claude --continue $'mudou'" {
		t.Fatalf("Claude continua: %+v %v", got, err)
	}
	// Sem o Claude homologado, a sandbox usa o OpenCode, que não continua.
	if err := e.Svc.SetAgents(ctx, e.Admin, &cp.AgentSettings{Enabled: []string{"opencode"}, Default: "opencode"}); err != nil {
		t.Fatal(err)
	}
	if got, err := e.Svc.ContinueCommand(ctx, sb, "mudou"); err != nil || got.Command != "opencode --prompt $'mudou'" {
		t.Fatalf("OpenCode recebe o aviso numa conversa nova: %+v %v", got, err)
	}
	sb.Blueprint = "sem-agente"
	if _, err := e.Svc.ContinueCommand(ctx, sb, "mudou"); err == nil {
		t.Fatal("blueprint desconhecido deveria falhar")
	}
}
