package controlplane_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"remote-agents/internal/agenttoken"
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
	// Direto no banco: a suspensão de verdade poderia terminar antes da troca.
	if err := e.Store.UpdateSandbox(ctx, sb.ID, cp.StateRunning, cp.StateSuspending, "", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Svc.MoveSandbox(ctx, e.Ana, sb.ID, "maior", true, nil); !errors.Is(err, cp.ErrConflict) {
		t.Fatalf("no meio de uma operação: %v", err)
	}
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
	text := cp.ResourcesContext("Grande", cp.ResourcesOf(cp.Blueprint{MemoryMB: 1536, DiskGB: 30, Docker: true}))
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
		e.Build(cp.Config{AgentKeys: agenttoken.Keys{Current: cptest.Key}, MaxPerUser: 5, Preview: on}, e.Store, e.Prov, nil, nil)
		cptest.RunningSandbox(t, e)
		got := e.Prov.Specs[len(e.Prov.Specs)-1].Env["AGENTD_CONTEXT"]
		if strings.Contains(got, "## Preview das portas") != on {
			t.Errorf("preview %v: %s", on, got)
		}
	}
}

// A troca leva o que a pessoa escolheu, enquanto ainda couber; o que se perde, o
// dono fica sabendo.
func TestTrocarDeSandboxLevaAsEscolhas(t *testing.T) {
	ctx := context.Background()
	for name, c := range map[string]struct {
		size   string
		keepOn int64 // o máximo permitido na hora da troca
		want   string
		kept   bool
		lost   []string
	}{
		"cabe":                 {"Grande", 7200, "Grande", true, nil},
		"menor que o destino":  {"Pequeno", 7200, "", true, []string{"o tamanho Pequeno"}},
		"manter ligada sumiu":  {"Grande", 0, "Grande", false, []string{"mantê-la ligada"}},
		"nada do que escolheu": {"Pequeno", 0, "", false, []string{"o tamanho Pequeno", "mantê-la ligada"}},
	} {
		t.Run(name, func(t *testing.T) {
			e := cptest.Setup(t, nil, nil)
			withBigger(t, e)
			sent := &chat{}
			e.Svc.UseNotifier(sent, "")
			limits := func(keepOn int64) {
				setLimits(t, e, func(l *cp.Limits) {
					l.KeepOnMax = keepOn
					l.Sizes = []cp.Size{{Name: "Pequeno", CPUs: 1, MemoryMB: 1024}, {Name: "Grande", CPUs: 8, MemoryMB: 16384}}
				})
			}
			limits(7200)
			old := cptest.RunningSandbox(t, e)
			if err := errors.Join(e.Svc.ResizeSandbox(ctx, e.Ana, old.ID, c.size), e.Svc.KeepOn(ctx, e.Ana, old.ID, time.Hour)); err != nil {
				t.Fatal(err)
			}
			limits(c.keepOn)
			moved, err := e.Svc.MoveSandbox(ctx, e.Ana, old.ID, "maior", true, nil)
			if err != nil {
				t.Fatal(err)
			}
			e.Svc.Wait()
			got, err := e.Store.GetSandbox(ctx, moved.ID)
			if err != nil || got.Size != c.want || (got.KeepOnUntil != nil) != c.kept || (got.KeepOnSince != nil) != c.kept {
				t.Fatalf("%+v %v", got, err)
			}
			text := strings.Join(sent.all(), " ")
			if (text != "") != (len(c.lost) > 0) {
				t.Fatalf("aviso: %q", text)
			}
			for _, want := range c.lost {
				if !strings.Contains(text, want) {
					t.Errorf("aviso sem %q: %q", want, text)
				}
			}
		})
	}
}

func TestTrocaQueFalhaNaoDizQueMudou(t *testing.T) {
	ctx := context.Background()
	e := cptest.Setup(t, nil, nil)
	withBigger(t, e)
	sent := &chat{}
	e.Svc.UseNotifier(sent, "")
	setLimits(t, e, func(l *cp.Limits) { l.Sizes = []cp.Size{{Name: "Pequeno", CPUs: 1, MemoryMB: 1024}} })
	old := cptest.RunningSandbox(t, e)
	if err := e.Svc.ResizeSandbox(ctx, e.Ana, old.ID, "Pequeno"); err != nil {
		t.Fatal(err)
	}
	e.Prov.Fail["copy"] = errors.New("disco cheio")
	if _, err := e.Svc.MoveSandbox(ctx, e.Ana, old.ID, "maior", true, nil); err != nil {
		t.Fatal(err)
	}
	e.Svc.Wait()
	if got := sent.all(); len(got) != 0 {
		t.Fatalf("a troca não aconteceu: %v", got)
	}
}

// Quem conduziu a anterior continua constando: os commits vão junto.
func TestTrocarDeSandboxLevaQuemConduziu(t *testing.T) {
	ctx := context.Background()
	e := cptest.Setup(t, nil, nil)
	withBigger(t, e)
	old := cptest.RunningSandbox(t, e)
	now := time.Now().UTC()
	if _, err := e.Store.PutSessionDrive(ctx, cp.SessionDrive{ID: "drv-1", SandboxID: old.ID, Session: "main", ShareID: "shr", UserID: e.Bia.ID, CreatedAt: now, ExpiresAt: now.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if err := e.Store.MarkDriveTyped(ctx, "drv-1", now); err != nil {
		t.Fatal(err)
	}
	var r result
	moved, err := e.Svc.MoveSandbox(ctx, e.Ana, old.ID, "maior", true, r.done)
	if err != nil {
		t.Fatal(err)
	}
	e.Svc.Wait()
	if r.err != nil {
		t.Fatal(r.err)
	}
	if people, err := e.Store.SandboxDrivers(ctx, moved.ID); err != nil || len(people) != 1 || people[0].ID != e.Bia.ID {
		t.Errorf("quem conduziu: %+v %v", people, err)
	}
	if open, err := e.Store.SessionDrives(ctx, cp.DriveFilter{}); err != nil || len(open) != 0 {
		t.Errorf("o controle passou para a sandbox nova: %+v %v", open, err)
	}
}
