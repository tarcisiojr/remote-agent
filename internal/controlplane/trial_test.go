package controlplane_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/relayclient"
	"remote-agents/internal/protocol"
)

const trialRepo = "https://gitlab.example.com/acme/api"

func trialSetup(t *testing.T) cptest.Env {
	t.Helper()
	return cptest.Setup(t, nil, cptest.Secrets{
		Vars:   map[string]string{"NPM_TOKEN": "segredo"},
		GitLab: &cptest.Credential{BaseURL: "https://gitlab.example.com", Token: "glpat"},
	})
}

func startTrial(t *testing.T, e cptest.Env, run string) cp.Sandbox {
	t.Helper()
	bp := cptest.Builtin[0]
	bp.Checks = []string{"npm test"}
	sb, err := e.Svc.StartTrial(context.Background(), cp.Trial{RunID: run, User: e.Ana, Blueprint: bp, RepoURL: trialRepo, Branch: "dev"})
	if err != nil {
		t.Fatal(err)
	}
	return cptest.WaitState(t, e, sb.ID, cp.StateRunning)
}

func TestSandboxDeTesteNaoLevaNadaDePessoal(t *testing.T) {
	e := trialSetup(t)
	sb := startTrial(t, e, "run-1")
	spec := e.Prov.Specs[0]
	if spec.Env["AGENTD_TRIAL"] != "true" || spec.Env["AGENTD_CHECKS"] != `["npm test"]` || spec.Env["AGENTD_REPO_BRANCH"] != "dev" || spec.Env["AGENTD_GIT_HOST"] != "gitlab.example.com" {
		t.Fatalf("ambiente do teste: %v", spec.Env)
	}
	if spec.LoginVolume != "" {
		t.Error("o login dos agentes não pode ir para o teste")
	}
	for name, value := range spec.Env {
		if name == "NPM_TOKEN" || strings.Contains(value, "segredo") || strings.Contains(value, e.Ana.Email) || strings.HasPrefix(name, "AGENTD_CONTEXT") {
			t.Errorf("%s não deveria estar no teste", name)
		}
	}
	if !sb.Trial() || sb.TrialRun() != "run-1" || sb.ConnectionID == "" || sb.SaveWIP {
		t.Errorf("sandbox: %+v", sb)
	}
	common := cptest.RunningSandbox(t, e)
	if common.Trial() || e.Prov.Specs[1].Env["AGENTD_TRIAL"] != "" || e.Prov.Specs[1].Env["NPM_TOKEN"] != "segredo" || e.Prov.Specs[1].LoginVolume == "" {
		t.Error("fora do teste, nada muda")
	}
}

func TestNinguemEntraNaSandboxDeTeste(t *testing.T) {
	ctx, e := context.Background(), trialSetup(t)
	sb := startTrial(t, e, "run-1")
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
		t.Errorf("as ferramentas da plataforma a recusam: %v", err)
	}
	if access, err := e.Svc.AgentGit(ctx, sb.ID); err != nil || !access.ReadOnly || access.Token == "" {
		t.Errorf("o git dela só lê: %+v %v", access, err)
	}
}

func TestSandboxDeTesteSoUsaAVagaQueSobra(t *testing.T) {
	ctx, e := context.Background(), trialSetup(t)
	setLimits(t, e, func(l *cp.Limits) { l.SandboxesPerUser, l.RunningPerUser = 10, 3 })
	first := startTrial(t, e, "run-1")
	common := cptest.RunningSandbox(t, e)
	_, err := e.Svc.StartTrial(ctx, cp.Trial{RunID: "run-2", User: e.Ana, Blueprint: cptest.Builtin[0]})
	if !cp.NoRoom(err) {
		t.Fatalf("com uma ligada e um teste, não sobra vaga: %v", err)
	}
	// A pessoa liga mais duas: o teste sai, e nunca fica suspenso.
	cptest.RunningSandbox(t, e)
	cptest.RunningSandbox(t, e)
	e.Svc.Wait()
	if _, err := e.Store.GetSandbox(ctx, first.ID); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("a de teste deveria ter sido apagada: %v", err)
	}
	if sb, err := e.Store.GetSandbox(ctx, common.ID); err != nil || sb.State != cp.StateRunning {
		t.Fatalf("as da pessoa ficam: %+v %v", sb, err)
	}
}

func TestReservaDeGatilhoNaoPegaNemApagaOTeste(t *testing.T) {
	ctx, a := context.Background(), cptest.SetupAuto(t, cptest.Accounts{})
	sb, err := a.Svc.StartTrial(ctx, cp.Trial{RunID: "run-1", User: a.Ana, Blueprint: cptest.Builtin[0]})
	if err != nil {
		t.Fatal(err)
	}
	cptest.WaitState(t, a.Env, sb.ID, cp.StateRunning)
	if err := a.Auto.KeepWarm(ctx); err != nil {
		t.Fatal(err)
	}
	a.Svc.Wait()
	if _, err := a.Store.GetSandbox(ctx, sb.ID); err != nil {
		t.Fatalf("a rotina das reservas não pode apagar o teste: %v", err)
	}
	if _, err := a.Store.ClaimWarmSandbox(ctx, "run-1", sb.Blueprint, "", 0); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("uma tarefa não pode pegar o teste: %v", err)
	}
}

func TestQuemNaoPodeEmprestarNaoTesta(t *testing.T) {
	ctx, e := context.Background(), trialSetup(t)
	e.Team(t, "api", map[*cp.User]cp.TeamRole{&e.Ana: cp.TeamMaintainer})
	ofTeam := cptest.Builtin[0]
	ofTeam.TeamID, ofTeam.Private = "api", true
	auditor := e.Person(t, "Caio", cp.RoleAuditor)
	for name, c := range map[string]struct {
		trial cp.Trial
		want  error
	}{
		"auditor":            {cp.Trial{User: auditor, Blueprint: cptest.Builtin[0]}, cp.ErrForbidden},
		"fora do time":       {cp.Trial{User: e.Bia, Blueprint: ofTeam}, cp.ErrForbidden},
		"repositório":        {cp.Trial{User: e.Ana, Blueprint: ofTeam, RepoURL: "file:///etc"}, cp.ErrInvalidInput},
		"branch":             {cp.Trial{User: e.Ana, Blueprint: ofTeam, RepoURL: trialRepo, Branch: "--upload-pack=x"}, cp.ErrInvalidInput},
		"conta desconhecida": {cp.Trial{User: e.Ana, Blueprint: ofTeam, RepoURL: trialRepo, ConnectionID: "cn-outra"}, nil},
	} {
		_, err := e.Svc.StartTrial(ctx, c.trial)
		if err == nil || c.want != nil && !errors.Is(err, c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// Quem administra edita o do time sem fazer parte dele: a sandbox é só dela.
	shared := ofTeam
	shared.Private = false
	sb, err := e.Svc.StartTrial(ctx, cp.Trial{RunID: "r", User: e.Admin, Blueprint: shared})
	if err != nil || sb.TeamID != "" || sb.OriginTeam != "api" {
		t.Fatalf("administração: %+v %v", sb, err)
	}
	e.Svc.Wait()
}

type trialRelay struct {
	result protocol.Trial
	err    error
	paths  []string
}

func (r *trialRelay) Workspace(_ context.Context, _, path string, out any) error {
	r.paths = append(r.paths, path)
	if r.err != nil {
		return r.err
	}
	data, _ := json.Marshal(r.result)
	return json.Unmarshal(data, out)
}

func TestResultadoDoTeste(t *testing.T) {
	ctx, e := context.Background(), trialSetup(t)
	relay := &trialRelay{result: protocol.Trial{Done: true, Passed: true}}
	e.Svc.UseWorkspace(relay)
	sb := startTrial(t, e, "run-1")
	if _, ready, err := e.Svc.TrialResult(ctx, sb.ID); ready || err != nil {
		t.Fatalf("sem conexão: %v %v", ready, err)
	}
	e.Build(cp.Config{SandboxImage: "img:dev"}, e.Store, e.Prov, cptest.LiveAll{Store: e.Store}, nil)
	e.Svc.UseWorkspace(relay)
	if got, ready, err := e.Svc.TrialResult(ctx, sb.ID); !ready || err != nil || !got.Passed || !slices.Equal(relay.paths, []string{protocol.TrialPath}) {
		t.Fatalf("resultado: %+v %v %v %v", got, ready, err, relay.paths)
	}
	relay.err = &relayclient.StatusError{Status: 404, Code: "session_not_found"}
	if _, _, err := e.Svc.TrialResult(ctx, sb.ID); !errors.Is(err, cp.ErrTrialUnsupported) {
		t.Fatalf("agentd antigo: %v", err)
	}
	relay.err = &relayclient.StatusError{Status: 404, Code: "sandbox_not_found"}
	if _, ready, err := e.Svc.TrialResult(ctx, sb.ID); err == nil || ready || errors.Is(err, cp.ErrTrialUnsupported) {
		t.Fatalf("caiu no meio: %v %v", ready, err)
	}
}

func TestApagarASandboxDeTeste(t *testing.T) {
	ctx, e := context.Background(), trialSetup(t)
	sb := startTrial(t, e, "run-1")
	cptest.RunningSandbox(t, e)
	list, err := e.Svc.Trials(ctx)
	if err != nil || len(list) != 1 || list[0].ID != sb.ID {
		t.Fatalf("testes: %+v %v", list, err)
	}
	for range 2 { // a segunda já não acha nada
		if err := e.Svc.DropLocked(ctx, list[0]); err != nil {
			t.Fatal(err)
		}
		e.Svc.Wait()
	}
	if list, err := e.Svc.Trials(ctx); err != nil || len(list) != 0 {
		t.Fatalf("sobrou: %+v %v", list, err)
	}
	if err := e.Svc.DropLocked(ctx, cp.Sandbox{State: cp.StateProvisioning}); err != nil {
		t.Fatalf("a que ainda sobe fica para depois: %v", err)
	}
}
