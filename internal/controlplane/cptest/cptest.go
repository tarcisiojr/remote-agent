// Package cptest monta um control plane em memória, com dependências
// simuladas, para os testes dos pacotes do domínio.
package cptest

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"

	"remote-agents/internal/agenttoken"
	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/blueprints"
	"remote-agents/internal/controlplane/images"
	"remote-agents/internal/controlplane/memory"
	"remote-agents/internal/controlplane/memstore"
	"remote-agents/internal/controlplane/provider"
	"remote-agents/internal/controlplane/secrets"
	"remote-agents/internal/controlplane/storetest"
)

// Key é a chave do servidor nos testes.
var Key = []byte(strings.Repeat("k", agenttoken.MinKeySize))

// Builtin é o catálogo da empresa nos testes.
var Builtin = []cp.Blueprint{{ID: "linux-claude", Name: "Linux + Claude Code", SessionInit: "claude", Context: "Use pt-BR.", Source: cp.BlueprintBuiltin}}

// QuietLog descarta os registros.
func QuietLog() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

// Env é um control plane com três pessoas.
type Env struct {
	Svc        *cp.Service
	Blueprints *blueprints.Service
	Memories   *memory.Service
	// Images confere as imagens de verdade, com a chave num cofre em memória.
	Images  *images.Service
	Keys    *secrets.Store
	Store   *memstore.Store
	Prov    *Provider
	Builder *Builder // o de WithBuilder
	Ana     cp.User
	Bia     cp.User
	Admin   cp.User
}

// Setup monta o ambiente. live e userSecrets podem ser nil.
func Setup(t *testing.T, live cp.LiveSource, userSecrets cp.UserSecrets) Env {
	t.Helper()
	db := memstore.New()
	db.SSOIssuer = storetest.SSOIssuer
	e := Env{Store: db, Prov: NewProvider(), Keys: secrets.NewStore(secrets.NewMemory())}
	e.Build(Config(), e.Store, e.Prov, live, userSecrets)
	ctx := context.Background()
	e.Ana, _ = e.Store.UpsertUser(ctx, cp.User{Subject: "a", Email: "ana@x.com", Name: "Ana", Role: cp.RoleDev})
	e.Bia, _ = e.Store.UpsertUser(ctx, cp.User{Subject: "b", Email: "bia@x.com", Name: "Bia", Role: cp.RoleDev})
	e.Admin, _ = e.Store.UpsertUser(ctx, cp.User{Subject: "c", Email: "ops@x.com", Name: "Ops", Role: cp.RoleAdmin})
	e.Connect(t, userSecrets)
	return e
}

// Connect registra, para as três pessoas, as contas de código de secrets.
func (e *Env) Connect(t *testing.T, secrets cp.UserSecrets) {
	t.Helper()
	fake, ok := secrets.(Secrets)
	if !ok {
		return
	}
	for _, u := range []cp.User{e.Ana, e.Bia, e.Admin} {
		fake.connect(t, e.Store, u.ID)
	}
}

// Config é a configuração de Setup.
func Config() cp.Config {
	return cp.Config{
		AgentKeys: agenttoken.Keys{Current: Key}, AgentRelayURL: "ws://relay:8080", RelayCA: "ca-pem", RelayHost: "relay", EgressProxy: "http://egress:3128",
		Network: "sbx-net", SandboxImage: "img:dev", OrgContext: "Siga o guia da empresa.", MaxPerUser: 2,
	}
}

// WithBuilder troca o provider por um que constrói imagens, sobre db.
func (e *Env) WithBuilder(db cp.Store, build func(provider.BuildRequest, io.Writer) error) {
	e.Builder = &Builder{Provider: e.Prov, Build: build}
	e.Build(Config(), db, e.Builder, nil, nil)
}

// Build troca os serviços por outros com estas dependências; os dados ficam.
func (e *Env) Build(cfg cp.Config, db cp.Store, prov provider.Provider, live cp.LiveSource, userSecrets cp.UserSecrets) {
	if cfg.SCM == nil {
		cfg.SCM = SCM(&Commenter{})
	}
	library := blueprints.NewLibrary(db, Builtin, QuietLog())
	e.Svc = cp.NewService(cfg, db, prov, live, userSecrets, library, QuietLog())
	if e.Keys == nil {
		e.Keys = secrets.NewStore(secrets.NewMemory())
	}
	e.Images = images.New(images.Deps{
		Store: db, Library: library, Policies: e.Svc, Keys: e.Keys, Provider: prov, Audit: e.Svc, Notify: e.Svc.Notify, Log: QuietLog(),
		SandboxImage: cfg.SandboxImage, AgentImages: cfg.PlatformImages(),
	})
	e.Svc.UseImages(e.Images)
	e.Blueprints = blueprints.New(cfg, library, db, prov, e.Svc, userSecrets, QuietLog())
	e.Memories = memory.New(db, e.Svc)
}

// Team cria o time com estes membros, que passam a conhecê-lo.
func (e *Env) Team(t *testing.T, id string, members map[*cp.User]cp.TeamRole) {
	t.Helper()
	ctx := context.Background()
	if err := e.Store.CreateTeam(ctx, cp.Team{ID: id, Name: id, Policy: cp.Unrestricted}); err != nil {
		t.Fatal(err)
	}
	for u, role := range members {
		if err := e.Store.AddMember(ctx, id, u.ID, role); err != nil {
			t.Fatal(err)
		}
		*u, _ = e.Store.GetUser(ctx, u.ID)
	}
}

// MaintainersEdit muda a regra da organização. Vale para os times criados
// depois: quem já foi lido do banco segue com a regra antiga.
func (e *Env) MaintainersEdit(t *testing.T, on bool) {
	t.Helper()
	org := cp.Organization{Name: "Acme", Policy: cp.TeamPolicy{MaintainersEdit: on}}
	if err := e.Store.SetOrganization(context.Background(), org); err != nil {
		t.Fatal(err)
	}
}

// Person cria mais uma pessoa.
func (e *Env) Person(t *testing.T, name string, role cp.Role) cp.User {
	t.Helper()
	u, err := e.Store.UpsertUser(context.Background(), cp.User{Subject: name, Email: name + "@x.com", Name: name, Role: role})
	if err != nil {
		t.Fatal(err)
	}
	return u
}

// WaitState espera as operações em andamento e confere o estado da sandbox.
func WaitState(t *testing.T, e Env, id string, want cp.SandboxState) cp.Sandbox {
	t.Helper()
	e.Svc.Wait()
	sb, err := e.Store.GetSandbox(context.Background(), id)
	if err != nil || sb.State != want {
		t.Fatalf("estado de %s = %s (%v), esperado %s; erro=%q", id, sb.State, err, want, sb.LastError)
	}
	return sb
}

// RunningSandbox cria uma sandbox da Ana e espera por ela.
func RunningSandbox(t *testing.T, e Env) cp.Sandbox {
	t.Helper()
	sb, err := e.Svc.CreateSandbox(context.Background(), e.Ana, cp.CreateSandboxRequest{Blueprint: "linux-claude"})
	if err != nil {
		t.Fatal(err)
	}
	return WaitState(t, e, sb.ID, cp.StateRunning)
}

// RunningSandboxOn cria uma sandbox da pessoa no repositório, com o blueprint
// automático, e espera por ela.
func RunningSandboxOn(t *testing.T, e Env, user cp.User, repo string) cp.Sandbox {
	t.Helper()
	sb, err := e.Svc.CreateSandbox(context.Background(), user, cp.CreateSandboxRequest{Blueprint: cp.AutoBlueprint, RepoURL: repo})
	if err != nil {
		t.Fatal(err)
	}
	return WaitState(t, e, sb.ID, cp.StateRunning)
}
