package controlplane_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"remote-agents/internal/agenttoken"
	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/provider"
	"remote-agents/internal/protocol"
)

func TestCriarSandboxMontaOAmbiente(t *testing.T) {
	secrets := cptest.Secrets{
		Vars:   map[string]string{"NPM_TOKEN": "x", "AGENTD_TOKEN": "tentativa", "https_proxy": "y", "minusculo": "z"},
		GitLab: &cptest.Credential{BaseURL: "https://gitlab.empresa.com", Token: "glpat"},
	}
	e := cptest.Setup(t, nil, secrets)
	ctx := context.Background()
	sb, err := e.Svc.CreateSandbox(ctx, e.Ana, cp.CreateSandboxRequest{
		Blueprint: "linux-claude", RepoURL: "https://gitlab.empresa.com/grupo/api.git", Branch: "main",
	})
	if err != nil || sb.State != cp.StateProvisioning || !strings.HasPrefix(sb.ID, "sbx-") {
		t.Fatalf("CreateSandbox = %+v, %v", sb, err)
	}
	got := cptest.WaitState(t, e, sb.ID, cp.StateRunning)
	if got.ProviderRef != "ref-"+sb.ID {
		t.Fatalf("ref = %q", got.ProviderRef)
	}

	spec := e.Prov.Specs[0]
	if spec.Image != "img:dev" || spec.Network != "sbx-net" || spec.MemoryMB != 2048 || spec.CPUs != 2 {
		t.Fatalf("spec: %+v", spec)
	}
	if spec.LoginVolume != cp.LoginVolume(e.Ana.ID) || spec.HomeVolume != cp.HomeVolume(sb.ID) || spec.WorkspaceVolume != cp.WorkspaceVolume(sb.ID) {
		t.Fatalf("volumes: %+v", spec)
	}
	envs := spec.Env
	if c, err := (agenttoken.Keys{Current: cptest.Key}).Verify(envs["AGENTD_TOKEN"], time.Now()); err != nil || c.SandboxID != sb.ID {
		t.Fatalf("o token deveria ser desta sandbox: %q %v", c.SandboxID, err)
	}
	checks := map[string]string{
		"AGENTD_SANDBOX_ID": sb.ID, "AGENTD_SESSION_INIT": "claude", "AGENTD_REPO_URL": "https://gitlab.empresa.com/grupo/api.git",
		"AGENTD_RELAY_CA": "ca-pem", "AGENTD_REPO_BRANCH": "main", "AGENTD_GIT_EMAIL": "ana@x.com", "HTTPS_PROXY": "http://egress:3128",
		"NO_PROXY": "relay,localhost,127.0.0.1,egress", "GOPROXY": "http://egress:3128/go", "CLAUDE_CONFIG_DIR": "/home/dev/.agent-home/claude", "CLAUDE_SECURESTORAGE_CONFIG_DIR": "/home/dev/.agent-login/claude",
		"NPM_TOKEN": "x", "GITLAB_TOKEN": "", "AGENTD_GIT_HOST": "gitlab.empresa.com",
		"AGENTD_CONTEXT": "Siga o guia da empresa.\n\nUse pt-BR.\n\n" + cp.ResourcesContext(cptest.Builtin[0].Name, cp.ResourcesOf(cptest.Builtin[0])), "https_proxy": "http://egress:3128",
	}
	for k, want := range checks {
		if envs[k] != want {
			t.Errorf("%s = %q, esperado %q", k, envs[k], want)
		}
	}
	if _, ok := envs["minusculo"]; ok {
		t.Error("variável com nome inválido não deveria entrar")
	}
	audit, _ := e.Store.PageAudit(ctx, cp.PageQuery{Limit: 10})
	if len(audit) != 1 || audit[0].Action != "sandbox.create" || audit[0].Actor != "Ana" {
		t.Fatalf("auditoria: %+v", audit)
	}
}

func TestSandboxSoRecebeACredencialDoHostDoRepositorio(t *testing.T) {
	gitlab := &cptest.Credential{BaseURL: "https://gitlab.com", Token: "tok-gitlab"}
	github := &cptest.Credential{BaseURL: "https://github.com", Token: "tok-github"}
	enterprise := &cptest.Credential{BaseURL: "https://git.empresa.com:8443", Token: "tok-ghes"}
	own := map[string]string{"GITHUB_TOKEN": "do-usuario"}
	for name, c := range map[string]struct {
		secrets cptest.Secrets
		repo    string
		want    map[string]string // variáveis de credencial esperadas; as demais não podem existir
	}{
		"GitHub": {cptest.Secrets{GitLab: gitlab, GitHub: github}, "https://GitHub.com:443/a/b",
			map[string]string{"AGENTD_GIT_HOST": "github.com"}},
		"GitLab": {cptest.Secrets{GitLab: gitlab, GitHub: github}, "https://gitlab.com/a/b",
			map[string]string{"AGENTD_GIT_HOST": "gitlab.com"}},
		"Enterprise": {cptest.Secrets{Vars: own, GitLab: gitlab, GitHub: enterprise}, "https://git.empresa.com:8443/a/b",
			map[string]string{"GITHUB_TOKEN": "do-usuario", "AGENTD_GIT_HOST": "git.empresa.com:8443"}},
		"Enterprise em outra porta":  {cptest.Secrets{GitHub: enterprise}, "https://git.empresa.com/a/b", nil},
		"outro host":                 {cptest.Secrets{GitLab: gitlab, GitHub: github}, "https://bitbucket.org/a/b", nil},
		"host parecido":              {cptest.Secrets{GitLab: gitlab, GitHub: github}, "https://github.com.evil.com/a/b", nil},
		"GitHub sem conta do GitHub": {cptest.Secrets{GitLab: gitlab}, "https://github.com/a/b", nil},
		"GitLab sem conta do GitLab": {cptest.Secrets{GitHub: github}, "https://gitlab.com/a/b", nil},
		"variável própria é mantida": {cptest.Secrets{Vars: own, GitLab: gitlab}, "https://github.com/a/b", own},
		"variável própria com conexão": {cptest.Secrets{Vars: own, GitHub: github}, "https://github.com/a/b",
			map[string]string{"GITHUB_TOKEN": "do-usuario", "AGENTD_GIT_HOST": "github.com"}},
		"sem repositório": {cptest.Secrets{GitLab: gitlab, GitHub: github}, "", nil},
	} {
		t.Run(name, func(t *testing.T) {
			e := cptest.Setup(t, nil, c.secrets)
			sb, err := e.Svc.CreateSandbox(context.Background(), e.Ana, cp.CreateSandboxRequest{Blueprint: "linux-claude", RepoURL: c.repo})
			if err != nil {
				t.Fatal(err)
			}
			cptest.WaitState(t, e, sb.ID, cp.StateRunning)
			got := e.Prov.Specs[0].Env
			for _, k := range []string{"GITLAB_TOKEN", "GITLAB_HOST", "GITHUB_TOKEN", "GH_ENTERPRISE_TOKEN", "GH_HOST", "AGENTD_GIT_HOST", "AGENTD_GIT_TOKEN_ENV"} {
				if got[k] != c.want[k] {
					t.Errorf("%s = %q, esperado %q", k, got[k], c.want[k])
				}
			}
		})
	}
}

func TestWIPSoVaiAoRepositorioComAceite(t *testing.T) {
	for name, c := range map[string]struct {
		req  cp.CreateSandboxRequest
		want string
	}{
		"padrão":          {cp.CreateSandboxRequest{RepoURL: "https://github.com/a/b"}, ""},
		"com aceite":      {cp.CreateSandboxRequest{RepoURL: "https://github.com/a/b", SaveWIP: true}, "true"},
		"sem repositório": {cp.CreateSandboxRequest{SaveWIP: true}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			// A variável da plataforma não pode ser imitada pelas do usuário.
			e := cptest.Setup(t, nil, cptest.Secrets{Vars: map[string]string{"AGENTD_SAVE_WIP": "true"}})
			c.req.Blueprint = "linux-claude"
			sb, err := e.Svc.CreateSandbox(context.Background(), e.Ana, c.req)
			if err != nil {
				t.Fatal(err)
			}
			cptest.WaitState(t, e, sb.ID, cp.StateRunning)
			if got := e.Prov.Specs[0].Env["AGENTD_SAVE_WIP"]; got != c.want {
				t.Errorf("AGENTD_SAVE_WIP = %q, esperado %q", got, c.want)
			}
		})
	}
}

func TestCriarSandboxValidaEntrada(t *testing.T) {
	e := cptest.Setup(t, nil, nil)
	ctx := context.Background()
	bad := []cp.CreateSandboxRequest{
		{Blueprint: "nao-existe"},
		{Blueprint: "linux-claude", RepoURL: "http://gitlab.com/a/b"},
		{Blueprint: "linux-claude", RepoURL: "https://user:senha@gitlab.com/a/b"},
		{Blueprint: "linux-claude", RepoURL: "https://gitlab.com/sem-projeto"},
		{Blueprint: "linux-claude", Branch: "a..b"},
		{Blueprint: "linux-claude", Branch: "com espaço"},
	}
	for _, req := range bad {
		if _, err := e.Svc.CreateSandbox(ctx, e.Ana, req); !errors.Is(err, cp.ErrInvalidInput) {
			t.Errorf("%+v deveria ser recusado: %v", req, err)
		}
	}
}

func TestLimitePorUsuario(t *testing.T) {
	e := cptest.Setup(t, nil, nil)
	ctx := context.Background()
	for i := 0; i < 2; i++ {
		if _, err := e.Svc.CreateSandbox(ctx, e.Ana, cp.CreateSandboxRequest{Blueprint: "linux-claude"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.Svc.CreateSandbox(ctx, e.Ana, cp.CreateSandboxRequest{Blueprint: "linux-claude"}); !errors.Is(err, cp.ErrConflict) {
		t.Fatalf("terceira sandbox deveria passar do limite: %v", err)
	}
	e.Svc.Wait()
}

func TestFalhaNoProvisionamento(t *testing.T) {
	e := cptest.Setup(t, nil, nil)
	e.Prov.Fail["create"] = errors.New("sem espaço")
	sb, _ := e.Svc.CreateSandbox(context.Background(), e.Ana, cp.CreateSandboxRequest{Blueprint: "linux-claude"})
	got := cptest.WaitState(t, e, sb.ID, cp.StateFailed)
	if got.LastError != "sem espaço" {
		t.Fatalf("erro = %q", got.LastError)
	}
}

func TestFalhaAoLerSecrets(t *testing.T) {
	e := cptest.Setup(t, nil, cptest.Secrets{Err: errors.New("cofre fora do ar")})
	sb, _ := e.Svc.CreateSandbox(context.Background(), e.Ana, cp.CreateSandboxRequest{Blueprint: "linux-claude"})
	got := cptest.WaitState(t, e, sb.ID, cp.StateFailed)
	if !strings.Contains(got.LastError, "cofre fora do ar") {
		t.Fatalf("erro = %q", got.LastError)
	}
}

func TestSuspenderRetomarEApagar(t *testing.T) {
	e := cptest.Setup(t, nil, nil)
	ctx := context.Background()
	sb, _ := e.Svc.CreateSandbox(ctx, e.Ana, cp.CreateSandboxRequest{Blueprint: "linux-claude"})
	cptest.WaitState(t, e, sb.ID, cp.StateRunning)

	if got, err := e.Svc.Suspend(ctx, e.Ana, sb.ID); err != nil || got.State != cp.StateSuspending {
		t.Fatalf("Suspend = %+v, %v", got, err)
	}
	cptest.WaitState(t, e, sb.ID, cp.StateSuspended)
	if _, err := e.Svc.Suspend(ctx, e.Ana, sb.ID); !errors.Is(err, cp.ErrInvalidTransition) {
		t.Fatalf("suspender de novo: %v", err)
	}
	if _, err := e.Svc.Resume(ctx, e.Ana, sb.ID); err != nil {
		t.Fatal(err)
	}
	cptest.WaitState(t, e, sb.ID, cp.StateRunning)

	if err := e.Svc.Delete(ctx, e.Ana, sb.ID); err != nil {
		t.Fatal(err)
	}
	e.Svc.Wait()
	if _, err := e.Store.GetSandbox(ctx, sb.ID); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("sandbox deveria ter sido apagada: %v", err)
	}
	joined := strings.Join(e.Prov.Calls, "|")
	for _, want := range []string{"stop ref-" + sb.ID, "start ref-" + sb.ID, "delete ref-" + sb.ID, "delvol ra-ws-" + sb.ID} {
		if !strings.Contains(joined, want) {
			t.Errorf("faltou %q em %s", want, joined)
		}
	}
}

func TestRetomarSandboxQueFalhouAntesDeExistir(t *testing.T) {
	e := cptest.Setup(t, nil, nil)
	ctx := context.Background()
	e.Prov.Fail["create"] = errors.New("imagem ausente")
	sb, _ := e.Svc.CreateSandbox(ctx, e.Ana, cp.CreateSandboxRequest{Blueprint: "linux-claude"})
	cptest.WaitState(t, e, sb.ID, cp.StateFailed)
	delete(e.Prov.Fail, "create")
	if _, err := e.Svc.Resume(ctx, e.Ana, sb.ID); err != nil {
		t.Fatal(err)
	}
	got := cptest.WaitState(t, e, sb.ID, cp.StateRunning)
	if got.ProviderRef == "" {
		t.Fatal("deveria ter provisionado de novo")
	}
}

func TestFalhaAoApagar(t *testing.T) {
	e := cptest.Setup(t, nil, nil)
	ctx := context.Background()
	sb, _ := e.Svc.CreateSandbox(ctx, e.Ana, cp.CreateSandboxRequest{Blueprint: "linux-claude"})
	cptest.WaitState(t, e, sb.ID, cp.StateRunning)
	e.Prov.Fail["delete"] = errors.New("ocupado")
	if err := e.Svc.Delete(ctx, e.Ana, sb.ID); err != nil {
		t.Fatal(err)
	}
	cptest.WaitState(t, e, sb.ID, cp.StateFailed)
	e.Prov.Fail["delete"] = provider.ErrNotFound
	if err := e.Svc.Delete(ctx, e.Ana, sb.ID); err != nil {
		t.Fatal(err)
	}
	e.Svc.Wait()
	if _, err := e.Store.GetSandbox(ctx, sb.ID); !errors.Is(err, cp.ErrNotFound) {
		t.Fatal("container já inexistente não deveria impedir a remoção")
	}
}

func TestIsolamentoEntreUsuarios(t *testing.T) {
	live := cptest.Live{}
	e := cptest.Setup(t, &live, nil)
	ctx := context.Background()
	sbAna, _ := e.Svc.CreateSandbox(ctx, e.Ana, cp.CreateSandboxRequest{Blueprint: "linux-claude"})
	sbBia, _ := e.Svc.CreateSandbox(ctx, e.Bia, cp.CreateSandboxRequest{Blueprint: "linux-claude"})
	e.Svc.Wait()
	live.Connected = []cp.LiveSandbox{{ID: sbAna.ID, Version: "dev", Sessions: []protocol.SessionInfo{{Name: "s1"}}}}

	if _, err := e.Svc.Get(ctx, e.Bia, cp.ViewSandbox, sbAna.ID); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("Bia não pode ver a sandbox da Ana: %v", err)
	}
	if _, err := e.Svc.Suspend(ctx, e.Bia, sbAna.ID); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("Bia não pode suspender a sandbox da Ana: %v", err)
	}
	if err := e.Svc.Delete(ctx, e.Bia, sbAna.ID); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("Bia não pode apagar a sandbox da Ana: %v", err)
	}

	mine, _ := e.Svc.List(ctx, e.Ana)
	if len(mine) != 1 || !mine[0].Connected || mine[0].Sessions[0].Name != "s1" || mine[0].OwnerName != "Ana" {
		t.Fatalf("lista da Ana: %+v", mine)
	}
	all, _ := e.Svc.List(ctx, e.Admin)
	if len(all) != 2 {
		t.Fatalf("admin deveria ver todas: %d", len(all))
	}
	for _, v := range all {
		if v.ID == sbBia.ID && (v.Connected || v.Sessions == nil) {
			t.Fatalf("sandbox desconectada: %+v", v)
		}
	}
	if _, err := e.Svc.Get(ctx, e.Admin, cp.ViewSandbox, sbAna.ID); err != nil {
		t.Fatalf("admin pode acessar qualquer sandbox: %v", err)
	}
}

func TestListaFuncionaComRelayForaDoAr(t *testing.T) {
	e := cptest.Setup(t, cptest.Live{Err: errors.New("relay caiu")}, nil)
	ctx := context.Background()
	_, _ = e.Svc.CreateSandbox(ctx, e.Ana, cp.CreateSandboxRequest{Blueprint: "linux-claude"})
	e.Svc.Wait()
	list, err := e.Svc.List(ctx, e.Ana)
	if err != nil || len(list) != 1 || list[0].Connected {
		t.Fatalf("List = %+v, %v", list, err)
	}
}

func TestBlueprintsIncluemSnapshots(t *testing.T) {
	e := cptest.Setup(t, nil, nil)
	ctx := context.Background()
	_ = e.Store.CreateBlueprint(ctx, cp.Blueprint{ID: "api-pronta", Name: "API pronta", Source: cp.BlueprintSnapshot, TemplateVolume: "ra-tpl-x", Image: "img:dev"})
	list, err := e.Blueprints.All(ctx)
	if err != nil || len(list) != 2 {
		t.Fatalf("Blueprints = %+v, %v", list, err)
	}
	sb, err := e.Svc.CreateSandbox(ctx, e.Ana, cp.CreateSandboxRequest{Blueprint: "api-pronta"})
	if err != nil {
		t.Fatal(err)
	}
	cptest.WaitState(t, e, sb.ID, cp.StateRunning)
	if e.Prov.Specs[0].TemplateVolume != "ra-tpl-x" {
		t.Fatalf("deveria copiar o workspace do template: %+v", e.Prov.Specs[0])
	}
}

func TestReconcile(t *testing.T) {
	e := cptest.Setup(t, nil, nil)
	ctx := context.Background()
	mk := func(id string, state cp.SandboxState, ref string, running bool) {
		_ = e.Store.CreateSandbox(ctx, cp.Sandbox{ID: id, OwnerID: e.Ana.ID, Blueprint: "linux-claude", State: state, ProviderRef: ref}, cp.Quota{})
		if ref != "" {
			_ = e.Store.UpdateSandbox(ctx, id, state, state, ref, "")
			e.Prov.Up[ref] = running
		}
	}
	mk("sbx-prov", cp.StateProvisioning, "", false)
	mk("sbx-susp", cp.StateSuspending, "r-susp", false)
	mk("sbx-resu", cp.StateResuming, "r-resu", true)
	mk("sbx-dele", cp.StateDeleting, "r-dele", false)
	mk("sbx-ok", cp.StateRunning, "r-ok", true)

	if err := e.Svc.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	want := map[string]cp.SandboxState{"sbx-prov": cp.StateFailed, "sbx-susp": cp.StateSuspended, "sbx-resu": cp.StateRunning, "sbx-ok": cp.StateRunning}
	for id, state := range want {
		if sb, _ := e.Store.GetSandbox(ctx, id); sb.State != state {
			t.Errorf("%s = %s, esperado %s", id, sb.State, state)
		}
	}
	if _, err := e.Store.GetSandbox(ctx, "sbx-dele"); !errors.Is(err, cp.ErrNotFound) {
		t.Error("sandbox em remoção deveria ter sido apagada")
	}
}

func TestValidEnvName(t *testing.T) {
	for name, want := range map[string]bool{
		"NPM_TOKEN": true, "_X": true, "AGENTD_TOKEN": false, "HTTPS_PROXY": false, "PATH": false,
		"CLAUDE_CONFIG_DIR": false, "GITLAB_TOKEN": false, "minus": false, "1ABC": false,
	} {
		if got := cp.ValidEnvName(name); got != want {
			t.Errorf("ValidEnvName(%q) = %v", name, got)
		}
	}
}

// staleStore devolve a sandbox como estava antes, como leria quem chegou no
// mesmo instante que outra pessoa.
type staleStore struct {
	cp.Store
	stale cp.Sandbox
}

func (s staleStore) GetSandbox(context.Context, string) (cp.Sandbox, error) { return s.stale, nil }

func TestOperacoesSimultaneasNaoPassamAsDuas(t *testing.T) {
	e := cptest.Setup(t, nil, nil)
	ctx := context.Background()
	sb, _ := e.Svc.CreateSandbox(ctx, e.Ana, cp.CreateSandboxRequest{Blueprint: "linux-claude"})
	before := cptest.WaitState(t, e, sb.ID, cp.StateRunning)
	late := cp.NewService(cp.Config{AgentKeys: agenttoken.Keys{Current: cptest.Key}}, staleStore{e.Store, before}, e.Prov, nil, nil, e.Blueprints, cptest.QuietLog())
	if _, err := e.Svc.Suspend(ctx, e.Ana, sb.ID); err != nil {
		t.Fatal(err)
	}
	cptest.WaitState(t, e, sb.ID, cp.StateSuspended)
	calls := len(e.Prov.Calls)
	if _, err := late.Suspend(ctx, e.Ana, sb.ID); !errors.Is(err, cp.ErrConflict) {
		t.Errorf("segunda suspensão: %v", err)
	}
	if err := late.Delete(ctx, e.Ana, sb.ID); !errors.Is(err, cp.ErrConflict) {
		t.Errorf("remoção a partir de um estado antigo: %v", err)
	}
	late.Wait()
	if len(e.Prov.Calls) != calls {
		t.Errorf("o provider não deveria ser chamado: %v", e.Prov.Calls[calls:])
	}
}
