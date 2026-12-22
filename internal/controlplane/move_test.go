package controlplane_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/cptest"
)

func withBigger(t *testing.T, e cptest.Env) {
	t.Helper()
	err := e.Store.CreateBlueprint(context.Background(), cp.Blueprint{ID: "maior", Name: "Maior", SessionInit: "claude", CPUs: 4, DiskGB: 40, Source: cp.BlueprintSnapshot})
	if err != nil {
		t.Fatal(err)
	}
}

// result guarda o que a troca entregou ao terminar.
type result struct {
	mu    sync.Mutex
	moved cp.Sandbox
	err   error
	calls int
}

func (r *result) done(_ context.Context, moved cp.Sandbox, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.moved, r.err, r.calls = moved, err, r.calls+1
}

func TestTrocarDeSandboxLevaOTrabalhoEApagaAAnterior(t *testing.T) {
	e := cptest.Setup(t, nil, nil)
	withBigger(t, e)
	ctx := context.Background()
	old := cptest.RunningSandbox(t, e)
	if _, err := e.Svc.Suspend(ctx, e.Ana, old.ID); err != nil {
		t.Fatal(err)
	}
	e.Svc.Wait()

	var r result
	moved, err := e.Svc.MoveSandbox(ctx, e.Ana, old.ID, "maior", true, r.done)
	if err != nil || moved.State != cp.StateProvisioning || moved.Blueprint != "maior" {
		t.Fatalf("MoveSandbox = %+v, %v", moved, err)
	}
	e.Svc.Wait()
	if r.calls != 1 || r.err != nil || r.moved.State != cp.StateRunning {
		t.Fatalf("resultado: %d chamadas, %+v, %v", r.calls, r.moved, r.err)
	}
	if _, err := e.Store.GetSandbox(ctx, old.ID); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("anterior: %v", err)
	}
	if spec := e.Prov.Specs[len(e.Prov.Specs)-1]; spec.CPUs != 4 || spec.DiskGB != 40 || spec.Env[cp.MovedEnv] != old.ID {
		t.Fatalf("spec: %+v", spec)
	}
	// Sem quem esperar o fim também funciona.
	again, err := e.Svc.MoveSandbox(ctx, e.Ana, r.moved.ID, "linux-claude", true, nil)
	e.Svc.Wait()
	if err != nil || again.Blueprint != "linux-claude" {
		t.Fatalf("de volta: %+v, %v", again, err)
	}
}

// A sandbox nova continua no time da anterior.
func TestTrocarDeSandboxContinuaNoTime(t *testing.T) {
	ctx := context.Background()
	e := cptest.Setup(t, nil, nil)
	withBigger(t, e)
	e.Team(t, "web", map[*cp.User]cp.TeamRole{&e.Ana: cp.TeamMember})
	old, err := e.Svc.CreateSandbox(ctx, e.Ana, cp.CreateSandboxRequest{Blueprint: "linux-claude", TeamID: "web"})
	if err != nil {
		t.Fatal(err)
	}
	e.Svc.Wait()
	moved, err := e.Svc.MoveSandbox(ctx, e.Ana, old.ID, "maior", true, nil)
	e.Svc.Wait()
	if err != nil || moved.TeamID != "web" {
		t.Errorf("%+v %v", moved, err)
	}
}

func TestTrocarDeSandboxRecusaEstadosEBlueprints(t *testing.T) {
	e := cptest.Setup(t, nil, nil)
	withBigger(t, e)
	ctx := context.Background()
	sb := cptest.RunningSandbox(t, e)
	if _, err := e.Svc.MoveSandbox(ctx, e.Ana, sb.ID, "linux-claude", true, nil); !errors.Is(err, cp.ErrInvalidInput) {
		t.Fatalf("mesmo blueprint: %v", err)
	}
	if _, err := e.Svc.MoveSandbox(ctx, e.Ana, sb.ID, "nao-existe", true, nil); err == nil {
		t.Fatal("blueprint inexistente")
	}
	if _, err := e.Svc.MoveSandbox(ctx, e.Bia, sb.ID, "maior", true, nil); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("de outra pessoa: %v", err)
	}
	if _, err := e.Svc.Suspend(ctx, e.Ana, sb.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Svc.MoveSandbox(ctx, e.Ana, sb.ID, "maior", true, nil); !errors.Is(err, cp.ErrConflict) {
		t.Fatalf("no meio de uma operação: %v", err)
	}
	e.Svc.Wait()
}

func TestTrocaQueFalhaDeixaAAnteriorSuspensa(t *testing.T) {
	for name, fail := range map[string]string{"parar": "stop", "copiar": "copy", "criar": "create"} {
		t.Run(name, func(t *testing.T) {
			e := cptest.Setup(t, nil, nil)
			withBigger(t, e)
			ctx := context.Background()
			old := cptest.RunningSandbox(t, e)
			e.Prov.Fail[fail] = errors.New("falhou " + name)
			var r result
			moved, err := e.Svc.MoveSandbox(ctx, e.Ana, old.ID, "maior", true, r.done)
			if err != nil {
				t.Fatal(err)
			}
			e.Svc.Wait()
			if r.err == nil || !strings.Contains(r.err.Error(), "falhou "+name) {
				t.Fatalf("erro: %v", r.err)
			}
			after, _ := e.Store.GetSandbox(ctx, old.ID)
			if fail == "stop" {
				if after.State != cp.StateFailed {
					t.Fatalf("anterior: %s", after.State)
				}
				return
			}
			nova, _ := e.Store.GetSandbox(ctx, moved.ID)
			if after.State != cp.StateSuspended || nova.State != cp.StateFailed {
				t.Fatalf("anterior %s, nova %s", after.State, nova.State)
			}
		})
	}
}

func TestRecursosDoBlueprint(t *testing.T) {
	base := cp.ResourcesOf(cp.Blueprint{})
	if base != (cp.Resources{MemoryMB: 2048, CPUs: 2}) {
		t.Fatalf("padrão: %+v", base)
	}
	docker := cp.ResourcesOf(cp.Blueprint{Docker: true})
	if docker.MemoryMB != 4096 || docker.CPUs != 4 || !base.Grows(docker) || docker.Grows(base) {
		t.Fatalf("com Docker: %+v", docker)
	}
	if !(cp.Resources{DiskGB: 10}).Grows(cp.Resources{DiskGB: 20}) || (cp.Resources{}).Grows(cp.Resources{DiskGB: 20}) {
		t.Fatal("disco só conta quando os dois são conhecidos")
	}
	text := cp.ResourcesContext(cp.Blueprint{Name: "Grande", MemoryMB: 1536, DiskGB: 30, Docker: true})
	for _, want := range []string{"Blueprint Grande: 1.5 GB de memória", "30 GB de disco", "com Docker", "move_to_blueprint", "df -h /home/dev/workspace"} {
		if !strings.Contains(text, want) {
			t.Errorf("contexto sem %q: %s", want, text)
		}
	}
}

func TestTrocaEnsinaOModoAutomaticoDoRepositorio(t *testing.T) {
	e := cptest.Setup(t, nil, nil)
	withBigger(t, e)
	ctx := context.Background()
	const repo = "https://gitlab.com/grupo/api.git"
	sb := cptest.RunningSandboxOn(t, e, e.Ana, repo)
	if _, err := e.Svc.MoveSandbox(ctx, e.Ana, sb.ID, "maior", true, nil); err != nil {
		t.Fatal(err)
	}
	e.Svc.Wait()
	if got, err := e.Store.RepoBlueprint(ctx, e.Ana.ID, cp.RepoKey(repo)); err != nil || got != "maior" {
		t.Fatalf("blueprint do repositório = %q, %v", got, err)
	}
	// A próxima sandbox automática já nasce no maior.
	next := cptest.RunningSandboxOn(t, e, e.Ana, repo)
	if next.Blueprint != "maior" {
		t.Fatalf("próxima = %s", next.Blueprint)
	}
	// Uma escolha que já existe fica: voltar ao menor não a troca.
	if _, err := e.Svc.MoveSandbox(ctx, e.Ana, next.ID, "linux-claude", true, nil); err != nil {
		t.Fatal(err)
	}
	e.Svc.Wait()
	if got, _ := e.Store.RepoBlueprint(ctx, e.Ana.ID, cp.RepoKey(repo)); got != "maior" {
		t.Fatalf("escolha existente mudou para %q", got)
	}
}

func TestContextoFalaDoPreviewSoQuandoLigado(t *testing.T) {
	for _, on := range []bool{true, false} {
		e := cptest.Setup(t, nil, nil)
		e.Build(cp.Config{AgentKey: cptest.Key, MaxPerUser: 5, Preview: on}, e.Store, e.Prov, nil, nil)
		cptest.RunningSandbox(t, e)
		got := e.Prov.Specs[len(e.Prov.Specs)-1].Env["AGENTD_CONTEXT"]
		if strings.Contains(got, "## Preview das portas") != on {
			t.Errorf("preview %v: %s", on, got)
		}
	}
}
