package controlplane_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/automation"
	"remote-agents/internal/controlplane/blueprints"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/storetest"
)

func runningSandbox(t *testing.T, a cptest.AutoEnv) cp.Sandbox {
	t.Helper()
	sb, err := a.Svc.CreateSandbox(context.Background(), a.Ana, cp.CreateSandboxRequest{Blueprint: "linux-claude"})
	if err != nil {
		t.Fatal(err)
	}
	return cptest.WaitState(t, a.Env, sb.ID, cp.StateRunning)
}

func TestFalhaDoBancoChegaAQuemPediu(t *testing.T) {
	ctx := context.Background()
	a, db := cptest.SetupFaulty(t, nil)
	sb := cptest.RunningSandbox(t, a.Env)
	saved, err := a.Blueprints.Save(ctx, a.Ana, sb.ID, blueprints.SaveRequest{Name: "Base"})
	if err != nil {
		t.Fatal(err)
	}
	tr, _ := cptest.NewTrigger(t, a)
	issue := automation.IssueInput{Project: "g/p", IID: 1, Author: "ana"}
	save := func() error {
		_, err := a.Blueprints.Save(ctx, a.Ana, sb.ID, blueprints.SaveRequest{Name: "Outra"})
		return err
	}
	create := func() error {
		_, err := a.Svc.CreateSandbox(ctx, a.Ana, cp.CreateSandboxRequest{Blueprint: "linux-claude"})
		return err
	}
	start := func() error { _, err := a.Auto.StartIssueTask(ctx, tr, issue); return err }
	for _, c := range []struct {
		method string
		op     func() error
	}{
		{"ListBlueprints", create},
		{"CreateSandbox", create},
		{"ListSandboxes", func() error { _, err := a.Svc.List(ctx, a.Ana); return err }},
		{"ListSandboxes", func() error { return a.Svc.Reconcile(ctx) }},
		{"UpdateSandbox", func() error { _, err := a.Svc.Suspend(ctx, a.Ana, sb.ID); return err }},
		{"UpdateSandbox", func() error { return a.Svc.Delete(ctx, a.Ana, sb.ID) }},
		{"ListBlueprints", func() error { _, err := a.Svc.AgentCommand(ctx, sb); return err }},
		{"ListBlueprints", save},
		{"CreateBlueprint", save},
		{"ListBlueprints", func() error { return a.Blueprints.Delete(ctx, a.Ana, saved.ID) }},
		{"ListSandboxes", func() error { return a.Blueprints.Delete(ctx, a.Ana, saved.ID) }},
		{"ListTriggers", func() error { return a.Blueprints.Delete(ctx, a.Ana, saved.ID) }},
		{"DeleteBlueprint", func() error { return a.Blueprints.Delete(ctx, a.Ana, saved.ID) }},
		{"GetSandbox", func() error { _, err := a.Svc.SuspendIdle(ctx, time.Nanosecond); return err }},
		{"CreateTrigger", func() error {
			_, _, err := a.Auto.CreateTrigger(ctx, a.Ana, automation.CreateTriggerRequest{RepoURL: "https://gitlab.com/g/p", Blueprint: "linux-claude"})
			return err
		}},
		{"SetTriggerUsers", func() error {
			_, err := a.Auto.UpdateTrigger(ctx, a.Ana, tr.ID, automation.TriggerPatch{AllowedUsers: new([]string)})
			return err
		}},
		{"SetTriggerInstructions", func() error {
			_, err := a.Auto.UpdateTrigger(ctx, a.Ana, tr.ID, automation.TriggerPatch{Instructions: new("x")})
			return err
		}},
		{"DeleteTrigger", func() error { return a.Auto.DeleteTrigger(ctx, a.Ana, tr.ID) }},
		{"GetUser", start},
		{"CreateTask", start},
	} {
		db.Fail(c.method)
		if err := c.op(); !errors.Is(err, storetest.ErrInjected) {
			t.Errorf("%s: a falha deveria chegar a quem pediu: %v", c.method, err)
		}
		db.Fail()
		a.Svc.Wait()
	}
	// O volume do blueprint que não foi registrado não pode ficar órfão.
	last := a.Prov.Calls[len(a.Prov.Calls)-1]
	if !strings.HasPrefix(last, "delvol ra-tpl-snap-") {
		t.Fatalf("última chamada ao provider: %s", last)
	}
	if got, _ := a.Store.GetSandbox(ctx, sb.ID); got.State != cp.StateRunning {
		t.Fatalf("a sandbox não deveria ter mudado: %s", got.State)
	}

	// Uma auditoria que falha é registrada no log, mas não derruba a operação.
	db.Fail("AppendAudit")
	if err := create(); err != nil {
		t.Fatal(err)
	}
	a.Svc.Wait()
}

func TestRetomarSandboxQueNuncaExistiu(t *testing.T) {
	ctx := context.Background()
	a, db := cptest.SetupFaulty(t, nil)
	a.Prov.Fail["create"] = errors.New("sem recursos")
	sb, _ := a.Svc.CreateSandbox(ctx, a.Ana, cp.CreateSandboxRequest{Blueprint: "linux-claude"})
	cptest.WaitState(t, a.Env, sb.ID, cp.StateFailed)
	db.Fail("GetUser")
	if _, err := a.Svc.Resume(ctx, a.Ana, sb.ID); !errors.Is(err, storetest.ErrInjected) {
		t.Fatalf("sem saber quem é a dona, não retoma: %v", err)
	}
	for _, method := range []string{"ListBlueprints", ""} {
		db.Fail(method)
		if _, err := a.Svc.Resume(ctx, a.Ana, sb.ID); err != nil {
			t.Fatal(err)
		}
		if got := cptest.WaitState(t, a.Env, sb.ID, cp.StateFailed); got.LastError == "" {
			t.Errorf("%s: o motivo da falha deveria aparecer", method)
		}
	}
}

// gitlabError falha só ao ler a credencial do GitLab.
type gitlabError struct{ cptest.Secrets }

func (gitlabError) Account(_ context.Context, provider, _ string) (cp.GitCredential, string, bool, error) {
	if provider != cp.ProviderGitLab {
		return cp.GitCredential{}, "", false, nil
	}
	return cp.GitCredential{}, "", false, errors.New("cofre trancado")
}

func TestCredencialIlegivelNaoCriaSandbox(t *testing.T) {
	a, _ := cptest.SetupFaulty(t, gitlabError{})
	sb, _ := a.Svc.CreateSandbox(context.Background(), a.Ana, cp.CreateSandboxRequest{Blueprint: "linux-claude", RepoURL: "https://gitlab.com/a/b"})
	if got := cptest.WaitState(t, a.Env, sb.ID, cp.StateFailed); !strings.Contains(got.LastError, "cofre trancado") {
		t.Fatalf("erro: %q", got.LastError)
	}
}

// githubError falha só ao ler a credencial do GitHub.
type githubError struct{ cptest.Secrets }

func (githubError) Account(_ context.Context, provider, _ string) (cp.GitCredential, string, bool, error) {
	if provider != cp.ProviderGitHub {
		return cp.GitCredential{}, "", false, nil
	}
	return cp.GitCredential{}, "", false, errors.New("cofre trancado")
}

func TestCredencialDoGitHubIlegivelNaoCriaSandbox(t *testing.T) {
	a, _ := cptest.SetupFaulty(t, githubError{})
	sb, _ := a.Svc.CreateSandbox(context.Background(), a.Ana, cp.CreateSandboxRequest{Blueprint: "linux-claude", RepoURL: "https://github.com/a/b"})
	if got := cptest.WaitState(t, a.Env, sb.ID, cp.StateFailed); !strings.Contains(got.LastError, "credencial do GitHub") {
		t.Fatalf("erro: %q", got.LastError)
	}
}

func TestParadaQueFalhaNaoImpedeApagar(t *testing.T) {
	ctx := context.Background()
	a, db := cptest.SetupFaulty(t, nil)
	sb := cptest.RunningSandbox(t, a.Env)
	a.Prov.Fail["stop"] = errors.New("não respondeu")
	db.Fail("DeleteSandbox")
	if err := a.Svc.Delete(ctx, a.Ana, sb.ID); err != nil {
		t.Fatal(err)
	}
	cptest.WaitState(t, a.Env, sb.ID, cp.StateDeleting)
	// Ao reiniciar, a remoção interrompida é concluída.
	db.Fail()
	if err := a.Svc.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Store.GetSandbox(ctx, sb.ID); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("a sandbox deveria ter sido apagada: %v", err)
	}
}

func TestAgentesComOBancoFora(t *testing.T) {
	ctx := context.Background()
	a, db := cptest.SetupFaulty(t, nil)
	acme := cp.Agent{ID: "acme", Name: "Acme", Args: []string{"acme"}, Prompt: cp.PromptArgument}
	all := &cp.AgentSettings{Enabled: []string{"claude", "acme"}, Default: "claude"}
	for _, c := range []struct {
		method string
		call   func() error
	}{
		{"AgentSettings", func() error { _, err := a.Svc.Agents(ctx); return err }},
		{"CustomAgents", func() error { _, err := a.Svc.Agents(ctx); return err }},
		{"AgentSettings", func() error { _, err := a.Svc.AgentHosts(ctx); return err }},
		{"CustomAgents", func() error { return a.Svc.SetAgents(ctx, a.Admin, all) }},
		{"SetAgentSettings", func() error { return a.Svc.SetAgents(ctx, a.Admin, nil) }},
		{"CustomAgents", func() error { _, err := a.Svc.SaveAgent(ctx, a.Admin, acme, true); return err }},
		{"SaveCustomAgent", func() error { _, err := a.Svc.SaveAgent(ctx, a.Admin, acme, true); return err }},
		{"CustomAgents", func() error { return a.Svc.DeleteAgent(ctx, a.Admin, "acme") }},
	} {
		db.Fail(c.method)
		if err := c.call(); err == nil {
			t.Errorf("%s: deveria falhar", c.method)
		}
		db.Fail()
	}
	if _, err := a.Svc.SaveAgent(ctx, a.Admin, acme, true); err != nil {
		t.Fatal(err)
	}
	if err := a.Svc.SetAgents(ctx, a.Admin, all); err != nil {
		t.Fatal(err)
	}
	for _, method := range []string{"AgentSettings", "SetAgentSettings", "DeleteCustomAgent"} {
		db.Fail(method)
		if err := a.Svc.DeleteAgent(ctx, a.Admin, "acme"); err == nil {
			t.Errorf("apagar com %s fora: deveria falhar", method)
		}
		db.Fail()
	}
}
