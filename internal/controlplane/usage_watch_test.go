package controlplane_test

import (
	"context"
	"errors"
	"math"
	"testing"
	"time"

	"remote-agents/internal/agenttoken"
	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/authorship"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/storetest"
)

// ran é quanto o banco diz que as sandboxes ficaram ligadas, em horas, e o que
// reservaram.
func ran(t *testing.T, e cptest.Env) (hours, cpuHours, gbHours float64) {
	t.Helper()
	r := usageOf(t, e)
	var sum cp.UsageTime
	for _, v := range r.Total.Time {
		sum.Add(v)
	}
	return sum.Seconds / 3600, sum.CPUSeconds / 3600, sum.MemoryMBSeconds / 1024 / 3600
}

func usageOf(t *testing.T, e cptest.Env) cp.UsageReport {
	t.Helper()
	r, err := e.Store.Usage(context.Background(), cp.UsageQuery{Edges: []time.Time{time.Now().AddDate(-1, 0, 0), time.Now().Add(time.Hour)}})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func near(a, b float64) bool { return math.Abs(a-b) < 0.05 }

// Criar, retomar com outro tamanho e perder o container: cada vez que ela liga, o
// uso sabe quanto ela reserva.
func TestUsoSabeOsRecursosQuandoASandboxLiga(t *testing.T) {
	ctx := context.Background()
	e := cptest.Setup(t, nil, nil)
	sb := cptest.RunningSandbox(t, e)
	spec := e.Prov.Specs[len(e.Prov.Specs)-1]
	if got, _ := e.Store.GetSandbox(ctx, sb.ID); spec.CPUs == 0 || got.CPUs != spec.CPUs || got.MemoryMB != spec.MemoryMB {
		t.Fatalf("ao criar: %d vCPU e %d MB, o provider recebeu %d e %d", got.CPUs, got.MemoryMB, spec.CPUs, spec.MemoryMB)
	}
	e.Store.ElapseUsage(time.Hour)
	if h, cpu, gb := ran(t, e); !near(h, 1) || !near(cpu, float64(spec.CPUs)) || !near(gb, float64(spec.MemoryMB)/1024) {
		t.Errorf("1 h ligada: %v %v %v", h, cpu, gb)
	}
	if _, err := e.Svc.Suspend(ctx, e.Ana, sb.ID); err != nil {
		t.Fatal(err)
	}
	cptest.WaitState(t, e, sb.ID, cp.StateSuspended)
	if err := e.Store.SetSandboxResources(ctx, sb.ID, 0, 0); err != nil {
		t.Fatal(err)
	}
	e.Prov.Remove(sb.ProviderRef) // o container é refeito ao retomar
	if _, err := e.Svc.Resume(ctx, e.Ana, sb.ID); err != nil {
		t.Fatal(err)
	}
	cptest.WaitState(t, e, sb.ID, cp.StateRunning)
	if got, _ := e.Store.GetSandbox(ctx, sb.ID); got.CPUs != spec.CPUs || got.MemoryMB != spec.MemoryMB {
		t.Errorf("ao refazer: %+v", got)
	}
}

// O registro do uso não impede ninguém de trabalhar.
func TestSandboxLigaSemRegistrarOsRecursos(t *testing.T) {
	ctx := context.Background()
	e := cptest.Setup(t, nil, nil)
	db := storetest.NewFaulty(e.Store)
	e.Build(cp.Config{AgentKeys: agenttoken.Keys{Current: cptest.Key}}, db, e.Prov, nil, nil)
	db.Fail("SetSandboxResources")
	cptest.RunningSandbox(t, e)
	e.Store.ElapseUsage(time.Hour)
	if h, _, _ := ran(t, e); !near(h, 1) || !usageOf(t, e).UnknownResources {
		t.Errorf("%v h: o tempo conta, e os recursos ficam como desconhecidos", h)
	}
	// Ao subir de novo, o que faltava é completado.
	if err := e.Svc.StartUsage(ctx); err == nil {
		t.Error("a falha deveria aparecer")
	}
	db.Fail("")
	if err := e.Svc.StartUsage(ctx); err != nil || usageOf(t, e).UnknownResources {
		t.Errorf("completar ao subir: %v", err)
	}
}

func TestSemOBlueprintOsRecursosFicamDesconhecidos(t *testing.T) {
	ctx := context.Background()
	e := cptest.Setup(t, nil, nil)
	if err := e.Store.CreateSandbox(ctx, cp.Sandbox{ID: "sbx-1", OwnerID: e.Ana.ID, Blueprint: "apagado", State: cp.StateRunning}, cp.Quota{}); err != nil {
		t.Fatal(err)
	}
	if err := e.Svc.StartUsage(ctx); err != nil || !usageOf(t, e).UnknownResources {
		t.Errorf("a plataforma sobe, e o uso diz que falta: %v", err)
	}
}

func TestPartidaDoUsoComOBancoForaDoAr(t *testing.T) {
	e := cptest.Setup(t, nil, nil)
	db := storetest.NewFaulty(e.Store)
	e.Build(cp.Config{AgentKeys: agenttoken.Keys{Current: cptest.Key}}, db, e.Prov, nil, nil)
	for _, method := range []string{"StartUsage", "ListSandboxes"} {
		db.Fail(method)
		if err := e.Svc.StartUsage(context.Background()); err == nil {
			t.Errorf("%s: a falha deveria aparecer", method)
		}
	}
}

// crash derruba a plataforma por 3 h, depois de 1 h de uso, e a sobe de novo.
func (l *lostEnv) crash(t *testing.T, meanwhile func()) {
	t.Helper()
	ctx := context.Background()
	l.Store.ElapseUsage(time.Hour)
	if err := l.Store.BeatUsage(ctx); err != nil {
		t.Fatal(err)
	}
	meanwhile()
	l.Store.ElapseUsage(3 * time.Hour)
	if err := l.Svc.StartUsage(ctx); err != nil {
		t.Fatal(err)
	}
	l.check = l.Svc.NewLostCheck()
}

func TestUsoDeQuemCaiuComAPlataforma(t *testing.T) {
	ctx := context.Background()
	for name, tt := range map[string]struct {
		meanwhile func(l *lostEnv)
		between   func(l *lostEnv) // entre a primeira e a segunda conferência
		state     cp.SandboxState
		hours     float64
	}{
		"seguiu ligada":   {func(*lostEnv) {}, nil, cp.StateRunning, 4},
		"container sumiu": {func(l *lostEnv) { l.Prov.Remove(l.sb.ProviderRef) }, nil, cp.StateFailed, 1},
		"container parou": {func(l *lostEnv) { _ = l.Prov.Stop(ctx, l.sb.ProviderRef) }, nil, cp.StateSuspended, 1},
		"parou só depois": {func(*lostEnv) {}, func(l *lostEnv) { _ = l.Prov.Stop(ctx, l.sb.ProviderRef); l.clock.add(3 * time.Minute) }, cp.StateSuspended, 4},
		"volume não disse": {func(l *lostEnv) { l.Prov.Remove(l.sb.ProviderRef) }, func(l *lostEnv) {
			l.Prov.Fail["volume"] = errors.New("docker fora")
			_ = l.check.Round(ctx)
			delete(l.Prov.Fail, "volume")
			l.clock.add(3 * time.Minute)
		}, cp.StateFailed, 1},
	} {
		t.Run(name, func(t *testing.T) {
			l := setupLost(t)
			l.crash(t, func() { tt.meanwhile(l) })
			l.round(t)
			if tt.between != nil {
				tt.between(l)
			}
			l.round(t)
			l.round(t)
			l.round(t)
			cptest.WaitState(t, l.Env, l.sb.ID, tt.state)
			if h, _, _ := ran(t, l.Env); !near(h, tt.hours) {
				t.Errorf("%.2f h, esperado %.0f", h, tt.hours)
			}
		})
	}
}

// O provider que ainda não responde quando a plataforma sobe não faz o tempo fora do
// ar virar uso. E quem ele viu ligada, e só caiu depois, conta até cair.
func TestUsoDaQuedaComOProviderForaDoAr(t *testing.T) {
	ctx := context.Background()
	for name, tt := range map[string]struct {
		fallsAfter bool // cai só depois de o provider a ver ligada
		others     int
		hours      float64
	}{
		"a conferência falhou":          {false, 0, 1},
		"a conferência não chegou nela": {false, 8, 1},
		"caiu depois":                   {true, 0, 4},
	} {
		t.Run(name, func(t *testing.T) {
			l := setupLost(t)
			all := []cp.Sandbox{l.sb}
			if tt.others > 0 {
				all = l.more(t, tt.others)
			}
			stop := func() {
				for _, sb := range all {
					_ = l.Prov.Stop(ctx, sb.ProviderRef)
				}
			}
			l.crash(t, func() {
				if !tt.fallsAfter {
					stop()
				}
			})
			l.Prov.Fail["stopped"] = errors.New("docker fora")
			if err := l.check.Round(ctx); err == nil {
				t.Fatal("a falha deveria aparecer")
			}
			delete(l.Prov.Fail, "stopped")
			l.clock.add(3 * time.Minute)
			if tt.fallsAfter {
				l.round(t)
				stop()
				l.clock.add(3 * time.Minute)
			}
			for range 3 {
				l.round(t)
			}
			for _, sb := range all {
				cptest.WaitState(t, l.Env, sb.ID, cp.StateSuspended)
			}
			if h, _, _ := ran(t, l.Env); !near(h, tt.hours*float64(len(all))) {
				t.Errorf("%.2f h, esperado %.0f", h, tt.hours*float64(len(all)))
			}
		})
	}
}

// Sem saber se o Docker é o certo, ninguém termina nada.
func TestUsoContinuaQuandoTodasSomem(t *testing.T) {
	l := setupLost(t)
	all := l.more(t, 2)
	l.crash(t, func() { l.removeAll(all) })
	for range 4 {
		_ = l.check.Round(context.Background())
	}
	before, _, _ := ran(t, l.Env)
	l.Store.ElapseUsage(time.Hour)
	if after, _, _ := ran(t, l.Env); !near(after-before, 3) {
		t.Errorf("as três seguem contando: %.2f → %.2f h", before, after)
	}
}

func TestQuedaComOUsoForaDoAr(t *testing.T) {
	ctx := context.Background()
	for _, stop := range []bool{true, false} {
		l := setupLost(t)
		db := storetest.NewFaulty(l.Store)
		l.Build(cp.Config{AgentKeys: agenttoken.Keys{Current: cptest.Key}}, db, l.Prov, l.live, nil)
		l.Svc.UseClock(l.clock.now)
		l.crash(t, func() {
			if stop {
				_ = l.Prov.Stop(ctx, l.sb.ProviderRef)
			} else {
				l.Prov.Remove(l.sb.ProviderRef)
			}
		})
		l.round(t)
		db.Fail("EndRun")
		if err := l.check.Round(ctx); err == nil {
			t.Error("a falha deveria aparecer")
		}
		cptest.WaitState(t, l.Env, l.sb.ID, cp.StateRunning) // tenta de novo na próxima
	}
}

// Uma cópia restaurada: as sandboxes voltam como "suspendendo", e o tempo entre a
// cópia e a restauração não conta.
func TestUsoDepoisDeRestaurarUmaCopia(t *testing.T) {
	ctx := context.Background()
	l := setupLost(t)
	l.crash(t, func() {
		// A cópia é de antes de os recursos serem medidos.
		if err := l.Store.SetSandboxResources(ctx, l.sb.ID, 0, 0); err != nil {
			t.Fatal(err)
		}
		l.Store.RestoreSandbox(l.sb.ID)
	})
	if h, _, _ := ran(t, l.Env); !near(h, 1) {
		t.Errorf("o trecho aberto na cópia termina na última batida: %.2f h", h)
	}
	if err := l.Svc.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	cptest.WaitState(t, l.Env, l.sb.ID, cp.StateRunning)
	l.Store.ElapseUsage(2 * time.Hour)
	spec := l.Prov.Specs[len(l.Prov.Specs)-1]
	if h, cpu, _ := ran(t, l.Env); !near(h, 3) || !near(cpu, 3*float64(spec.CPUs)) {
		t.Errorf("1 h antes da cópia e 2 h depois de restaurar: %.2f h, %.2f vCPU·h", h, cpu)
	}
}

func TestRotinaDoUso(t *testing.T) {
	e := cptest.Setup(t, nil, nil)
	m := &recorder{}
	e.Svc.UseMeter(m)
	e.Svc.UseClock(func() time.Time { return time.Now() })
	ctx, cancel := context.WithCancel(context.Background())
	sb := cptest.RunningSandbox(t, e)
	if _, err := e.Svc.Suspend(ctx, e.Ana, sb.ID); err != nil {
		t.Fatal(err)
	}
	cptest.WaitState(t, e, sb.ID, cp.StateSuspended)
	if err := e.Store.PutSessionMark(ctx, cp.SessionMark{SandboxID: sb.ID, Session: "s", Mark: authorship.Mark{Agent: "A", Mode: authorship.Assisted}}); err != nil {
		t.Fatal(err)
	}
	e.Store.ElapseUsage(401 * 24 * time.Hour)
	m.take()
	done := make(chan struct{})
	go func() { defer close(done); e.Svc.WatchUsage(ctx, time.Hour) }()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		if got := m.take(); len(got) > 0 {
			if got[0] != cp.RoutineUsage {
				t.Errorf("medida: %v", got)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("a rotina não rodou")
		}
	}
	cancel()
	<-done
	last, err := e.Store.StartUsage(context.Background())
	if err != nil || time.Since(last) > time.Minute {
		t.Errorf("sem a batida: %v %v", last, err)
	}
	if err := e.Svc.PurgeExpired(context.Background()); err != nil {
		t.Fatal(err)
	}
	r, err := e.Store.Usage(context.Background(), cp.UsageQuery{Edges: []time.Time{time.Now().AddDate(-2, 0, 0), time.Now()}})
	if err != nil || len(r.Total.Sessions) != 0 || len(r.Total.Time) != 0 {
		t.Errorf("o que passou de 400 dias fica: %+v %v", r.Total, err)
	}
}
