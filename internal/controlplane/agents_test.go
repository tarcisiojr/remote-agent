package controlplane_test

import (
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/provider"
)

func TestAdministradorHomologaOsAgentes(t *testing.T) {
	ctx := context.Background()
	e := cptest.Setup(t, nil, nil)
	admin := e.Admin

	agents, err := e.Svc.Agents(ctx)
	if err != nil || len(agents) != 2 || !agents[0].Enabled || !agents[0].Default || !agents[1].Enabled {
		t.Fatalf("instalação: todos homologados, Claude padrão: %+v %v", agents, err)
	}
	if hosts, _ := e.Svc.AgentHosts(ctx); len(hosts) != 5 {
		t.Fatalf("destinos dos dois: %v", hosts)
	}

	onlyOpenCode := &cp.AgentSettings{Enabled: []string{"opencode"}, Default: "opencode"}
	if err := e.Svc.SetAgents(ctx, e.Ana, onlyOpenCode); !errors.Is(err, cp.ErrForbidden) {
		t.Fatalf("só o administrador: %v", err)
	}
	for name, bad := range map[string]cp.AgentSettings{
		"nenhum":           {Default: "claude"},
		"desconhecido":     {Enabled: []string{"aider"}, Default: "aider"},
		"repetido":         {Enabled: []string{"claude", "claude"}, Default: "claude"},
		"padrão desligado": {Enabled: []string{"claude"}, Default: "opencode"},
	} {
		if err := e.Svc.SetAgents(ctx, admin, &bad); !errors.Is(err, cp.ErrInvalidInput) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := e.Svc.SetAgents(ctx, admin, onlyOpenCode); err != nil {
		t.Fatal(err)
	}
	agents, _ = e.Svc.Agents(ctx)
	if agents[0].Enabled || !agents[1].Enabled || !agents[1].Default {
		t.Fatalf("só o OpenCode: %+v", agents)
	}
	if hosts, _ := e.Svc.AgentHosts(ctx); len(hosts) != 2 || hosts[0] != "opencode.ai" {
		t.Fatalf("só os destinos do OpenCode: %v", hosts)
	}

	sb := cptest.RunningSandbox(t, e)
	if cmd, err := e.Svc.SessionCommand(ctx, sb, "", ""); err != nil || cmd != "opencode" {
		t.Fatalf("o Claude do blueprint desligado cai no padrão: %q %v", cmd, err)
	}
	if _, err := e.Svc.SessionCommand(ctx, sb, "", "claude"); !errors.Is(err, cp.ErrInvalidInput) {
		t.Fatalf("agente desligado não abre: %v", err)
	}

	if err := e.Svc.SetAgents(ctx, admin, nil); err != nil {
		t.Fatal(err)
	}
	if cmd, _ := e.Svc.SessionCommand(ctx, sb, "bg-e7be4f3b", ""); cmd != "claude attach e7be4f3b" {
		t.Fatalf("de volta à instalação, o agente em segundo plano abre: %q", cmd)
	}
	if cmd, _ := e.Svc.SessionCommand(ctx, sb, "s2", "opencode"); cmd != "opencode" {
		t.Fatalf("escolha na sessão: %q", cmd)
	}
	var updates int
	audit, _ := e.Store.PageAudit(ctx, cp.PageQuery{Limit: 50})
	for _, a := range audit {
		if a.Action == "agents.update" {
			updates++
		}
	}
	if updates != 2 {
		t.Fatalf("auditoria: %d", updates)
	}
}

func TestAdministradorCadastraUmLauncher(t *testing.T) {
	ctx := context.Background()
	e := cptest.Setup(t, nil, nil)
	e.WithBuilder(e.Store, func(provider.BuildRequest, io.Writer) error { return nil })
	acme := cp.Agent{
		ID: "acme", Name: "  Acme   Launcher ", Args: []string{"acme", "launch", "claude", "--perfil=dev time"},
		Base: "claude", Prompt: cp.PromptNone, PromptFlag: "--ignorada",
		Hosts: []string{"https://LLM.acme.com.br/v1", "llm.acme.com.br"}, Env: []string{"ACME_TOKEN"},
		Install: "  RUN npm i -g @acme/cli@1.2  ",
	}
	if _, err := e.Svc.SaveAgent(ctx, e.Ana, acme, true); !errors.Is(err, cp.ErrForbidden) {
		t.Fatalf("só o administrador: %v", err)
	}
	saved, err := e.Svc.SaveAgent(ctx, e.Admin, acme, true)
	if err != nil || saved.Name != "Acme Launcher" || saved.Command != "acme launch claude '--perfil=dev time'" ||
		saved.PromptFlag != "" || len(saved.Hosts) != 1 || saved.Hosts[0] != "llm.acme.com.br" ||
		saved.Install != "RUN npm i -g @acme/cli@1.2" || !saved.Custom || saved.UpdatedBy == "" {
		t.Fatalf("cadastro: %+v %v", saved, err)
	}
	e.Svc.Wait() // a instalação termina antes das próximas mudanças
	if bare, err := e.Svc.SaveAgent(ctx, e.Admin, cp.Agent{ID: "bare", Name: "Bare", Args: []string{"bare"}, Prompt: cp.PromptNone}, true); err != nil ||
		bare.Env == nil || bare.Hosts == nil {
		t.Fatalf("listas vazias, não nulas: %+v %v", bare, err)
	}
	_ = e.Svc.DeleteAgent(ctx, e.Admin, "bare")
	agents, _ := e.Svc.Agents(ctx)
	if len(agents) != 3 || agents[2].ID != "acme" || agents[2].Enabled {
		t.Fatalf("nasce fora da homologação: %+v", agents)
	}

	for name, c := range map[string]struct {
		change func(*cp.Agent)
		create bool
		want   error
	}{
		"id inválido":           {func(a *cp.Agent) { a.ID = "Acme!" }, true, cp.ErrInvalidInput},
		"id repetido":           {func(a *cp.Agent) {}, true, cp.ErrConflict},
		"id de um embutido":     {func(a *cp.Agent) { a.ID = "claude" }, false, cp.ErrForbidden},
		"inexistente":           {func(a *cp.Agent) { a.ID = "nada" }, false, cp.ErrNotFound},
		"sem nome":              {func(a *cp.Agent) { a.Name = " " }, false, cp.ErrInvalidInput},
		"sem executável":        {func(a *cp.Agent) { a.Args = nil }, false, cp.ErrInvalidInput},
		"caminho no executável": {func(a *cp.Agent) { a.Args = []string{"/bin/sh"} }, false, cp.ErrInvalidInput},
		"shell no executável":   {func(a *cp.Agent) { a.Args = []string{"acme;bash"} }, false, cp.ErrInvalidInput},
		"opção escondida":       {func(a *cp.Agent) { a.Args = []string{"acme", "a\x1bb"} }, false, cp.ErrInvalidInput},
		"opção vazia":           {func(a *cp.Agent) { a.Args = []string{"acme", ""} }, false, cp.ErrInvalidInput},
		"base desconhecida":     {func(a *cp.Agent) { a.Base = "aider" }, false, cp.ErrInvalidInput},
		"prompt desconhecido":   {func(a *cp.Agent) { a.Prompt = "stdin" }, false, cp.ErrInvalidInput},
		"opção sem nome":        {func(a *cp.Agent) { a.Prompt, a.PromptFlag = cp.PromptOption, "prompt" }, false, cp.ErrInvalidInput},
		"destino inválido":      {func(a *cp.Agent) { a.Hosts = []string{"com.br"} }, false, cp.ErrInvalidInput},
		"destinos demais":       {func(a *cp.Agent) { a.Hosts = make([]string, 21) }, false, cp.ErrInvalidInput},
		"variável inválida":     {func(a *cp.Agent) { a.Env = []string{"acme-token"} }, false, cp.ErrInvalidInput},
		"variáveis demais":      {func(a *cp.Agent) { a.Env = make([]string, 21) }, false, cp.ErrInvalidInput},
		"instalação grande":     {func(a *cp.Agent) { a.Install = strings.Repeat("x", 8001) }, false, cp.ErrInvalidInput},
		"comando de outro":      {func(a *cp.Agent) { a.Args = []string{"opencode"} }, false, cp.ErrInvalidInput},
	} {
		bad := acme
		c.change(&bad)
		if _, err := e.Svc.SaveAgent(ctx, e.Admin, bad, c.create); !errors.Is(err, c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}

	acme.Prompt, acme.PromptFlag = cp.PromptOption, "--prompt"
	if saved, err := e.Svc.SaveAgent(ctx, e.Admin, acme, false); err != nil || saved.PromptFlag != "--prompt" {
		t.Fatalf("alterar: %+v %v", saved, err)
	}
	if err := e.Svc.SetAgents(ctx, e.Admin, &cp.AgentSettings{Enabled: []string{"claude", "acme"}, Default: "acme"}); err != nil {
		t.Fatal(err)
	}
	if hosts, _ := e.Svc.AgentHosts(ctx); !slices.Contains(hosts, "llm.acme.com.br") {
		t.Fatalf("os destinos dele entram na rede: %v", hosts)
	}
	sb := cptest.RunningSandbox(t, e)
	if cmd, err := e.Svc.SessionCommand(ctx, sb, "s2", "acme"); err != nil || !strings.HasPrefix(cmd, "acme launch claude") {
		t.Fatalf("sessão com o launcher: %q %v", cmd, err)
	}

	if err := e.Svc.DeleteAgent(ctx, e.Ana, "acme"); !errors.Is(err, cp.ErrForbidden) {
		t.Fatalf("só o administrador apaga: %v", err)
	}
	if err := e.Svc.DeleteAgent(ctx, e.Admin, "acme"); !errors.Is(err, cp.ErrConflict) {
		t.Fatalf("o padrão não sai: %v", err)
	}
	if err := e.Svc.DeleteAgent(ctx, e.Admin, "opencode"); !errors.Is(err, cp.ErrForbidden) {
		t.Fatalf("embutido não sai: %v", err)
	}
	_ = e.Svc.SetAgents(ctx, e.Admin, &cp.AgentSettings{Enabled: []string{"claude", "acme"}, Default: "claude"})
	if err := e.Svc.DeleteAgent(ctx, e.Admin, "acme"); err != nil {
		t.Fatal(err)
	}
	agents, _ = e.Svc.Agents(ctx)
	if len(agents) != 2 {
		t.Fatalf("apagado: %+v", agents)
	}
	if err := e.Svc.SetAgents(ctx, e.Admin, &cp.AgentSettings{Enabled: []string{"claude"}, Default: "claude"}); err != nil {
		t.Fatalf("saiu também da homologação: %v", err)
	}
}
