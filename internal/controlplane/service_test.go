package controlplane_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"remote-agents/internal/agenttoken"
	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/memstore"
	"remote-agents/internal/controlplane/provider"
	"remote-agents/internal/protocol"
)

var key = []byte(strings.Repeat("k", agenttoken.MinKeySize))

// fakeProvider registra as chamadas e pode falhar sob demanda.
type fakeProvider struct {
	mu      sync.Mutex
	specs   []provider.Spec
	calls   []string
	fail    map[string]error
	running map[string]bool
	nextRef int
}

func newFakeProvider() *fakeProvider {
	return &fakeProvider{fail: map[string]error{}, running: map[string]bool{}}
}

func (f *fakeProvider) record(call string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, call)
	return f.fail[strings.Fields(call)[0]]
}

func (f *fakeProvider) Create(_ context.Context, s provider.Spec) (string, error) {
	if err := f.record("create " + s.SandboxID); err != nil {
		return "", err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if s.TemplateVolume != "" && f.fail["template"] != nil {
		return "", f.fail["template"]
	}
	f.specs = append(f.specs, s)
	f.nextRef++
	ref := "ref-" + s.SandboxID
	f.running[ref] = true
	return ref, nil
}
func (f *fakeProvider) Start(_ context.Context, ref string) error {
	f.mu.Lock()
	f.running[ref] = true
	f.mu.Unlock()
	return f.record("start " + ref)
}
func (f *fakeProvider) Stop(_ context.Context, ref string) error {
	f.mu.Lock()
	f.running[ref] = false
	f.mu.Unlock()
	return f.record("stop " + ref)
}
func (f *fakeProvider) Delete(_ context.Context, ref string) error { return f.record("delete " + ref) }
func (f *fakeProvider) DeleteVolume(_ context.Context, name string) error {
	return f.record("delvol " + name)
}
func (f *fakeProvider) Running(_ context.Context, ref string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.running[ref], f.fail["running"]
}
func (f *fakeProvider) CopyVolume(_ context.Context, _, from, to string) error {
	return f.record("copy " + from + " " + to)
}

func (f *fakeProvider) SnapshotVolume(_ context.Context, _, from, to string) error {
	return f.record("snapshot " + from + " " + to)
}

type fakeLive struct {
	list []cp.LiveSandbox
	err  error
}

func (f fakeLive) List(context.Context) ([]cp.LiveSandbox, error) { return f.list, f.err }

type fakeSecrets struct {
	env    map[string]string
	gitlab *cp.GitCredential
	github *cp.GitCredential
	err    error
}

func (f fakeSecrets) Env(context.Context, string) (map[string]string, error) { return f.env, f.err }
func (f fakeSecrets) GitLab(context.Context, string) (cp.GitCredential, bool, error) {
	if f.gitlab == nil {
		return cp.GitCredential{}, false, nil
	}
	return *f.gitlab, true, nil
}
func (f fakeSecrets) GitHub(context.Context, string) (cp.GitCredential, bool, error) {
	if f.github == nil {
		return cp.GitCredential{}, false, nil
	}
	return *f.github, true, nil
}

var builtin = []cp.Blueprint{{ID: "linux-claude", Name: "Linux + Claude Code", SessionInit: "claude", Context: "Use pt-BR.", Source: cp.BlueprintBuiltin}}

type env struct {
	svc   *cp.Service
	store *memstore.Store
	prov  *fakeProvider
	ana   cp.User
	bia   cp.User
	admin cp.User
}

func setup(t *testing.T, live cp.LiveSource, secrets cp.UserSecrets) env {
	t.Helper()
	store := memstore.New()
	prov := newFakeProvider()
	cfg := cp.Config{
		AgentKey: key, AgentRelayURL: "ws://relay:8080", RelayCA: "ca-pem", RelayHost: "relay", EgressProxy: "http://egress:3128",
		Network: "sbx-net", SandboxImage: "img:dev", OrgContext: "Siga o guia da empresa.", MaxPerUser: 2,
	}
	svc := cp.NewService(cfg, store, prov, live, secrets, builtin, slog.New(slog.NewTextHandler(io.Discard, nil)))
	ctx := context.Background()
	ana, _ := store.UpsertUser(ctx, cp.User{Subject: "a", Email: "ana@x.com", Name: "Ana", Role: cp.RoleDev})
	bia, _ := store.UpsertUser(ctx, cp.User{Subject: "b", Email: "bia@x.com", Name: "Bia", Role: cp.RoleDev})
	admin, _ := store.UpsertUser(ctx, cp.User{Subject: "c", Email: "ops@x.com", Name: "Ops", Role: cp.RoleAdmin})
	return env{svc: svc, store: store, prov: prov, ana: ana, bia: bia, admin: admin}
}

func waitState(t *testing.T, e env, id string, want cp.SandboxState) cp.Sandbox {
	t.Helper()
	e.svc.Wait()
	sb, err := e.store.GetSandbox(context.Background(), id)
	if err != nil || sb.State != want {
		t.Fatalf("estado de %s = %s (%v), esperado %s; erro=%q", id, sb.State, err, want, sb.LastError)
	}
	return sb
}

func TestCriarSandboxMontaOAmbiente(t *testing.T) {
	secrets := fakeSecrets{
		env:    map[string]string{"NPM_TOKEN": "x", "AGENTD_TOKEN": "tentativa", "https_proxy": "y", "minusculo": "z"},
		gitlab: &cp.GitCredential{BaseURL: "https://gitlab.empresa.com", Token: "glpat"},
	}
	e := setup(t, nil, secrets)
	ctx := context.Background()
	sb, err := e.svc.CreateSandbox(ctx, e.ana, cp.CreateSandboxRequest{
		Blueprint: "linux-claude", RepoURL: "https://gitlab.empresa.com/grupo/api.git", Branch: "main",
	})
	if err != nil || sb.State != cp.StateProvisioning || !strings.HasPrefix(sb.ID, "sbx-") {
		t.Fatalf("CreateSandbox = %+v, %v", sb, err)
	}
	got := waitState(t, e, sb.ID, cp.StateRunning)
	if got.ProviderRef != "ref-"+sb.ID {
		t.Fatalf("ref = %q", got.ProviderRef)
	}

	spec := e.prov.specs[0]
	if spec.Image != "img:dev" || spec.Network != "sbx-net" || spec.MemoryMB != 2048 || spec.CPUs != 2 {
		t.Fatalf("spec: %+v", spec)
	}
	if spec.LoginVolume != cp.LoginVolume(e.ana.ID) || spec.HomeVolume != cp.HomeVolume(sb.ID) || spec.WorkspaceVolume != cp.WorkspaceVolume(sb.ID) {
		t.Fatalf("volumes: %+v", spec)
	}
	envs := spec.Env
	if id, err := agenttoken.Verify(key, envs["AGENTD_TOKEN"], time.Now()); err != nil || id != sb.ID {
		t.Fatalf("o token deveria ser desta sandbox: %q %v", id, err)
	}
	checks := map[string]string{
		"AGENTD_SANDBOX_ID": sb.ID, "AGENTD_SESSION_INIT": "claude", "AGENTD_REPO_URL": "https://gitlab.empresa.com/grupo/api.git",
		"AGENTD_RELAY_CA": "ca-pem", "AGENTD_REPO_BRANCH": "main", "AGENTD_GIT_EMAIL": "ana@x.com", "HTTPS_PROXY": "http://egress:3128",
		"NO_PROXY": "relay,localhost,127.0.0.1,egress", "GOPROXY": "http://egress:3128/go", "CLAUDE_CONFIG_DIR": "/home/dev/.agent-home/claude", "CLAUDE_SECURESTORAGE_CONFIG_DIR": "/home/dev/.agent-login/claude",
		"NPM_TOKEN": "x", "GITLAB_TOKEN": "", "AGENTD_GIT_HOST": "gitlab.empresa.com",
		"AGENTD_CONTEXT": "Siga o guia da empresa.\n\nUse pt-BR.", "https_proxy": "http://egress:3128",
	}
	for k, want := range checks {
		if envs[k] != want {
			t.Errorf("%s = %q, esperado %q", k, envs[k], want)
		}
	}
	if _, ok := envs["minusculo"]; ok {
		t.Error("variável com nome inválido não deveria entrar")
	}
	audit, _ := e.store.PageAudit(ctx, cp.PageQuery{Limit: 10})
	if len(audit) != 1 || audit[0].Action != "sandbox.create" || audit[0].Actor != "Ana" {
		t.Fatalf("auditoria: %+v", audit)
	}
}

func TestSandboxSoRecebeACredencialDoHostDoRepositorio(t *testing.T) {
	gitlab := &cp.GitCredential{BaseURL: "https://gitlab.com", Token: "tok-gitlab"}
	github := &cp.GitCredential{BaseURL: "https://github.com", Token: "tok-github"}
	enterprise := &cp.GitCredential{BaseURL: "https://git.empresa.com:8443", Token: "tok-ghes"}
	own := map[string]string{"GITHUB_TOKEN": "do-usuario"}
	for name, c := range map[string]struct {
		secrets fakeSecrets
		repo    string
		want    map[string]string // variáveis de credencial esperadas; as demais não podem existir
	}{
		"GitHub": {fakeSecrets{gitlab: gitlab, github: github}, "https://GitHub.com:443/a/b",
			map[string]string{"AGENTD_GIT_HOST": "github.com"}},
		"GitLab": {fakeSecrets{gitlab: gitlab, github: github}, "https://gitlab.com/a/b",
			map[string]string{"AGENTD_GIT_HOST": "gitlab.com"}},
		"Enterprise": {fakeSecrets{env: own, gitlab: gitlab, github: enterprise}, "https://git.empresa.com:8443/a/b",
			map[string]string{"GITHUB_TOKEN": "do-usuario", "AGENTD_GIT_HOST": "git.empresa.com:8443"}},
		"Enterprise em outra porta":  {fakeSecrets{github: enterprise}, "https://git.empresa.com/a/b", nil},
		"outro host":                 {fakeSecrets{gitlab: gitlab, github: github}, "https://bitbucket.org/a/b", nil},
		"host parecido":              {fakeSecrets{gitlab: gitlab, github: github}, "https://github.com.evil.com/a/b", nil},
		"GitHub sem conta do GitHub": {fakeSecrets{gitlab: gitlab}, "https://github.com/a/b", nil},
		"GitLab sem conta do GitLab": {fakeSecrets{github: github}, "https://gitlab.com/a/b", nil},
		"variável própria é mantida": {fakeSecrets{env: own, gitlab: gitlab}, "https://github.com/a/b", own},
		"variável própria com conexão": {fakeSecrets{env: own, github: github}, "https://github.com/a/b",
			map[string]string{"GITHUB_TOKEN": "do-usuario", "AGENTD_GIT_HOST": "github.com"}},
		"sem repositório": {fakeSecrets{gitlab: gitlab, github: github}, "", nil},
	} {
		t.Run(name, func(t *testing.T) {
			e := setup(t, nil, c.secrets)
			sb, err := e.svc.CreateSandbox(context.Background(), e.ana, cp.CreateSandboxRequest{Blueprint: "linux-claude", RepoURL: c.repo})
			if err != nil {
				t.Fatal(err)
			}
			waitState(t, e, sb.ID, cp.StateRunning)
			got := e.prov.specs[0].Env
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
			e := setup(t, nil, fakeSecrets{env: map[string]string{"AGENTD_SAVE_WIP": "true"}})
			c.req.Blueprint = "linux-claude"
			sb, err := e.svc.CreateSandbox(context.Background(), e.ana, c.req)
			if err != nil {
				t.Fatal(err)
			}
			waitState(t, e, sb.ID, cp.StateRunning)
			if got := e.prov.specs[0].Env["AGENTD_SAVE_WIP"]; got != c.want {
				t.Errorf("AGENTD_SAVE_WIP = %q, esperado %q", got, c.want)
			}
		})
	}
}

func TestCriarSandboxValidaEntrada(t *testing.T) {
	e := setup(t, nil, nil)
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
		if _, err := e.svc.CreateSandbox(ctx, e.ana, req); !errors.Is(err, cp.ErrInvalidInput) {
			t.Errorf("%+v deveria ser recusado: %v", req, err)
		}
	}
}

func TestLimitePorUsuario(t *testing.T) {
	e := setup(t, nil, nil)
	ctx := context.Background()
	for i := 0; i < 2; i++ {
		if _, err := e.svc.CreateSandbox(ctx, e.ana, cp.CreateSandboxRequest{Blueprint: "linux-claude"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.svc.CreateSandbox(ctx, e.ana, cp.CreateSandboxRequest{Blueprint: "linux-claude"}); !errors.Is(err, cp.ErrConflict) {
		t.Fatalf("terceira sandbox deveria passar do limite: %v", err)
	}
	e.svc.Wait()
}

func TestFalhaNoProvisionamento(t *testing.T) {
	e := setup(t, nil, nil)
	e.prov.fail["create"] = errors.New("sem espaço")
	sb, _ := e.svc.CreateSandbox(context.Background(), e.ana, cp.CreateSandboxRequest{Blueprint: "linux-claude"})
	got := waitState(t, e, sb.ID, cp.StateFailed)
	if got.LastError != "sem espaço" {
		t.Fatalf("erro = %q", got.LastError)
	}
}

func TestFalhaAoLerSecrets(t *testing.T) {
	e := setup(t, nil, fakeSecrets{err: errors.New("cofre fora do ar")})
	sb, _ := e.svc.CreateSandbox(context.Background(), e.ana, cp.CreateSandboxRequest{Blueprint: "linux-claude"})
	got := waitState(t, e, sb.ID, cp.StateFailed)
	if !strings.Contains(got.LastError, "cofre fora do ar") {
		t.Fatalf("erro = %q", got.LastError)
	}
}

func TestSuspenderRetomarEApagar(t *testing.T) {
	e := setup(t, nil, nil)
	ctx := context.Background()
	sb, _ := e.svc.CreateSandbox(ctx, e.ana, cp.CreateSandboxRequest{Blueprint: "linux-claude"})
	waitState(t, e, sb.ID, cp.StateRunning)

	if got, err := e.svc.Suspend(ctx, e.ana, sb.ID); err != nil || got.State != cp.StateSuspending {
		t.Fatalf("Suspend = %+v, %v", got, err)
	}
	waitState(t, e, sb.ID, cp.StateSuspended)
	if _, err := e.svc.Suspend(ctx, e.ana, sb.ID); !errors.Is(err, cp.ErrInvalidTransition) {
		t.Fatalf("suspender de novo: %v", err)
	}
	if _, err := e.svc.Resume(ctx, e.ana, sb.ID); err != nil {
		t.Fatal(err)
	}
	waitState(t, e, sb.ID, cp.StateRunning)

	if err := e.svc.Delete(ctx, e.ana, sb.ID); err != nil {
		t.Fatal(err)
	}
	e.svc.Wait()
	if _, err := e.store.GetSandbox(ctx, sb.ID); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("sandbox deveria ter sido apagada: %v", err)
	}
	joined := strings.Join(e.prov.calls, "|")
	for _, want := range []string{"stop ref-" + sb.ID, "start ref-" + sb.ID, "delete ref-" + sb.ID, "delvol ra-ws-" + sb.ID} {
		if !strings.Contains(joined, want) {
			t.Errorf("faltou %q em %s", want, joined)
		}
	}
}

func TestRetomarSandboxQueFalhouAntesDeExistir(t *testing.T) {
	e := setup(t, nil, nil)
	ctx := context.Background()
	e.prov.fail["create"] = errors.New("imagem ausente")
	sb, _ := e.svc.CreateSandbox(ctx, e.ana, cp.CreateSandboxRequest{Blueprint: "linux-claude"})
	waitState(t, e, sb.ID, cp.StateFailed)
	delete(e.prov.fail, "create")
	if _, err := e.svc.Resume(ctx, e.ana, sb.ID); err != nil {
		t.Fatal(err)
	}
	got := waitState(t, e, sb.ID, cp.StateRunning)
	if got.ProviderRef == "" {
		t.Fatal("deveria ter provisionado de novo")
	}
}

func TestFalhaAoApagar(t *testing.T) {
	e := setup(t, nil, nil)
	ctx := context.Background()
	sb, _ := e.svc.CreateSandbox(ctx, e.ana, cp.CreateSandboxRequest{Blueprint: "linux-claude"})
	waitState(t, e, sb.ID, cp.StateRunning)
	e.prov.fail["delete"] = errors.New("ocupado")
	if err := e.svc.Delete(ctx, e.ana, sb.ID); err != nil {
		t.Fatal(err)
	}
	waitState(t, e, sb.ID, cp.StateFailed)
	e.prov.fail["delete"] = provider.ErrNotFound
	if err := e.svc.Delete(ctx, e.ana, sb.ID); err != nil {
		t.Fatal(err)
	}
	e.svc.Wait()
	if _, err := e.store.GetSandbox(ctx, sb.ID); !errors.Is(err, cp.ErrNotFound) {
		t.Fatal("container já inexistente não deveria impedir a remoção")
	}
}

func TestIsolamentoEntreUsuarios(t *testing.T) {
	live := fakeLive{}
	e := setup(t, &live, nil)
	ctx := context.Background()
	sbAna, _ := e.svc.CreateSandbox(ctx, e.ana, cp.CreateSandboxRequest{Blueprint: "linux-claude"})
	sbBia, _ := e.svc.CreateSandbox(ctx, e.bia, cp.CreateSandboxRequest{Blueprint: "linux-claude"})
	e.svc.Wait()
	live.list = []cp.LiveSandbox{{ID: sbAna.ID, Version: "dev", Sessions: []protocol.SessionInfo{{Name: "s1"}}}}

	if _, err := e.svc.Get(ctx, e.bia, sbAna.ID); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("Bia não pode ver a sandbox da Ana: %v", err)
	}
	if _, err := e.svc.Suspend(ctx, e.bia, sbAna.ID); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("Bia não pode suspender a sandbox da Ana: %v", err)
	}
	if err := e.svc.Delete(ctx, e.bia, sbAna.ID); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("Bia não pode apagar a sandbox da Ana: %v", err)
	}

	mine, _ := e.svc.List(ctx, e.ana)
	if len(mine) != 1 || !mine[0].Connected || mine[0].Sessions[0].Name != "s1" || mine[0].OwnerName != "Ana" {
		t.Fatalf("lista da Ana: %+v", mine)
	}
	all, _ := e.svc.List(ctx, e.admin)
	if len(all) != 2 {
		t.Fatalf("admin deveria ver todas: %d", len(all))
	}
	for _, v := range all {
		if v.ID == sbBia.ID && (v.Connected || v.Sessions == nil) {
			t.Fatalf("sandbox desconectada: %+v", v)
		}
	}
	if _, err := e.svc.Get(ctx, e.admin, sbAna.ID); err != nil {
		t.Fatalf("admin pode acessar qualquer sandbox: %v", err)
	}
}

func TestListaFuncionaComRelayForaDoAr(t *testing.T) {
	e := setup(t, fakeLive{err: errors.New("relay caiu")}, nil)
	ctx := context.Background()
	_, _ = e.svc.CreateSandbox(ctx, e.ana, cp.CreateSandboxRequest{Blueprint: "linux-claude"})
	e.svc.Wait()
	list, err := e.svc.List(ctx, e.ana)
	if err != nil || len(list) != 1 || list[0].Connected {
		t.Fatalf("List = %+v, %v", list, err)
	}
}

func TestBlueprintsIncluemSnapshots(t *testing.T) {
	e := setup(t, nil, nil)
	ctx := context.Background()
	_ = e.store.CreateBlueprint(ctx, cp.Blueprint{ID: "api-pronta", Name: "API pronta", Source: cp.BlueprintSnapshot, TemplateVolume: "ra-tpl-x", Image: "img:dev"})
	list, err := e.svc.Blueprints(ctx)
	if err != nil || len(list) != 2 {
		t.Fatalf("Blueprints = %+v, %v", list, err)
	}
	sb, err := e.svc.CreateSandbox(ctx, e.ana, cp.CreateSandboxRequest{Blueprint: "api-pronta"})
	if err != nil {
		t.Fatal(err)
	}
	waitState(t, e, sb.ID, cp.StateRunning)
	if e.prov.specs[0].TemplateVolume != "ra-tpl-x" {
		t.Fatalf("deveria copiar o workspace do template: %+v", e.prov.specs[0])
	}
}

func TestReconcile(t *testing.T) {
	e := setup(t, nil, nil)
	ctx := context.Background()
	mk := func(id string, state cp.SandboxState, ref string, running bool) {
		_ = e.store.CreateSandbox(ctx, cp.Sandbox{ID: id, OwnerID: e.ana.ID, Blueprint: "linux-claude", State: state, ProviderRef: ref}, 0)
		if ref != "" {
			_ = e.store.UpdateSandbox(ctx, id, state, state, ref, "")
			e.prov.running[ref] = running
		}
	}
	mk("sbx-prov", cp.StateProvisioning, "", false)
	mk("sbx-susp", cp.StateSuspending, "r-susp", false)
	mk("sbx-resu", cp.StateResuming, "r-resu", true)
	mk("sbx-dele", cp.StateDeleting, "r-dele", false)
	mk("sbx-ok", cp.StateRunning, "r-ok", true)

	if err := e.svc.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	want := map[string]cp.SandboxState{"sbx-prov": cp.StateFailed, "sbx-susp": cp.StateSuspended, "sbx-resu": cp.StateRunning, "sbx-ok": cp.StateRunning}
	for id, state := range want {
		if sb, _ := e.store.GetSandbox(ctx, id); sb.State != state {
			t.Errorf("%s = %s, esperado %s", id, sb.State, state)
		}
	}
	if _, err := e.store.GetSandbox(ctx, "sbx-dele"); !errors.Is(err, cp.ErrNotFound) {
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

func quietLog() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

// staleStore devolve a sandbox como estava antes, como leria quem chegou no
// mesmo instante que outra pessoa.
type staleStore struct {
	cp.Store
	stale cp.Sandbox
}

func (s staleStore) GetSandbox(context.Context, string) (cp.Sandbox, error) { return s.stale, nil }

func TestOperacoesSimultaneasNaoPassamAsDuas(t *testing.T) {
	e := setup(t, nil, nil)
	ctx := context.Background()
	sb, _ := e.svc.CreateSandbox(ctx, e.ana, cp.CreateSandboxRequest{Blueprint: "linux-claude"})
	before := waitState(t, e, sb.ID, cp.StateRunning)
	late := cp.NewService(cp.Config{AgentKey: key}, staleStore{e.store, before}, e.prov, nil, nil, builtin, quietLog())
	if _, err := e.svc.Suspend(ctx, e.ana, sb.ID); err != nil {
		t.Fatal(err)
	}
	waitState(t, e, sb.ID, cp.StateSuspended)
	calls := len(e.prov.calls)
	if _, err := late.Suspend(ctx, e.ana, sb.ID); !errors.Is(err, cp.ErrConflict) {
		t.Errorf("segunda suspensão: %v", err)
	}
	if err := late.Delete(ctx, e.ana, sb.ID); !errors.Is(err, cp.ErrConflict) {
		t.Errorf("remoção a partir de um estado antigo: %v", err)
	}
	late.Wait()
	if len(e.prov.calls) != calls {
		t.Errorf("o provider não deveria ser chamado: %v", e.prov.calls[calls:])
	}
}
