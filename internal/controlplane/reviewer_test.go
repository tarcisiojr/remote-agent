package controlplane_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/cptest"
)

func startReviewer(t *testing.T, e cptest.Env, id string, fork bool) (cp.Sandbox, error) {
	t.Helper()
	sb, err := e.Svc.StartReviewer(context.Background(), e.Ana, cp.ReviewerRequest{
		ReviewID: id, Title: "Revisão", Blueprint: "linux-claude", RepoURL: trialRepo, Branch: "main", Fork: fork,
	})
	if err != nil {
		return sb, err
	}
	return cptest.WaitState(t, e, sb.ID, cp.StateRunning), nil
}

func TestSandboxDoRevisorSoLe(t *testing.T) {
	ctx, e := context.Background(), trialSetup(t)
	sb, err := startReviewer(t, e, "rev-1", false)
	if err != nil {
		t.Fatal(err)
	}
	spec := e.Prov.Specs[0]
	for name, value := range spec.Env {
		if name == "NPM_TOKEN" || strings.Contains(value, "segredo") || strings.Contains(value, "glpat") || strings.Contains(value, e.Ana.Email) || strings.HasPrefix(name, "AGENTD_GIT_NAME") {
			t.Errorf("%s não deveria estar na revisão", name)
		}
	}
	if !strings.Contains(spec.Env["AGENTD_CONTEXT"], "Siga o guia") || spec.Env["AGENTD_REPO_BRANCH"] != "main" || spec.LoginVolume == "" {
		t.Errorf("ambiente: %v %q", spec.Env, spec.LoginVolume)
	}
	if !sb.Reviewer() || sb.ReviewID() != "rev-1" || !sb.Locked() || sb.Trial() || sb.SaveWIP || sb.NetworkLimit == nil || len(sb.NetworkLimit) != 0 {
		t.Errorf("sandbox: %+v", sb)
	}
	for _, user := range []cp.User{e.Ana, e.Bia, e.Admin} {
		for _, action := range []cp.Action{cp.ViewSandbox, cp.OpenSandbox, cp.DeleteSandbox, cp.PreviewSandbox, cp.ReadWorkspace} {
			if _, err := e.Svc.Get(ctx, user, action, sb.ID); !errors.Is(err, cp.ErrNotFound) {
				t.Errorf("%s com %s: %v", user.Name, action, err)
			}
		}
	}
	if list, err := e.Svc.List(ctx, e.Ana); err != nil || len(list) != 0 {
		t.Errorf("a lista não a mostra: %v %v", list, err)
	}
	if _, _, err := e.Svc.AgentSandbox(ctx, sb.ID); !errors.Is(err, cp.ErrForbidden) {
		t.Errorf("as outras ferramentas a recusam: %v", err)
	}
	if access, err := e.Svc.AgentGit(ctx, sb.ID); err != nil || !access.ReadOnly {
		t.Errorf("o git dela só lê: %+v %v", access, err)
	}
	if got, err := e.Svc.ReviewingSandbox(ctx, sb.ID); err != nil || got.ID != sb.ID {
		t.Errorf("ReviewingSandbox: %v %v", got, err)
	}
	common := cptest.RunningSandbox(t, e)
	if _, err := e.Svc.ReviewingSandbox(ctx, common.ID); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("a comum não revisa: %v", err)
	}
	if access, err := e.Svc.AgentGit(ctx, common.ID); err == nil && access.ReadOnly {
		t.Error("fora da revisão, nada muda")
	}
}

func TestRevisaoDeForkNaoLevaLogin(t *testing.T) {
	ctx, e := context.Background(), trialSetup(t)
	if _, err := startReviewer(t, e, "rev-1", true); !errors.Is(err, cp.ErrForkLogin) || len(e.Prov.Specs) != 0 {
		t.Fatalf("agente que precisa de login: %v", err)
	}
	if err := e.Store.SetOrganization(ctx, cp.Organization{Name: "Acme", Policy: cp.TeamPolicy{Review: cp.ReviewRules{ForkLogin: new(true)}}}); err != nil {
		t.Fatal(err)
	}
	sb, err := startReviewer(t, e, "rev-1", true)
	if err != nil || sb.ReviewID() != "rev-1" || e.Prov.Specs[0].LoginVolume == "" {
		t.Fatalf("a organização deixou: %+v %v", sb, err)
	}
	// A regra volta a fechar com a revisão na fila: a sandbox seguinte nasce sem o login.
	if err := e.Store.SetOrganization(ctx, cp.Organization{Name: "Acme"}); err != nil {
		t.Fatal(err)
	}
	if _, err := startReviewer(t, e, "rev-2", true); !errors.Is(err, cp.ErrForkLogin) {
		t.Errorf("%v", err)
	}
}

// Só as chaves que o cadastro do agente declara chegam à revisão, e nunca à de um fork
// sem a organização deixar.
func TestChavesDoAgenteNaRevisao(t *testing.T) {
	ctx := context.Background()
	e := cptest.Setup(t, nil, cptest.Secrets{
		Vars:   map[string]string{"NPM_TOKEN": "segredo", "MODEL_KEY": "chave"},
		GitLab: &cptest.Credential{BaseURL: "https://gitlab.example.com", Token: "glpat"},
	})
	relay := &envRelay{}
	e.Svc.UseEnv(relay)
	if _, err := e.Svc.SaveAgent(ctx, e.Admin, cp.Agent{ID: "robo", Name: "Robô", Args: []string{"robo"}, Prompt: cp.PromptArgument, Env: []string{"MODEL_KEY"}}, true); err != nil {
		t.Fatal(err)
	}
	if err := e.Svc.SetAgents(ctx, e.Admin, &cp.AgentSettings{Enabled: []string{"claude", "robo"}, Default: "claude"}); err != nil {
		t.Fatal(err)
	}
	command := func(id string, fork bool) (cp.Sandbox, error) {
		sb, err := e.Svc.StartReviewer(ctx, e.Ana, cp.ReviewerRequest{ReviewID: id, Title: "R", Blueprint: "linux-claude", Agent: "robo", RepoURL: trialRepo, Branch: "main", Fork: fork})
		if err != nil {
			return sb, err
		}
		cptest.WaitState(t, e, sb.ID, cp.StateRunning)
		_, err = e.Svc.ReviewCommand(ctx, e.Ana, sb, cp.TaskCommandRequest{Agent: "robo", PermissionMode: "bypassPermissions", Prompt: "revise"})
		return sb, err
	}
	sb, err := command("rev-1", false)
	if err != nil || len(relay.got) != 1 || relay.got[0] != sb.ID+" set MODEL_KEY=chave" {
		t.Fatalf("%q %v", relay.got, err)
	}
	if n := e.Svc.PushEnv(ctx, e.Ana, "NPM_TOKEN", new("novo")); n != 0 || len(relay.got) != 1 {
		t.Errorf("a variável salva depois não chega à revisão: %d %q", n, relay.got)
	}
	if _, err := command("rev-2", true); !errors.Is(err, cp.ErrForkLogin) || len(relay.got) != 1 {
		t.Errorf("fork: %v %q", err, relay.got)
	}
	relay.fail = "-"
	if err := e.Store.SetOrganization(ctx, cp.Organization{Name: "Acme", Policy: cp.TeamPolicy{Review: cp.ReviewRules{ForkLogin: new(true)}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := command("rev-3", true); err != nil || len(relay.got) != 2 {
		t.Errorf("a organização deixou: %v %q", err, relay.got)
	}
}

// O agente que não precisa de login revisa o fork, e a pasta de login não vai junto.
func TestForkSemLoginNaoLevaAPasta(t *testing.T) {
	ctx, e := context.Background(), trialSetup(t)
	if _, err := e.Svc.SaveAgent(ctx, e.Admin, cp.Agent{ID: "livre", Name: "Livre", Args: []string{"livre"}, Prompt: cp.PromptArgument}, true); err != nil {
		t.Fatal(err)
	}
	if err := e.Svc.SetAgents(ctx, e.Admin, &cp.AgentSettings{Enabled: []string{"claude", "livre"}, Default: "claude"}); err != nil {
		t.Fatal(err)
	}
	for i, fork := range []bool{true, false} {
		sb, err := e.Svc.StartReviewer(ctx, e.Ana, cp.ReviewerRequest{ReviewID: fmt.Sprint("rev-", i), Title: "R", Blueprint: "linux-claude", Agent: "livre", RepoURL: trialRepo, Branch: "main", Fork: fork})
		if err != nil {
			t.Fatal(err)
		}
		cptest.WaitState(t, e, sb.ID, cp.StateRunning)
		if got := e.Prov.Specs[i].LoginVolume; (got == "") != fork {
			t.Errorf("fork %t: pasta de login %q", fork, got)
		}
	}
}

// O revisor não usa o navegador nem o Docker do blueprint: não os recebe, e uma regra que os
// proíbe não impede a revisão.
func TestRevisorSemNavegadorNemDocker(t *testing.T) {
	ctx := context.Background()
	e, _, _ := browserEnv(t)
	if err := e.Store.CreateBlueprint(ctx, cp.Blueprint{ID: "tudo", Name: "Tudo", SessionInit: "claude", Browser: true, Docker: true, Setup: "make deps", Source: cp.BlueprintSnapshot}); err != nil {
		t.Fatal(err)
	}
	for i, allowed := range []bool{true, false} {
		if err := e.Store.SetOrganization(ctx, cp.Organization{Name: "Acme", Policy: cp.TeamPolicy{Sandbox: cp.SandboxRules{Browser: &allowed, Docker: &allowed}}}); err != nil {
			t.Fatal(err)
		}
		sb, err := e.Svc.StartReviewer(ctx, e.Ana, cp.ReviewerRequest{ReviewID: fmt.Sprint("rev-", i), Title: "R", Blueprint: "tudo", RepoURL: trialRepo, Branch: "main"})
		if err != nil {
			t.Fatalf("permitido=%v: %v", allowed, err)
		}
		cptest.WaitState(t, e, sb.ID, cp.StateRunning)
		spec := e.Prov.Specs[i]
		if sb.Browser || *sb.Docker || spec.Browser != "" || spec.Docker || spec.Env["AGENTD_SETUP"] != "" {
			t.Errorf("permitido=%v: %+v %+v", allowed, sb, spec)
		}
		if e.Svc.AgentHasBrowser(ctx, sb.ID) {
			t.Error("o agente não recebe as ferramentas do navegador")
		}
	}
}
