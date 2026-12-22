package controlplane_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"remote-agents/internal/agenttoken"
	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/provider"
	"remote-agents/internal/controlplane/storetest"
)

// lostEnv é uma sandbox rodando sem conexão, depois da primeira rodada, que
// confere todas.
type lostEnv struct {
	cptest.Env
	live  *cptest.Live
	clock *clock
	check *cp.LostCheck
	sb    cp.Sandbox
}

func setupLost(t *testing.T) *lostEnv {
	t.Helper()
	l := &lostEnv{live: &cptest.Live{}, clock: &clock{at: time.Now()}}
	l.Env = cptest.Setup(t, l.live, nil)
	l.Svc.UseClock(l.clock.now)
	l.sb = cptest.RunningSandbox(t, l.Env)
	l.check = l.Svc.NewLostCheck()
	l.round(t)
	return l
}

func (l *lostEnv) round(t *testing.T) {
	t.Helper()
	if err := l.check.Round(context.Background()); err != nil {
		t.Fatal(err)
	}
	l.clock.add(30 * time.Second)
}

// lose remove o container por fora e deixa a plataforma perceber.
func (l *lostEnv) lose(t *testing.T, volumes ...string) cp.Sandbox {
	t.Helper()
	l.Prov.Remove(append(volumes, l.sb.ProviderRef)...)
	l.round(t) // a conta começa quando se vê que ela está sem conexão
	l.clock.add(3 * time.Minute)
	l.round(t)
	l.round(t)
	return cptest.WaitState(t, l.Env, l.sb.ID, cp.StateFailed)
}

func (l *lostEnv) lastAudit(t *testing.T) cp.AuditEntry {
	t.Helper()
	page, err := l.Store.PageAudit(context.Background(), cp.PageQuery{Limit: 1})
	if err != nil || len(page) == 0 {
		t.Fatalf("auditoria: %v %v", page, err)
	}
	return page[0]
}

func TestContainerRemovidoPorForaEhPercebido(t *testing.T) {
	l := setupLost(t)
	l.Prov.Remove(l.sb.ProviderRef)
	l.round(t)
	l.round(t)
	cptest.WaitState(t, l.Env, l.sb.ID, cp.StateRunning) // sem conexão há menos de 2 min
	l.clock.add(2 * time.Minute)
	l.round(t)
	cptest.WaitState(t, l.Env, l.sb.ID, cp.StateRunning) // uma conferência só não basta
	l.round(t)
	sb := cptest.WaitState(t, l.Env, l.sb.ID, cp.StateFailed)
	if cp.LossOf(sb) != cp.LossContainer || !strings.Contains(sb.LastError, "retome-a") {
		t.Errorf("motivo: %q", sb.LastError)
	}
	if a := l.lastAudit(t); a.Action != "sandbox.lost" || a.Actor != "Plataforma" || a.Detail != "perdido=container" {
		t.Errorf("auditoria: %+v", a)
	}
	view, err := l.Svc.View(context.Background(), l.Ana, sb.ID)
	if err != nil || view.Loss != cp.LossContainer {
		t.Errorf("a interface precisa saber o que houve: %+v %v", view.Loss, err)
	}
}

func TestPrazoDaPerdaEhOConfigurado(t *testing.T) {
	l := setupLost(t)
	l.Env.Build(cp.Config{AgentKeys: agenttoken.Keys{Current: cptest.Key}, LostAfter: 10 * time.Minute}, l.Store, l.Prov, l.live, nil)
	l.Svc.UseClock(l.clock.now)
	l.check = l.Svc.NewLostCheck()
	l.round(t) // confere todas, e ainda a encontra
	l.Prov.Remove(l.sb.ProviderRef)
	l.clock.add(5 * time.Minute)
	l.round(t)
	l.round(t)
	cptest.WaitState(t, l.Env, l.sb.ID, cp.StateRunning) // passou o padrão, mas não o configurado
	l.clock.add(5 * time.Minute)
	l.round(t)
	l.round(t)
	cptest.WaitState(t, l.Env, l.sb.ID, cp.StateFailed)
}

func TestOInicioConfereTodasMesmoAsConectadas(t *testing.T) {
	l := setupLost(t)
	l.Prov.Remove(l.sb.ProviderRef)
	l.check = l.Svc.NewLostCheck()
	l.round(t)
	cptest.WaitState(t, l.Env, l.sb.ID, cp.StateRunning)
	l.round(t)
	cptest.WaitState(t, l.Env, l.sb.ID, cp.StateFailed)
}

func TestContainerParadoPorForaViraSuspensa(t *testing.T) {
	ctx := context.Background()
	l := setupLost(t)
	if err := l.Prov.Stop(ctx, l.sb.ProviderRef); err != nil {
		t.Fatal(err)
	}
	l.clock.add(3 * time.Minute)
	l.round(t)
	l.round(t)
	sb := cptest.WaitState(t, l.Env, l.sb.ID, cp.StateSuspended)
	// Ninguém perguntou pelo trabalho: a limpeza não pode tomá-lo por enviado.
	if sb.Work != cp.WorkUnknown || sb.SuspendedAt == nil {
		t.Errorf("suspensa: %+v", sb)
	}
	if a := l.lastAudit(t); a.Action != "sandbox.stopped_outside" {
		t.Errorf("auditoria: %+v", a)
	}
	if _, err := l.Svc.Resume(ctx, l.Ana, sb.ID); err != nil {
		t.Fatal(err)
	}
	cptest.WaitState(t, l.Env, sb.ID, cp.StateRunning)
	if slices.Contains(l.Prov.Calls, "recreate "+sb.ID) {
		t.Error("o container existe: basta ligar")
	}
}

func TestNaDuvidaNadaMuda(t *testing.T) {
	ctx := context.Background()
	tests := map[string]func(t *testing.T, l *lostEnv){
		"provider fora do ar por minutos": func(t *testing.T, l *lostEnv) {
			l.Prov.Fail["stopped"] = errors.New("docker fora")
			for range 20 {
				if err := l.check.Round(ctx); err == nil {
					t.Fatal("a falha deveria aparecer")
				}
				l.clock.add(30 * time.Second)
			}
		},
		"a falha entre duas conferências recomeça a conta": func(t *testing.T, l *lostEnv) {
			l.Prov.Remove(l.sb.ProviderRef)
			for range 3 {
				delete(l.Prov.Fail, "stopped")
				l.round(t)
				l.Prov.Fail["stopped"] = errors.New("docker fora")
				_ = l.check.Round(ctx)
			}
		},
		"volumes sem resposta": func(t *testing.T, l *lostEnv) {
			l.Prov.Remove(l.sb.ProviderRef)
			l.Prov.Fail["volume"] = errors.New("docker fora")
			for range 4 {
				_ = l.check.Round(ctx)
			}
		},
		"rodando sem conexão": func(t *testing.T, l *lostEnv) {
			l.round(t)
			l.round(t)
		},
		"conectada": func(t *testing.T, l *lostEnv) {
			l.live.Connected = []cp.LiveSandbox{{ID: l.sb.ID}}
			l.Prov.Remove(l.sb.ProviderRef)
			l.round(t)
			l.round(t)
		},
		"Relay fora do ar": func(t *testing.T, l *lostEnv) {
			l.Prov.Remove(l.sb.ProviderRef)
			l.live.Err = errors.New("relay fora")
			for range 4 {
				if err := l.check.Round(ctx); err == nil {
					t.Fatal("a falha deveria aparecer")
				}
			}
		},
	}
	for name, change := range tests {
		t.Run(name, func(t *testing.T) {
			l := setupLost(t)
			l.clock.add(3 * time.Minute)
			change(t, l)
			cptest.WaitState(t, l.Env, l.sb.ID, cp.StateRunning)
		})
	}
}

func TestProviderForaDoArNaoSeguraARodada(t *testing.T) {
	ctx := context.Background()
	l := setupLost(t)
	l.Build(cp.Config{AgentKeys: agenttoken.Keys{Current: cptest.Key}, MaxPerUser: 10}, l.Store, l.Prov, l.live, nil)
	for range 5 {
		cptest.RunningSandbox(t, l.Env)
	}
	l.Prov.Fail["stopped"] = errors.New("docker fora")
	l.Prov.Calls = nil
	if err := l.Svc.NewLostCheck().Round(ctx); err == nil || len(l.Prov.Calls) != 3 {
		t.Fatalf("depois de 3 falhas, espera a próxima rodada: %v %v", err, l.Prov.Calls)
	}
}

// meddler mexe na sandbox enquanto o provider responde.
type meddler struct {
	*cptest.Provider
	meddle func()
}

func (m *meddler) Stopped(ctx context.Context, ref string) (bool, error) {
	stopped, err := m.Provider.Stopped(ctx, ref)
	if m.meddle != nil {
		m.meddle()
	}
	return stopped, err
}

func TestQuemMexeDuranteAConferenciaGanha(t *testing.T) {
	ctx := context.Background()
	for name, tt := range map[string]struct {
		meddle func(l *lostEnv) error
		want   cp.SandboxState
	}{
		"suspender": {func(l *lostEnv) error {
			return l.Store.UpdateSandbox(ctx, l.sb.ID, cp.StateRunning, cp.StateSuspending, "", "")
		}, cp.StateSuspending},
		"suspender e retomar": {func(l *lostEnv) error {
			return errors.Join(l.Store.UpdateSandbox(ctx, l.sb.ID, cp.StateRunning, cp.StateSuspending, "", ""),
				l.Store.UpdateSandbox(ctx, l.sb.ID, cp.StateSuspending, cp.StateSuspended, "", ""),
				l.Store.UpdateSandbox(ctx, l.sb.ID, cp.StateSuspended, cp.StateResuming, "", ""),
				l.Store.UpdateSandbox(ctx, l.sb.ID, cp.StateResuming, cp.StateRunning, "ref-nova", ""))
		}, cp.StateRunning},
		"apagar": {func(l *lostEnv) error { return l.Store.DeleteSandbox(ctx, l.sb.ID) }, ""},
	} {
		t.Run(name, func(t *testing.T) {
			l := setupLost(t)
			m := &meddler{Provider: l.Prov}
			l.Build(cp.Config{AgentKeys: agenttoken.Keys{Current: cptest.Key}}, l.Store, m, l.live, nil)
			l.Svc.UseClock(l.clock.now)
			l.Prov.Remove(l.sb.ProviderRef)
			check := l.Svc.NewLostCheck()
			if err := check.Round(ctx); err != nil {
				t.Fatal(err)
			}
			m.meddle = func() {
				if err := tt.meddle(l); err != nil {
					t.Error(err)
				}
			}
			if err := check.Round(ctx); err != nil {
				t.Fatal(err)
			}
			sb, err := l.Store.GetSandbox(ctx, l.sb.ID)
			if sb.State != tt.want || (tt.want == "") != errors.Is(err, cp.ErrNotFound) {
				t.Fatalf("estado = %q, %v", sb.State, err)
			}
		})
	}
}

func TestConferenciaComOBancoForaDoAr(t *testing.T) {
	ctx := context.Background()
	for _, method := range []string{"ListSandboxes", "GetSandbox", "UpdateSandbox"} {
		for _, gone := range []bool{true, false} {
			l := setupLost(t)
			db := storetest.NewFaulty(l.Store)
			l.Build(cp.Config{AgentKeys: agenttoken.Keys{Current: cptest.Key}}, db, l.Prov, l.live, nil)
			if gone {
				l.Prov.Remove(l.sb.ProviderRef)
			} else if err := l.Prov.Stop(ctx, l.sb.ProviderRef); err != nil {
				t.Fatal(err)
			}
			check := l.Svc.NewLostCheck()
			if err := check.Round(ctx); err != nil {
				t.Fatal(err)
			}
			db.Fail(method)
			if err := check.Round(ctx); err == nil {
				t.Errorf("%s: a falha deveria aparecer", method)
			}
			cptest.WaitState(t, l.Env, l.sb.ID, cp.StateRunning)
		}
	}
}

func TestVigiaComecaPelaConferenciaEParaComOContexto(t *testing.T) {
	l := setupLost(t)
	l.Prov.Remove(l.sb.ProviderRef)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); l.Svc.WatchLost(ctx, time.Millisecond) }()
	deadline := time.After(5 * time.Second)
	for {
		if sb, _ := l.Store.GetSandbox(ctx, l.sb.ID); sb.State == cp.StateFailed {
			break
		}
		select {
		case <-deadline:
			t.Fatal("a sandbox perdida não foi percebida")
		case <-time.After(time.Millisecond):
		}
	}
	cancel()
	<-done
}

func TestSuspenderAQueSumiuContaOQueHouve(t *testing.T) {
	ctx := context.Background()
	l := setupLost(t)
	l.Prov.Remove(l.sb.ProviderRef)
	if _, err := l.Svc.Suspend(ctx, l.Ana, l.sb.ID); err != nil {
		t.Fatal(err)
	}
	if sb := cptest.WaitState(t, l.Env, l.sb.ID, cp.StateFailed); cp.LossOf(sb) != cp.LossContainer {
		t.Errorf("motivo: %q", sb.LastError)
	}

	l = setupLost(t)
	l.Prov.Remove(l.sb.ProviderRef)
	l.Prov.Fail["volume"] = errors.New("docker fora")
	if _, err := l.Svc.Suspend(ctx, l.Ana, l.sb.ID); err != nil {
		t.Fatal(err)
	}
	if sb := cptest.WaitState(t, l.Env, l.sb.ID, cp.StateFailed); cp.LossOf(sb) != "" || !strings.Contains(sb.LastError, "docker fora") {
		t.Errorf("sem saber dos volumes, não se afirma nada: %q", sb.LastError)
	}
}

func TestAPerdidaNuncaEhApagadaSozinha(t *testing.T) {
	ctx := context.Background()
	l := setupLost(t)
	setLimits(t, l.Env, func(limits *cp.Limits) { limits.KeepSuspended, limits.DoneKeep = 86400*30, 86400 })
	sb := l.lose(t)
	policy, err := l.Svc.PolicyFor(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	for range 4 {
		l.clock.add(365 * 24 * time.Hour)
		if err := errors.Join(l.Svc.ReclaimSuspended(ctx), l.Svc.Retire(ctx, sb, policy)); err != nil {
			t.Fatal(err)
		}
	}
	cptest.WaitState(t, l.Env, sb.ID, cp.StateFailed)
}

var _ provider.Provider = (*meddler)(nil)

// more liga outras n sandboxes.
func (l *lostEnv) more(t *testing.T, n int) []cp.Sandbox {
	t.Helper()
	l.Build(cp.Config{AgentKeys: agenttoken.Keys{Current: cptest.Key}, MaxPerUser: 10}, l.Store, l.Prov, l.live, nil)
	l.Svc.UseClock(l.clock.now)
	out := []cp.Sandbox{l.sb}
	for range n {
		out = append(out, cptest.RunningSandbox(t, l.Env))
	}
	l.check = l.Svc.NewLostCheck()
	return out
}

func (l *lostEnv) removeAll(all []cp.Sandbox) {
	for _, sb := range all {
		l.Prov.Remove(sb.ProviderRef, cp.WorkspaceVolume(sb.ID), cp.HomeVolume(sb.ID))
	}
}

func (l *lostEnv) states(t *testing.T, all []cp.Sandbox) map[cp.SandboxState]int {
	t.Helper()
	out := map[cp.SandboxState]int{}
	for _, sb := range all {
		now, err := l.Store.GetSandbox(context.Background(), sb.ID)
		if err != nil {
			t.Fatal(err)
		}
		out[now.State]++
	}
	return out
}

func TestTodasSumidasDeUmaVezEhOutroDocker(t *testing.T) {
	ctx := context.Background()
	l := setupLost(t)
	all := l.more(t, 2)
	l.removeAll(all)
	l.round(t)
	for range 3 {
		if err := l.check.Round(ctx); err == nil || !strings.Contains(err.Error(), "outro Docker") {
			t.Fatalf("o administrador precisa saber: %v", err)
		}
	}
	if got := l.states(t, all); got[cp.StateRunning] != 3 {
		t.Errorf("ninguém pode ser levado a apagá-las: %v", got)
	}
	if a := l.lastAudit(t); a.Action != "sandbox.lost_all" || a.Detail != "sandboxes=3" {
		t.Errorf("auditoria: %+v", a)
	}
	page, err := l.Store.PageAudit(ctx, cp.PageQuery{Limit: 50})
	times := 0
	for _, a := range page {
		if a.Action == "sandbox.lost_all" {
			times++
		}
	}
	if err != nil || times != 1 {
		t.Errorf("um registro só, e não um por rodada: %d %v", times, err)
	}

	// Uma delas reaparece: era mesmo o Docker certo, e as outras se perderam.
	delete(l.Prov.Gone, all[0].ProviderRef)
	l.Prov.Up[all[0].ProviderRef] = true
	l.round(t)
	if got := l.states(t, all); got[cp.StateFailed] != 2 || got[cp.StateRunning] != 1 {
		t.Errorf("com uma no lugar, as outras são perdidas: %v", got)
	}
}

func TestSumidasEmRodadasDiferentesTambemEsperam(t *testing.T) {
	l := setupLost(t)
	all := l.more(t, 1)
	l.round(t)
	l.removeAll(all[:1])
	l.clock.add(3 * time.Minute)
	l.live.Connected = []cp.LiveSandbox{{ID: all[1].ID}}
	l.round(t)
	l.live.Connected = nil // a outra acabou de cair, e ainda não se perguntou por ela
	l.removeAll(all[1:])
	l.round(t)
	if got := l.states(t, all); got[cp.StateRunning] != 2 {
		t.Errorf("a primeira não pode ser dada como perdida sem a outra: %v", got)
	}
}

func TestVolumesNoLugarSaoODockerCerto(t *testing.T) {
	l := setupLost(t)
	all := l.more(t, 1)
	for _, sb := range all {
		l.Prov.Remove(sb.ProviderRef) // um docker container prune
	}
	l.round(t)
	l.round(t)
	if got := l.states(t, all); got[cp.StateFailed] != 2 {
		t.Errorf("os volumes provam que é o mesmo Docker: %v", got)
	}
}

// broken falha sempre nas sandboxes de ids.
type broken struct {
	*cptest.Provider
	refs map[string]bool
}

func (b *broken) Stopped(ctx context.Context, ref string) (bool, error) {
	if b.refs[ref] {
		return false, errors.New("container ilegível")
	}
	return b.Provider.Stopped(ctx, ref)
}

func TestAsQueSempreFalhamNaoEscondemAsOutras(t *testing.T) {
	l := setupLost(t)
	l.more(t, 5)
	list, err := l.Store.ListSandboxes(context.Background(), cp.Everything)
	if err != nil {
		t.Fatal(err)
	}
	b := &broken{Provider: l.Prov, refs: map[string]bool{}}
	for _, sb := range list[:3] {
		b.refs[sb.ProviderRef] = true
	}
	l.Build(cp.Config{AgentKeys: agenttoken.Keys{Current: cptest.Key}}, l.Store, b, l.live, nil)
	l.Svc.UseClock(l.clock.now)
	last := list[len(list)-1]
	l.Prov.Remove(last.ProviderRef)
	l.check = l.Svc.NewLostCheck()
	for range 6 {
		_ = l.check.Round(context.Background())
		l.clock.add(3 * time.Minute)
	}
	cptest.WaitState(t, l.Env, last.ID, cp.StateFailed)
}

// stuck não responde sobre volumes.
type stuck struct{ *cptest.Provider }

func (s *stuck) VolumeExists(ctx context.Context, _ string) (bool, error) {
	<-ctx.Done()
	return false, ctx.Err()
}

func TestVolumeQueNaoRespondeNaoPrendeARodada(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := setupLost(t)
		l.Build(cp.Config{AgentKeys: agenttoken.Keys{Current: cptest.Key}}, l.Store, &stuck{l.Prov}, l.live, nil)
		l.Prov.Remove(l.sb.ProviderRef)
		ctx, cancel := context.WithTimeout(t.Context(), time.Hour)
		defer cancel()
		check, start := l.Svc.NewLostCheck(), time.Now()
		_ = check.Round(ctx)
		if err := check.Round(ctx); !errors.Is(err, context.DeadlineExceeded) || time.Since(start) > time.Minute {
			t.Errorf("a rodada levou %v: %v", time.Since(start), err)
		}
		cptest.WaitState(t, l.Env, l.sb.ID, cp.StateRunning) // não deu para saber
	})
}

// A sandbox criada no Docker errado existe nele: não prova que é o certo.
func TestSandboxNovaNaoProvaQueEhOMesmoDocker(t *testing.T) {
	ctx := context.Background()
	for name, connected := range map[string]bool{"vista pelo provider": false, "conectada": true} {
		t.Run(name, func(t *testing.T) {
			l := setupLost(t)
			l.clock.at = time.Now().Add(-time.Hour)
			old := l.more(t, 1)
			l.clock.at = time.Now().Add(-time.Hour)
			l.Svc.UseClock(l.clock.now)
			l.removeAll(old)
			l.round(t)
			sb := cptest.RunningSandbox(t, l.Env)
			if connected {
				l.live.Connected = []cp.LiveSandbox{{ID: sb.ID}}
			}
			for range 4 {
				l.clock.add(3 * time.Minute)
				_ = l.check.Round(ctx)
			}
			if got := l.states(t, old); got[cp.StateRunning] != 2 {
				t.Errorf("as antigas não podem ser dadas como perdidas: %v", got)
			}
			if a := l.lastAudit(t); a.Action != "sandbox.lost_all" {
				t.Errorf("auditoria: %+v", a)
			}
		})
	}
}

// elsewhere liga a plataforma ao Docker errado, em que nenhuma das duas existe, e
// cria nele uma terceira. As duas continuam ligadas ao Relay, pelo Docker de antes.
func (l *lostEnv) elsewhere(t *testing.T) (old []cp.Sandbox, created cp.Sandbox) {
	t.Helper()
	old = l.more(t, 1)
	l.clock.at = time.Now() // o primeiro sumiço é depois de elas nascerem
	l.removeAll(old)
	l.live.Connected = []cp.LiveSandbox{{ID: old[0].ID}, {ID: old[1].ID}}
	l.rounds(3)
	l.clock.at = time.Now()
	created = cptest.RunningSandbox(t, l.Env)
	l.clock.add(time.Hour)
	return old, created
}

// rounds faz n rodadas, sem ligar para as falhas.
func (l *lostEnv) rounds(n int) {
	for range n {
		_ = l.check.Round(context.Background())
		l.clock.add(3 * time.Minute)
	}
}

// O sumiço é de quando o provider não achou a sandbox, e não de quando ela caiu:
// a criada entre um e outro não prova que o Docker é o certo.
func TestAConectadaQueOProviderNaoAchaJaSumiu(t *testing.T) {
	for name, volumesOnly := range map[string]bool{"a nova está ligada": false, "da nova só há os volumes": true} {
		t.Run(name, func(t *testing.T) {
			l := setupLost(t)
			old, created := l.elsewhere(t)
			l.live.Connected = nil
			if volumesOnly {
				l.Prov.Remove(created.ProviderRef)
			}
			l.rounds(4)
			if got := l.states(t, old); got[cp.StateRunning] != 2 {
				t.Fatalf("as antigas não podem ser dadas como perdidas: %v", got)
			}
			if a := l.lastAudit(t); a.Action != "sandbox.lost_all" {
				t.Errorf("quem administra precisa saber: %+v", a)
			}
		})
	}
}

// A que segue ligada pelo Docker de antes não prova que o de agora é o certo.
func TestAConectadaQueOProviderNaoAchaNaoEhProva(t *testing.T) {
	l := setupLost(t)
	old, _ := l.elsewhere(t)
	l.live.Connected = l.live.Connected[1:]
	l.rounds(4)
	if got := l.states(t, old); got[cp.StateRunning] != 2 {
		t.Fatalf("a que caiu não pode ser dada como perdida: %v", got)
	}
	if a := l.lastAudit(t); a.Action != "sandbox.lost_all" {
		t.Errorf("quem administra precisa saber: %+v", a)
	}

	// Sem resposta sobre ela, nada muda.
	l.Prov.Fail["stopped"] = errors.New("docker fora")
	l.rounds(2)
	delete(l.Prov.Fail, "stopped")
	l.rounds(2)
	if got := l.states(t, old); got[cp.StateRunning] != 2 {
		t.Fatalf("uma falha não é prova: %v", got)
	}

	// O provider a acha: é o Docker certo, e a outra se perdeu.
	delete(l.Prov.Gone, old[1].ProviderRef)
	l.Prov.Up[old[1].ProviderRef] = true
	l.rounds(2)
	cptest.WaitState(t, l.Env, old[0].ID, cp.StateFailed)
	cptest.WaitState(t, l.Env, old[1].ID, cp.StateRunning)
}

// A que caiu antes de a nova ser criada já tinha sumido, mesmo que o provider só
// seja consultado depois.
func TestOSumicoContaDesdeAQueda(t *testing.T) {
	l := setupLost(t)
	l.clock.at = time.Now().Add(-time.Hour)
	old := l.more(t, 1)
	l.round(t)
	l.removeAll(old)
	l.round(t)
	l.clock.at = time.Now()
	cptest.RunningSandbox(t, l.Env)
	l.clock.add(time.Hour)
	l.rounds(4)
	if got := l.states(t, old); got[cp.StateRunning] != 2 {
		t.Errorf("a nova não prova nada: %v", got)
	}
}

// Na primeira rodada, o provider não respondeu sobre todas: as conectadas sem
// resposta podem ser do Docker de antes, e não provam nada até ele responder.
func TestAConectadaSemRespostaNaoEhProva(t *testing.T) {
	for name, tt := range map[string]struct{ silent, connected int }{
		"nenhuma respondeu":           {1, 1},
		"o provider demorou a voltar": {4, 1},
		"todas ainda conectadas":      {1, 4},
	} {
		t.Run(name, func(t *testing.T) {
			l := setupLost(t)
			old := l.more(t, 3)
			l.clock.at = time.Now()
			l.removeAll(old)
			for _, sb := range old[:tt.connected] {
				l.live.Connected = append(l.live.Connected, cp.LiveSandbox{ID: sb.ID})
			}
			l.Prov.Fail["stopped"] = errors.New("docker fora")
			l.rounds(tt.silent)
			delete(l.Prov.Fail, "stopped")
			l.clock.at = time.Now()
			cptest.RunningSandbox(t, l.Env) // no Docker errado, antes da resposta
			l.clock.add(time.Hour)
			l.rounds(2)
			l.live.Connected = l.live.Connected[:1] // as outras caem depois da resposta
			l.rounds(5)
			if got := l.states(t, old); got[cp.StateRunning] != 4 {
				t.Fatalf("nenhuma pode ser dada como perdida: %v", got)
			}
			if a := l.lastAudit(t); a.Action != "sandbox.lost_all" {
				t.Errorf("quem administra precisa saber: %+v", a)
			}

			// O provider responde que ela existe: é o Docker certo.
			delete(l.Prov.Gone, old[0].ProviderRef)
			l.Prov.Up[old[0].ProviderRef] = true
			l.rounds(2)
			if got := l.states(t, old); got[cp.StateRunning] != 1 || got[cp.StateFailed] != 3 {
				t.Errorf("as outras se perderam: %v", got)
			}
		})
	}
}

// Enquanto não se sabe da conectada, as outras esperam.
func TestAConectadaSemRespostaSegueSemProvar(t *testing.T) {
	l := setupLost(t)
	old := l.more(t, 3)
	l.removeAll(old[1:])
	b := &broken{Provider: l.Prov, refs: map[string]bool{old[0].ProviderRef: true}}
	l.Build(cp.Config{AgentKeys: agenttoken.Keys{Current: cptest.Key}, MaxPerUser: 10}, l.Store, b, l.live, nil)
	l.Svc.UseClock(l.clock.now)
	l.check = l.Svc.NewLostCheck()
	l.live.Connected = []cp.LiveSandbox{{ID: old[0].ID}}
	l.rounds(4)
	if got := l.states(t, old); got[cp.StateRunning] != 4 {
		t.Fatalf("sem resposta sobre a conectada, não se conclui nada: %v", got)
	}
	clear(b.refs)
	l.rounds(2)
	if got := l.states(t, old); got[cp.StateFailed] != 3 {
		t.Errorf("ela existe, e as outras se perderam: %v", got)
	}
}
