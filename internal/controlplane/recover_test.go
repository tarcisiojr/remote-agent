package controlplane_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"remote-agents/internal/agenttoken"
	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/provider"
	"remote-agents/internal/controlplane/storetest"
)

func (l *lostEnv) resume(t *testing.T, want cp.SandboxState) cp.Sandbox {
	t.Helper()
	if _, err := l.Svc.Resume(context.Background(), l.Ana, l.sb.ID); err != nil {
		t.Fatal(err)
	}
	return cptest.WaitState(t, l.Env, l.sb.ID, want)
}

func (l *lostEnv) recreated() bool { return slices.Contains(l.Prov.Calls, "recreate "+l.sb.ID) }

func TestRetomarAPerdidaRefazOAmbiente(t *testing.T) {
	l := setupLost(t)
	l.lose(t)
	sb := l.resume(t, cp.StateRunning)
	if sb.ProviderRef != "ref2-"+sb.ID || !strings.Contains(sb.LastError, "fora do workspace se perdeu") {
		t.Errorf("recuperada: %+v", sb)
	}
	spec := l.Prov.Specs[len(l.Prov.Specs)-1]
	if spec.WorkspaceVolume != cp.WorkspaceVolume(sb.ID) || spec.HomeVolume != cp.HomeVolume(sb.ID) || spec.Env[cp.MovedEnv] != sb.ID {
		t.Errorf("spec: %+v", spec)
	}
	if a := l.lastAudit(t); a.Action != "sandbox.recover" || a.Actor != "Ana" {
		t.Errorf("auditoria: %+v", a)
	}
	if view, err := l.Svc.View(context.Background(), l.Ana, sb.ID); err != nil || view.Loss != "" {
		t.Errorf("recuperada, ela não está mais perdida: %v %v", view.Loss, err)
	}
}

// Recriada, a sandbox de uma tarefa continua marcando os commits como dela.
func TestRecriadaMantemAMarcaDaTarefa(t *testing.T) {
	l := setupLost(t)
	if err := l.Store.CreateTask(context.Background(), cp.Task{ID: "tsk-1", OwnerID: l.Ana.ID, SandboxID: l.sb.ID, State: cp.TaskRunning}); err != nil {
		t.Fatal(err)
	}
	l.lose(t)
	l.resume(t, cp.StateRunning)
	if got := l.Prov.Specs[len(l.Prov.Specs)-1].Env["AGENTD_GIT_TRAILERS"]; !strings.Contains(got, "tsk-1") {
		t.Errorf("marca: %q", got)
	}
}

func TestSuspensaQueSumiuTambemEhRecuperada(t *testing.T) {
	ctx := context.Background()
	l := setupLost(t)
	if _, err := l.Svc.Suspend(ctx, l.Ana, l.sb.ID); err != nil {
		t.Fatal(err)
	}
	cptest.WaitState(t, l.Env, l.sb.ID, cp.StateSuspended)
	l.Prov.Remove(l.sb.ProviderRef)
	l.resume(t, cp.StateRunning)
	if !l.recreated() {
		t.Error("deveria refazer o container")
	}
}

func TestRecuperarNaoCopiaOBlueprintNemABase(t *testing.T) {
	ctx := context.Background()
	l := setupLost(t)
	if err := l.Store.CreateBlueprint(ctx, cp.Blueprint{ID: "pronto", Name: "Pronto", SessionInit: "claude", Source: cp.BlueprintSnapshot, TemplateVolume: "ra-tpl-x"}); err != nil {
		t.Fatal(err)
	}
	sb, err := l.Svc.CreateSandbox(ctx, l.Ana, cp.CreateSandboxRequest{Blueprint: "pronto"})
	if err != nil {
		t.Fatal(err)
	}
	l.sb = cptest.WaitState(t, l.Env, sb.ID, cp.StateRunning)
	l.Prov.Instant = true
	l.lose(t)
	l.resume(t, cp.StateRunning)
	spec := l.Prov.Specs[len(l.Prov.Specs)-1]
	if spec.TemplateVolume != "" || spec.Env["AGENTD_REPO_BASE"] != "" {
		t.Errorf("isto escreveria por cima do trabalho: %+v", spec)
	}
}

func TestSemOWorkspaceNaoHaOQueRecuperar(t *testing.T) {
	ctx := context.Background()
	l := setupLost(t)
	if sb := l.lose(t, cp.WorkspaceVolume(l.sb.ID)); cp.LossOf(sb) != cp.LossWorkspace || !strings.Contains(sb.LastError, "confira com quem administra") {
		t.Fatalf("motivo: %q", sb.LastError)
	}
	if sb := l.resume(t, cp.StateFailed); cp.LossOf(sb) != cp.LossWorkspace || l.recreated() {
		t.Errorf("nada pode ser criado: %q %v", sb.LastError, l.Prov.Calls)
	}
	if err := l.Svc.Delete(ctx, l.Ana, l.sb.ID); err != nil {
		t.Fatal(err)
	}
	l.Svc.Wait()
	if _, err := l.Store.GetSandbox(ctx, l.sb.ID); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("apagar continua valendo: %v", err)
	}
}

func TestSemAHomeRecuperaEAvisa(t *testing.T) {
	l := setupLost(t)
	if sb := l.lose(t, cp.HomeVolume(l.sb.ID)); cp.LossOf(sb) != cp.LossHome {
		t.Fatalf("motivo: %q", sb.LastError)
	}
	if sb := l.resume(t, cp.StateRunning); !strings.Contains(sb.LastError, "conversas anteriores") {
		t.Errorf("aviso: %q", sb.LastError)
	}
}

// refusing recusa a recriação com este erro.
type refusing struct {
	*cptest.Provider
	err error
	ref string
}

func (r *refusing) Recreate(context.Context, provider.Spec) (string, error) { return r.ref, r.err }

func TestRecuperacaoQueFalhaPodeSerRepetida(t *testing.T) {
	ctx := context.Background()
	l := setupLost(t)
	l.lose(t)
	r := &refusing{Provider: l.Prov, err: provider.ErrNameTaken}
	l.Build(cp.Config{AgentKeys: agenttoken.Keys{Current: cptest.Key}}, l.Store, r, l.live, nil)
	if sb := l.resume(t, cp.StateFailed); cp.LossOf(sb) != cp.LossContainer || !strings.Contains(sb.LastError, "não é dela") {
		t.Errorf("nome ocupado: %q", sb.LastError)
	}
	r.err = provider.ErrVolumeMissing // sumiu entre a pergunta e a criação
	if sb := l.resume(t, cp.StateFailed); cp.LossOf(sb) != cp.LossWorkspace {
		t.Errorf("workspace: %q", sb.LastError)
	}
	r.err, r.ref = errors.New("não iniciou"), "ref-criada"
	if sb := l.resume(t, cp.StateFailed); sb.ProviderRef != "ref-criada" {
		t.Errorf("o container criado precisa ser lembrado: %+v", sb)
	}
	l.Prov.Remove("ref-criada")
	l.Prov.Fail["volume"] = errors.New("docker fora")
	if sb := l.resume(t, cp.StateFailed); cp.LossOf(sb) != cp.LossContainer || !strings.Contains(sb.LastError, "docker fora") {
		t.Errorf("volumes sem resposta: %q", sb.LastError)
	}
	delete(l.Prov.Fail, "volume")
	l.Build(cp.Config{AgentKeys: agenttoken.Keys{Current: cptest.Key}}, l.Store, l.Prov, l.live, cptest.Secrets{Err: errors.New("cofre fora")})
	if sb := l.resume(t, cp.StateFailed); !strings.Contains(sb.LastError, "cofre fora") || l.recreated() {
		t.Errorf("sem os segredos de agora: %q", sb.LastError)
	}
	l.Build(cp.Config{AgentKeys: agenttoken.Keys{Current: cptest.Key}}, l.Store, l.Prov, l.live, nil)
	l.resume(t, cp.StateRunning)
	if _, err := l.Svc.Resume(ctx, l.Ana, l.sb.ID); !errors.Is(err, cp.ErrInvalidTransition) {
		t.Errorf("já recuperada: %v", err)
	}
}

func TestFaltarOutraCoisaNaoEhPerderOContainer(t *testing.T) {
	l := setupLost(t)
	if _, err := l.Svc.Suspend(context.Background(), l.Ana, l.sb.ID); err != nil {
		t.Fatal(err)
	}
	cptest.WaitState(t, l.Env, l.sb.ID, cp.StateSuspended)
	l.Prov.Fail["start"] = provider.ErrNotFound // a rede dela, por exemplo
	if sb := l.resume(t, cp.StateFailed); l.recreated() || cp.LossOf(sb) != "" {
		t.Errorf("o container existe e não pode ser trocado: %q", sb.LastError)
	}
}

func TestRecuperarSegueAsRegrasDeCriar(t *testing.T) {
	ctx := context.Background()
	t.Run("limite de ligadas", func(t *testing.T) {
		l := setupLost(t)
		l.lose(t)
		cptest.RunningSandbox(t, l.Env)
		setLimits(t, l.Env, func(limits *cp.Limits) { limits.RunningPerUser = 1 })
		var full *cp.RunningLimitError
		if _, err := l.Svc.Resume(ctx, l.Ana, l.sb.ID); !errors.As(err, &full) || l.recreated() {
			t.Errorf("limite: %v", err)
		}
		cptest.WaitState(t, l.Env, l.sb.ID, cp.StateFailed)
	})
	t.Run("dono bloqueado", func(t *testing.T) {
		l := setupLost(t)
		l.lose(t)
		if err := l.Store.SetUserAccess(ctx, l.Ana.ID, cp.RoleDev, true); err != nil {
			t.Fatal(err)
		}
		if _, err := l.Svc.Resume(ctx, l.Ana, l.sb.ID); err == nil || l.recreated() {
			t.Errorf("dono bloqueado: %v", err)
		}
	})
	t.Run("outra pessoa", func(t *testing.T) {
		l := setupLost(t)
		l.lose(t)
		if _, err := l.Svc.Resume(ctx, l.Bia, l.sb.ID); err == nil || l.recreated() {
			t.Errorf("sandbox alheia: %v", err)
		}
	})
	t.Run("blueprint apagado", func(t *testing.T) {
		l := setupLost(t)
		withBigger(t, l.Env)
		sb, err := l.Svc.CreateSandbox(ctx, l.Ana, cp.CreateSandboxRequest{Blueprint: "maior"})
		if err != nil {
			t.Fatal(err)
		}
		l.sb = cptest.WaitState(t, l.Env, sb.ID, cp.StateRunning)
		if err := l.Store.DeleteBlueprint(ctx, "maior"); err != nil {
			t.Fatal(err)
		}
		l.lose(t)
		if sb := l.resume(t, cp.StateFailed); l.recreated() || cp.LossOf(sb) != cp.LossContainer || !strings.Contains(sb.LastError, `o blueprint "maior" foi apagado`) {
			t.Errorf("motivo: %q", sb.LastError)
		}
	})
}

func TestDoisPedidosDeRecuperacao(t *testing.T) {
	ctx := context.Background()
	l := setupLost(t)
	l.lose(t)
	var wg sync.WaitGroup
	errs := make([]error, 8)
	for i := range errs {
		wg.Go(func() { _, errs[i] = l.Svc.Resume(ctx, l.Ana, l.sb.ID) })
	}
	wg.Wait()
	cptest.WaitState(t, l.Env, l.sb.ID, cp.StateRunning)
	ok, created := 0, 0
	for _, err := range errs {
		switch {
		case err == nil:
			ok++
		case !errors.Is(err, cp.ErrConflict) && !errors.Is(err, cp.ErrInvalidTransition):
			t.Errorf("recusa: %v", err)
		}
	}
	for _, call := range l.Prov.Calls {
		if strings.HasPrefix(call, "recreate ") {
			created++
		}
	}
	if ok != 1 || created != 1 {
		t.Errorf("%d pedidos aceitos e %d containers", ok, created)
	}
}

// slow segura a recriação até release.
type slow struct {
	*cptest.Provider
	entered, release chan struct{}
}

func (s *slow) Recreate(ctx context.Context, spec provider.Spec) (string, error) {
	close(s.entered)
	<-s.release
	return s.Provider.Recreate(ctx, spec)
}

func TestApagarNoMeioDaRecuperacaoEspera(t *testing.T) {
	ctx := context.Background()
	l := setupLost(t)
	l.lose(t)
	s := &slow{Provider: l.Prov, entered: make(chan struct{}), release: make(chan struct{})}
	l.Build(cp.Config{AgentKeys: agenttoken.Keys{Current: cptest.Key}}, l.Store, s, l.live, nil)
	if _, err := l.Svc.Resume(ctx, l.Ana, l.sb.ID); err != nil {
		t.Fatal(err)
	}
	select {
	case <-s.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("a recriação não começou")
	}
	if err := l.Svc.Delete(ctx, l.Ana, l.sb.ID); !errors.Is(err, cp.ErrInvalidTransition) {
		t.Errorf("apagar no meio deixaria um container sem dono: %v", err)
	}
	close(s.release)
	cptest.WaitState(t, l.Env, l.sb.ID, cp.StateRunning)
	if err := l.Svc.Delete(ctx, l.Ana, l.sb.ID); err != nil {
		t.Fatal(err)
	}
}

func TestTrocarASuspensaSemWorkspaceNaoEntregaUmVazio(t *testing.T) {
	ctx := context.Background()
	l := setupLost(t)
	withBigger(t, l.Env)
	if _, err := l.Svc.Suspend(ctx, l.Ana, l.sb.ID); err != nil {
		t.Fatal(err)
	}
	cptest.WaitState(t, l.Env, l.sb.ID, cp.StateSuspended)
	l.Prov.Remove(l.sb.ProviderRef, cp.WorkspaceVolume(l.sb.ID))
	var r result
	if _, err := l.Svc.MoveSandbox(ctx, l.Ana, l.sb.ID, "maior", true, r.done); err != nil {
		t.Fatal(err)
	}
	l.Svc.Wait()
	var loss *cp.LossError
	if !errors.As(r.err, &loss) || loss.Loss != cp.LossWorkspace {
		t.Errorf("resultado: %v", r.err)
	}
	cptest.WaitState(t, l.Env, l.sb.ID, cp.StateSuspended)
}

func TestLossErrorGuardaACausa(t *testing.T) {
	cause := errors.New("imagem inexistente")
	err := fmt.Errorf("retomando: %w", &cp.LossError{Loss: cp.LossContainer, Cause: cause})
	if !errors.Is(err, cause) || !strings.Contains(err.Error(), cause.Error()) {
		t.Errorf("a causa se perdeu: %v", err)
	}
	if alone := (&cp.LossError{Loss: cp.LossWorkspace}); !errors.Is(alone, provider.ErrNotFound) {
		t.Errorf("sem causa, é o que não existe no provider: %v", alone)
	}
}

// dying guarda o que está no banco quando a recriação chega ao provider.
type dying struct {
	*cptest.Provider
	db    cp.Store
	saved string
}

func (d *dying) Recreate(ctx context.Context, spec provider.Spec) (string, error) {
	if _, err := d.Provider.Recreate(ctx, spec); err != nil {
		return "", err
	}
	sb, err := d.db.GetSandbox(ctx, spec.SandboxID)
	d.saved = sb.LastError
	return "", errors.Join(err, errors.New("morreu"))
}

// restart liga o control plane de novo no meio da recriação: o container nasceu
// com o nome da sandbox, e a referência não foi guardada.
func (l *lostEnv) restart(t *testing.T, on bool) {
	t.Helper()
	ctx := context.Background()
	d := &dying{Provider: l.Prov, db: l.Store}
	l.Build(cp.Config{AgentKeys: agenttoken.Keys{Current: cptest.Key}}, l.Store, d, l.live, nil)
	l.resume(t, cp.StateFailed)
	err := errors.Join(l.Store.ResumeSandbox(ctx, l.sb.ID, cp.StateFailed, 0),
		l.Store.UpdateSandbox(ctx, l.sb.ID, cp.StateResuming, cp.StateResuming, "", d.saved))
	if err != nil {
		t.Fatal(err)
	}
	l.Prov.Up["ref2-"+l.sb.ID] = on
	l.Build(cp.Config{AgentKeys: agenttoken.Keys{Current: cptest.Key}}, l.Store, l.Prov, l.live, nil)
	if err := l.Svc.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestReinicioNoMeioDaRecriacaoAchaOContainer(t *testing.T) {
	l := setupLost(t)
	l.lose(t, cp.HomeVolume(l.sb.ID))
	l.restart(t, true)
	sb := cptest.WaitState(t, l.Env, l.sb.ID, cp.StateRunning)
	if sb.ProviderRef != "ref2-"+sb.ID || !strings.Contains(sb.LastError, "conversas anteriores") {
		t.Errorf("a que ficou ligada precisa da referência e do aviso: %+v", sb)
	}

	l = setupLost(t)
	l.lose(t)
	l.restart(t, true)
	if sb := cptest.WaitState(t, l.Env, l.sb.ID, cp.StateRunning); !strings.Contains(sb.LastError, "fora do workspace se perdeu") {
		t.Errorf("só o container se perdeu: %q", sb.LastError)
	}

	l = setupLost(t)
	l.lose(t, cp.HomeVolume(l.sb.ID))
	l.restart(t, false)
	sb = cptest.WaitState(t, l.Env, l.sb.ID, cp.StateFailed)
	if sb.ProviderRef != "ref2-"+sb.ID || cp.LossOf(sb) != cp.LossHome {
		t.Errorf("desligada, continua por recuperar: %+v", sb)
	}
	if sb := l.resume(t, cp.StateRunning); !strings.Contains(sb.LastError, "conversas anteriores") {
		t.Errorf("a home que nasceu vazia não é a antiga: %q", sb.LastError)
	}
}

func TestApagarLevaOContainerSemReferencia(t *testing.T) {
	ctx := context.Background()
	l := setupLost(t)
	l.lose(t)
	ref, err := l.Prov.Recreate(ctx, provider.Spec{SandboxID: l.sb.ID})
	if err != nil {
		t.Fatal(err)
	}
	l.Prov.Fail["find"] = errors.New("docker fora")
	if err := l.Svc.Delete(ctx, l.Ana, l.sb.ID); err != nil {
		t.Fatal(err)
	}
	l.Svc.Wait()
	if _, err := l.Store.GetSandbox(ctx, l.sb.ID); err != nil {
		t.Fatalf("sem saber do container, ela não pode sumir da lista: %v", err)
	}
	delete(l.Prov.Fail, "find")
	if err := l.Svc.Delete(ctx, l.Ana, l.sb.ID); err != nil {
		t.Fatal(err)
	}
	l.Svc.Wait()
	if _, err := l.Store.GetSandbox(ctx, l.sb.ID); !errors.Is(err, cp.ErrNotFound) || !slices.Contains(l.Prov.Calls, "delete "+ref) {
		t.Errorf("o container novo prenderia os volumes: %v %v", err, l.Prov.Calls)
	}
}

// halfway cria a home e falha, como um container que não inicia.
type halfway struct {
	*cptest.Provider
	fail bool
}

func (h *halfway) Recreate(ctx context.Context, spec provider.Spec) (string, error) {
	ref, err := h.Provider.Recreate(ctx, spec)
	if h.fail {
		h.Remove(ref)
		return "", errors.New("não iniciou")
	}
	return ref, err
}

func TestAHomePerdidaEhAvisadaNaSegundaTentativa(t *testing.T) {
	l := setupLost(t)
	l.lose(t, cp.HomeVolume(l.sb.ID))
	h := &halfway{Provider: l.Prov, fail: true}
	l.Build(cp.Config{AgentKeys: agenttoken.Keys{Current: cptest.Key}}, l.Store, h, l.live, nil)
	for range 2 {
		if sb := l.resume(t, cp.StateFailed); cp.LossOf(sb) != cp.LossHome {
			t.Fatalf("a perda precisa continuar registrada: %q", sb.LastError)
		}
	}
	h.fail = false
	if sb := l.resume(t, cp.StateRunning); !strings.Contains(sb.LastError, "conversas anteriores") {
		t.Errorf("aviso: %q", sb.LastError)
	}
}

func TestProviderForaDoArNaoApagaAPerda(t *testing.T) {
	l := setupLost(t)
	l.lose(t, cp.HomeVolume(l.sb.ID))
	l.Prov.Fail["start"], l.Prov.Fail["volume"] = errors.New("docker fora"), errors.New("docker fora")
	l.Prov.Gone[l.sb.ProviderRef] = false
	if sb := l.resume(t, cp.StateFailed); cp.LossOf(sb) != cp.LossHome || !strings.Contains(sb.LastError, "docker fora") {
		t.Errorf("motivo: %q", sb.LastError)
	}
}

func TestSemConferirOsVolumesNaoSeDizQueFicaram(t *testing.T) {
	l := setupLost(t)
	if _, err := l.Svc.Suspend(context.Background(), l.Ana, l.sb.ID); err != nil {
		t.Fatal(err)
	}
	cptest.WaitState(t, l.Env, l.sb.ID, cp.StateSuspended)
	l.Prov.Remove(l.sb.ProviderRef)
	l.Prov.Fail["volume"] = errors.New("docker fora")
	if sb := l.resume(t, cp.StateFailed); cp.LossOf(sb) != "" || strings.Contains(sb.LastError, "guardad") || !strings.Contains(sb.LastError, "docker fora") {
		t.Errorf("motivo: %q", sb.LastError)
	}
}

// Como o Kubernetes, em que os PVCs somem com o StatefulSet no lugar.
func TestVolumesQueSomemComOContainerNoLugar(t *testing.T) {
	ctx := context.Background()
	for name, tt := range map[string]struct {
		change func(l *lostEnv)
		want   cp.SandboxState
		loss   cp.Loss
		text   string
	}{
		"workspace": {func(l *lostEnv) { l.Prov.Remove(cp.WorkspaceVolume(l.sb.ID)) }, cp.StateFailed, cp.LossWorkspace, "confira com quem administra"},
		"home":      {func(l *lostEnv) { l.Prov.Remove(cp.HomeVolume(l.sb.ID)) }, cp.StateRunning, "", "conversas anteriores"},
		"removendo": {func(l *lostEnv) { l.Prov.Fail["volume"] = provider.ErrRemoving }, cp.StateFailed, "", "tente de novo"},
	} {
		t.Run(name, func(t *testing.T) {
			l := setupLost(t)
			if _, err := l.Svc.Suspend(ctx, l.Ana, l.sb.ID); err != nil {
				t.Fatal(err)
			}
			cptest.WaitState(t, l.Env, l.sb.ID, cp.StateSuspended)
			l.Prov.Fail["start"] = errors.New("prazo esgotado")
			tt.change(l)
			if sb := l.resume(t, tt.want); cp.LossOf(sb) != tt.loss || !strings.Contains(sb.LastError, tt.text) {
				t.Errorf("motivo: %q", sb.LastError)
			}
		})
	}
}

func TestTrocarSemAHomeNaoAEntregaVazia(t *testing.T) {
	ctx := context.Background()
	l := setupLost(t)
	withBigger(t, l.Env)
	if _, err := l.Svc.Suspend(ctx, l.Ana, l.sb.ID); err != nil {
		t.Fatal(err)
	}
	cptest.WaitState(t, l.Env, l.sb.ID, cp.StateSuspended)
	l.Prov.Remove(l.sb.ProviderRef, cp.HomeVolume(l.sb.ID))
	var r result
	if _, err := l.Svc.MoveSandbox(ctx, l.Ana, l.sb.ID, "maior", true, r.done); err != nil {
		t.Fatal(err)
	}
	l.Svc.Wait()
	var loss *cp.LossError
	if !errors.As(r.err, &loss) || loss.Loss != cp.LossHome {
		t.Errorf("resultado: %v", r.err)
	}
}

// Recuperar é criar de novo: o repositório retirado das listas não volta a ter
// um agente, e liberá-lo devolve a sandbox com tudo.
func TestRecuperarPassaPelaListaDeRepositorios(t *testing.T) {
	ctx := context.Background()
	l := setupLost(t)
	l.sb = cptest.RunningSandboxOn(t, l.Env, l.Ana, autoRepo)
	l.lose(t, cp.HomeVolume(l.sb.ID))
	before := len(l.Prov.Specs)
	if err := cptest.SetOrganizationRepos(ctx, l.Store, cp.RepoRule{}); err != nil {
		t.Fatal(err)
	}
	if sb := l.resume(t, cp.StateFailed); cp.LossOf(sb) != cp.LossHome || !strings.Contains(sb.LastError, "a organização não deixa") {
		t.Errorf("motivo: %q", sb.LastError)
	}
	if l.recreated() || len(l.Prov.Specs) != before || !l.Prov.Gone[cp.HomeVolume(l.sb.ID)] {
		t.Errorf("nada pode ser criado: %v", l.Prov.Calls)
	}
	if err := cptest.SetOrganizationRepos(ctx, l.Store, cp.RepoRule{All: true}); err != nil {
		t.Fatal(err)
	}
	if sb := l.resume(t, cp.StateRunning); !strings.Contains(sb.LastError, "conversas anteriores") {
		t.Errorf("liberado, volta, e diz o que se perdeu: %q", sb.LastError)
	}
}

func TestOOriginalQueVoltaNaoPerdeuNada(t *testing.T) {
	l := setupLost(t)
	l.lose(t, cp.HomeVolume(l.sb.ID))
	l.Prov.Fail["start"] = errors.New("docker fora") // uma falha antes não muda isso
	l.Prov.Gone = map[string]bool{}
	l.resume(t, cp.StateFailed)
	delete(l.Prov.Fail, "start")
	if sb := l.resume(t, cp.StateRunning); sb.LastError != "" || l.recreated() {
		t.Errorf("o container original ligou, com a home dele: %q", sb.LastError)
	}
}

func TestVolumeIncertoNaoEhDadoComoGuardado(t *testing.T) {
	// use-sandbox-actions.tsx procura esta frase em lastError.
	if got := provider.ErrVolumeDoubt.Error(); !strings.HasPrefix(got, "não dá para saber se o volume é o original") || !strings.Contains(got, "mesmo vazio") {
		t.Errorf("a interface não reconheceria a dúvida: %q", got)
	}
	for _, cause := range []error{provider.ErrRemoving, provider.ErrVolumeDoubt} {
		l := setupLost(t)
		l.lose(t)
		l.Build(cp.Config{AgentKeys: agenttoken.Keys{Current: cptest.Key}}, l.Store, &refusing{Provider: l.Prov, err: cause}, l.live, nil)
		sb := l.resume(t, cp.StateFailed)
		if cp.LossOf(sb) != cp.LossContainer || strings.Contains(sb.LastError, "guardad") || !strings.Contains(sb.LastError, cause.Error()) {
			t.Errorf("%v: %q", cause, sb.LastError)
		}
	}
	l := setupLost(t)
	l.lose(t)
	l.Prov.Fail["volume"] = provider.ErrRemoving
	if sb := l.resume(t, cp.StateFailed); cp.LossOf(sb) != cp.LossContainer || strings.Contains(sb.LastError, "guardad") {
		t.Errorf("PVC em remoção: %q", sb.LastError)
	}
}

// A home foi refeita, vazia, numa tentativa que falhou. Se o workspace some e é
// restaurado depois, ela não pode passar pela antiga.
func TestAHomePerdidaNaoEhEsquecidaComOWorkspace(t *testing.T) {
	ws := func(l *lostEnv) string { return cp.WorkspaceVolume(l.sb.ID) }
	for name, meanwhile := range map[string]func(t *testing.T, l *lostEnv){
		"restaurado": func(*testing.T, *lostEnv) {},
		"com uma falha antes": func(t *testing.T, l *lostEnv) {
			l.Prov.Fail["volume"] = errors.New("docker fora")
			l.resume(t, cp.StateFailed)
			delete(l.Prov.Fail, "volume")
		},
		"o workspace some duas vezes": func(t *testing.T, l *lostEnv) {
			setRepos(t, l, cp.RepoRule{})
			l.resume(t, cp.StateFailed)
			l.Prov.Remove(ws(l))
			l.resume(t, cp.StateFailed)
			delete(l.Prov.Gone, ws(l))
			setRepos(t, l, cp.RepoRule{All: true})
		},
	} {
		t.Run(name, func(t *testing.T) {
			l := setupLost(t)
			l.sb = cptest.RunningSandboxOn(t, l.Env, l.Ana, autoRepo)
			l.lose(t, cp.HomeVolume(l.sb.ID))
			h := &halfway{Provider: l.Prov, fail: true}
			l.Build(cp.Config{AgentKeys: agenttoken.Keys{Current: cptest.Key}}, l.Store, h, l.live, nil)
			l.resume(t, cp.StateFailed) // cria a home, vazia, e falha
			h.fail = false
			l.Prov.Remove(ws(l))
			if sb := l.resume(t, cp.StateFailed); cp.LossOf(sb) != cp.LossWorkspace {
				t.Fatalf("motivo: %q", sb.LastError)
			}
			delete(l.Prov.Gone, ws(l))
			meanwhile(t, l)
			if sb := l.resume(t, cp.StateRunning); !strings.Contains(sb.LastError, "conversas anteriores") {
				t.Errorf("a home vazia passou pela antiga: %q", sb.LastError)
			}
		})
	}
}

func setRepos(t *testing.T, l *lostEnv, rule cp.RepoRule) {
	t.Helper()
	if err := cptest.SetOrganizationRepos(context.Background(), l.Store, rule); err != nil {
		t.Fatal(err)
	}
}

// A dúvida sobre o volume vale até a sandbox ligar: nem outra falha nem uma queda
// da plataforma a apagam.
func TestADuvidaSobreOVolumeNaoEhEsquecida(t *testing.T) {
	ctx := context.Background()
	build := func(l *lostEnv, prov provider.Provider) {
		l.Build(cp.Config{AgentKeys: agenttoken.Keys{Current: cptest.Key}}, l.Store, prov, l.live, nil)
	}
	inDoubt := func(t *testing.T, sb cp.Sandbox, cause string) {
		t.Helper()
		if !cp.VolumeInDoubt(sb) || strings.Contains(sb.LastError, "guardad") || !strings.Contains(sb.LastError, cause) {
			t.Fatalf("a dúvida e o motivo (%s) precisam aparecer: %q", cause, sb.LastError)
		}
		if n := strings.Count(sb.LastError, provider.ErrVolumeDoubt.Error()); n != 1 {
			t.Errorf("dita %d vezes: %q", n, sb.LastError)
		}
	}
	doubtful := func(t *testing.T) *lostEnv {
		l := setupLost(t)
		l.lose(t)
		build(l, &refusing{Provider: l.Prov, err: provider.ErrVolumeDoubt})
		inDoubt(t, l.resume(t, cp.StateFailed), "")
		return l
	}

	t.Run("outra falha", func(t *testing.T) {
		l := doubtful(t)
		build(l, &refusing{Provider: l.Prov, err: errors.New("docker fora")})
		for range 2 {
			inDoubt(t, l.resume(t, cp.StateFailed), "docker fora")
		}
		build(l, l.Prov)
		if sb := l.resume(t, cp.StateRunning); cp.VolumeInDoubt(sb) {
			t.Errorf("a pessoa conferiu e retomou: %q", sb.LastError)
		}
	})
	t.Run("queda no meio", func(t *testing.T) {
		l := doubtful(t)
		l.restart(t, false)
		inDoubt(t, cptest.WaitState(t, l.Env, l.sb.ID, cp.StateFailed), "operação interrompida")
	})
	t.Run("o workspace some", func(t *testing.T) {
		l := doubtful(t)
		l.Prov.Remove(cp.WorkspaceVolume(l.sb.ID))
		if sb := l.resume(t, cp.StateFailed); cp.VolumeInDoubt(sb) || cp.LossOf(sb) != cp.LossWorkspace {
			t.Errorf("sem volume, não há dúvida sobre ele: %q", sb.LastError)
		}
	})
	t.Run("sem perda registrada", func(t *testing.T) {
		l := setupLost(t)
		if _, err := l.Svc.Suspend(ctx, l.Ana, l.sb.ID); err != nil {
			t.Fatal(err)
		}
		cptest.WaitState(t, l.Env, l.sb.ID, cp.StateSuspended)
		l.Prov.Fail["start"] = provider.ErrVolumeDoubt
		inDoubt(t, l.resume(t, cp.StateFailed), "")
		l.Prov.Fail["start"] = errors.New("docker fora")
		inDoubt(t, l.resume(t, cp.StateFailed), "docker fora")
	})
}

// partial refaz a home e o container, que não chega a ligar.
type partial struct{ *cptest.Provider }

func (p *partial) Recreate(ctx context.Context, spec provider.Spec) (string, error) {
	ref, err := p.Provider.Recreate(ctx, spec)
	return ref, errors.Join(err, errors.New("não iniciou"))
}

func TestAHomeRefeitaEhAvisadaMesmoSemRecriarDeNovo(t *testing.T) {
	setup := func(t *testing.T) *lostEnv {
		l := setupLost(t)
		l.lose(t, cp.HomeVolume(l.sb.ID))
		l.Build(cp.Config{AgentKeys: agenttoken.Keys{Current: cptest.Key}}, l.Store, &partial{l.Prov}, l.live, nil)
		l.resume(t, cp.StateFailed)
		return l
	}
	warned := func(t *testing.T, l *lostEnv) {
		t.Helper()
		l.Build(cp.Config{AgentKeys: agenttoken.Keys{Current: cptest.Key}}, l.Store, l.Prov, l.live, nil)
		if sb := l.resume(t, cp.StateRunning); !strings.Contains(sb.LastError, "conversas anteriores") {
			t.Errorf("a home vazia passou pela antiga: %q", sb.LastError)
		}
	}
	t.Run("o container refeito liga depois", func(t *testing.T) {
		l := setup(t)
		l.Prov.Fail["start"] = errors.New("volume não montou")
		l.Prov.Remove(cp.WorkspaceVolume(l.sb.ID))
		if sb := l.resume(t, cp.StateFailed); cp.LossOf(sb) != cp.LossWorkspace {
			t.Fatalf("motivo: %q", sb.LastError)
		}
		delete(l.Prov.Fail, "start")
		delete(l.Prov.Gone, cp.WorkspaceVolume(l.sb.ID))
		warned(t, l)
	})
	t.Run("o workspace some durante a recriação", func(t *testing.T) {
		l := setup(t)
		l.Prov.Remove("ref2-" + l.sb.ID)
		l.Build(cp.Config{AgentKeys: agenttoken.Keys{Current: cptest.Key}}, l.Store, &refusing{Provider: l.Prov, err: provider.ErrVolumeMissing}, l.live, nil)
		if sb := l.resume(t, cp.StateFailed); cp.LossOf(sb) != cp.LossWorkspace {
			t.Fatalf("motivo: %q", sb.LastError)
		}
		warned(t, l)
	})
}

// cut chama before quando a exclusão procura o container.
type cut struct {
	*cptest.Provider
	before func()
}

func (c *cut) Find(ctx context.Context, id string) (string, error) {
	c.before()
	return c.Provider.Find(ctx, id)
}

// Apagar pode falhar, ou a plataforma cair no meio: o que se sabia da sandbox
// continua valendo.
func TestApagarQueFalhaNaoEsqueceOQueSeSabia(t *testing.T) {
	ctx := context.Background()
	for name, tt := range map[string]struct {
		volumes []string
		refuse  error
		check   func(sb cp.Sandbox) bool
	}{
		"dúvida":       {nil, provider.ErrVolumeDoubt, cp.VolumeInDoubt},
		"home refeita": {[]string{"home"}, errors.New("não iniciou"), func(sb cp.Sandbox) bool { return cp.LossOf(sb) == cp.LossHome }},
	} {
		for how, interrupt := range map[string]func(t *testing.T, l *lostEnv){
			"a exclusão falha": func(t *testing.T, l *lostEnv) {
				if err := l.Svc.Delete(ctx, l.Ana, l.sb.ID); err != nil {
					t.Fatal(err)
				}
				l.Svc.Wait()
			},
			"queda no meio": func(t *testing.T, l *lostEnv) {
				db := storetest.NewFaulty(l.Store)
				// Morre depois de começar e antes de gravar a falha.
				dead := &cut{Provider: l.Prov, before: func() { db.Fail("UpdateSandbox") }}
				l.Build(cp.Config{AgentKeys: agenttoken.Keys{Current: cptest.Key}}, db, dead, l.live, nil)
				if err := l.Svc.Delete(ctx, l.Ana, l.sb.ID); err != nil {
					t.Fatal(err)
				}
				l.Svc.Wait()
				l.Build(cp.Config{AgentKeys: agenttoken.Keys{Current: cptest.Key}}, l.Store, l.Prov, l.live, nil)
				if sb, err := l.Store.GetSandbox(ctx, l.sb.ID); err != nil || sb.State != cp.StateDeleting {
					t.Fatalf("a queda deveria deixá-la sendo apagada: %v %v", sb.State, err)
				}
				if err := l.Svc.Reconcile(ctx); err != nil {
					t.Fatal(err)
				}
			},
		} {
			t.Run(name+", "+how, func(t *testing.T) {
				l := setupLost(t)
				var volumes []string
				if len(tt.volumes) > 0 {
					volumes = append(volumes, cp.HomeVolume(l.sb.ID))
				}
				l.lose(t, volumes...)
				l.Build(cp.Config{AgentKeys: agenttoken.Keys{Current: cptest.Key}}, l.Store, &refusing{Provider: l.Prov, err: tt.refuse}, l.live, nil)
				l.resume(t, cp.StateFailed)
				l.Build(cp.Config{AgentKeys: agenttoken.Keys{Current: cptest.Key}}, l.Store, l.Prov, l.live, nil)
				l.Prov.Fail["find"] = errors.New("docker fora")
				interrupt(t, l)
				sb := cptest.WaitState(t, l.Env, l.sb.ID, cp.StateFailed)
				if !tt.check(sb) {
					t.Errorf("esquecido: %q", sb.LastError)
				}
			})
		}
	}
}

// Alguém restaurou uma cópia por cima do volume que nasceu vazio: ela não é usada,
// e quem for apagar a sandbox precisa saber que vai junto.
func TestAPerdaCitaOVolumeQueHaNoLugar(t *testing.T) {
	l := setupLost(t)
	ws := cp.WorkspaceVolume(l.sb.ID)
	said := func(sb cp.Sandbox, want bool) {
		t.Helper()
		got := strings.Contains(sb.LastError, "O volume "+ws+" nasceu vazio") && strings.Contains(sb.LastError, "apagar a sandbox leva")
		if cp.LossOf(sb) != cp.LossWorkspace || got != want {
			t.Errorf("cita o volume = %v, esperado %v: %q", got, want, sb.LastError)
		}
	}
	l.Prov.Replaced[ws] = true
	said(l.lose(t), true)
	said(l.resume(t, cp.StateFailed), true)
	if l.recreated() {
		t.Error("nada pode ser refeito sobre ele")
	}
	l.Prov.Fail["start"], l.Prov.Fail["volume"] = errors.New("docker fora"), errors.New("docker fora")
	said(l.resume(t, cp.StateFailed), true) // sem resposta, vale o que se sabia
	clear(l.Prov.Fail)
	delete(l.Prov.Replaced, ws)
	l.Prov.Remove(ws)
	said(l.resume(t, cp.StateFailed), false)
}

// Uma sandbox pode ter sido marcada por uma versão com outro fim de frase.
func TestADuvidaEhReconhecidaPeloComeco(t *testing.T) {
	if !strings.HasPrefix(provider.ErrVolumeDoubt.Error(), provider.VolumeDoubtText) || !cp.VolumeInDoubt(cp.Sandbox{LastError: "x: " + provider.VolumeDoubtText + "; outro fim"}) {
		t.Error("o fim da frase não pode contar")
	}
}
