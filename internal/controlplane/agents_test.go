package controlplane_test

import (
	"context"
	"errors"
	"testing"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/cptest"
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
