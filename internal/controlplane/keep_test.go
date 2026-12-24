package controlplane_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/protocol"
)

func setLimits(t *testing.T, e cptest.Env, change func(l *cp.Limits)) {
	t.Helper()
	l := e.Svc.DefaultLimits()
	change(&l)
	if err := e.Svc.SetLimits(context.Background(), e.Admin, &l); err != nil {
		t.Fatal(err)
	}
}

func TestFixarRespeitaOLimite(t *testing.T) {
	ctx := context.Background()
	e := cptest.Setup(t, nil, nil)
	a, b := cptest.RunningSandbox(t, e), cptest.RunningSandbox(t, e)
	setLimits(t, e, func(l *cp.Limits) { l.PinnedPerUser = 1 })
	if err := e.Svc.PinSandbox(ctx, e.Ana, a.ID, true); err != nil {
		t.Fatal(err)
	}
	if err := e.Svc.PinSandbox(ctx, e.Ana, a.ID, true); err != nil {
		t.Fatalf("fixar de novo a mesma: %v", err)
	}
	if err := e.Svc.PinSandbox(ctx, e.Ana, b.ID, true); !errors.Is(err, cp.ErrConflict) {
		t.Fatalf("além do limite: %v", err)
	}
	if err := errors.Join(e.Svc.PinSandbox(ctx, e.Ana, a.ID, false), e.Svc.PinSandbox(ctx, e.Ana, b.ID, true)); err != nil {
		t.Fatalf("soltar abre espaço: %v", err)
	}
	setLimits(t, e, func(l *cp.Limits) { l.PinnedPerUser = 0 })
	if err := e.Svc.PinSandbox(ctx, e.Ana, a.ID, true); !errors.Is(err, cp.ErrConflict) || !strings.Contains(err.Error(), "não permite") {
		t.Fatalf("0 proíbe: %v", err)
	}
	for _, u := range []cp.User{e.Bia, e.Admin} { // nem o administrador gasta o limite do dono
		if err := e.Svc.PinSandbox(ctx, u, a.ID, true); err == nil {
			t.Errorf("%s fixou a sandbox da Ana", u.Name)
		}
	}
}

func TestManterLigada(t *testing.T) {
	ctx := context.Background()
	live := &liveSessions{}
	e := cptest.Setup(t, live, nil)
	c := &clock{at: time.Now()}
	e.Svc.UseClock(c.now)
	sb := cptest.RunningSandbox(t, e)
	live.set(sb.ID)
	setLimits(t, e, func(l *cp.Limits) { l.IdleSuspend, l.KeepOnMax = 3600, 4*3600 })
	for _, d := range []time.Duration{5 * time.Hour, -time.Second} {
		if err := e.Svc.KeepOn(ctx, e.Ana, sb.ID, d); !errors.Is(err, cp.ErrInvalidInput) {
			t.Fatalf("%s: %v", d, err)
		}
	}
	if err := e.Svc.KeepOn(ctx, e.Ana, sb.ID, 4*time.Hour); err != nil {
		t.Fatal(err)
	}
	if err := e.Svc.KeepOn(ctx, e.Bia, sb.ID, time.Hour); err == nil {
		t.Fatal("só o dono mantém ligada")
	}
	c.add(3 * time.Hour)
	if n, err := e.Svc.SuspendIdle(ctx); n != 0 || err != nil {
		t.Fatalf("mantida: %d %v", n, err)
	}
	if v, _ := e.Svc.View(ctx, e.Ana, sb.ID); v.Lifecycle.Awake != cp.AwakeKept || v.Lifecycle.SuspendAt == nil {
		t.Fatalf("%+v", v.Lifecycle)
	}
	// O administrador proíbe no meio: o que já foi pedido deixa de valer.
	setLimits(t, e, func(l *cp.Limits) { l.IdleSuspend, l.KeepOnMax = 3600, 0 })
	if err := e.Svc.KeepOn(ctx, e.Ana, sb.ID, time.Hour); !errors.Is(err, cp.ErrConflict) {
		t.Fatalf("proibido: %v", err)
	}
	if n, _ := e.Svc.SuspendIdle(ctx); n != 1 {
		t.Fatal("deveria suspender")
	}
	if got := cptest.WaitState(t, e, sb.ID, cp.StateSuspended); got.KeepOnUntil != nil {
		t.Fatal("suspensa, o pedido acaba")
	}
	setLimits(t, e, func(*cp.Limits) {})
	if err := e.Svc.KeepOn(ctx, e.Ana, sb.ID, time.Hour); !errors.Is(err, cp.ErrConflict) {
		t.Fatalf("suspensa: %v", err)
	}
	if err := e.Svc.KeepOn(ctx, e.Ana, sb.ID, 0); err != nil {
		t.Fatalf("cancelar sempre pode: %v", err)
	}
}

func TestPorQueEQuandoSeraSuspensa(t *testing.T) {
	ctx := context.Background()
	live := &liveSessions{}
	e := cptest.Setup(t, live, nil)
	sb := cptest.RunningSandbox(t, e)
	setLimits(t, e, func(l *cp.Limits) { l.IdleSuspend = 3600 })
	last := time.Now().UTC()
	view := func() cp.Lifecycle {
		v, err := e.Svc.View(ctx, e.Ana, sb.ID)
		if err != nil {
			t.Fatal(err)
		}
		return v.Lifecycle
	}
	if l := view(); l.Awake != cp.AwakeUnseen || l.SuspendAt != nil {
		t.Errorf("desconectada: %+v", l)
	}
	for want, s := range map[string]protocol.SessionInfo{
		"":               {Name: "s", LastActivity: last},
		cp.AwakeTerminal: {Name: "s", LastActivity: last, Attached: 1, Busy: true},
		cp.AwakeBusy:     {Name: "s", LastActivity: last, Busy: true},
	} {
		live.set(sb.ID, s)
		l := view()
		if l.Awake != want || (l.SuspendAt != nil) != (want == "") || want == "" && !l.SuspendAt.Equal(last.Add(time.Hour)) {
			t.Errorf("%q: %+v", want, l)
		}
	}
	live.list[0].Editors = 1 // quem edita à mão não abre sessão nem terminal
	if l := view(); l.Awake != cp.AwakeEditor || l.SuspendAt != nil {
		t.Errorf("com o editor ligado: %+v", l)
	}
	setLimits(t, e, func(l *cp.Limits) { l.IdleSuspend = 0 })
	if l := view(); l != (cp.Lifecycle{}) {
		t.Errorf("suspensão desligada: %+v", l)
	}
}

func TestComandoSilenciosoNaoEhSuspenso(t *testing.T) {
	ctx := context.Background()
	live := &liveSessions{}
	e := cptest.Setup(t, live, nil)
	c := &clock{at: time.Now()}
	e.Svc.UseClock(c.now)
	sb := cptest.RunningSandbox(t, e)
	setLimits(t, e, func(l *cp.Limits) { l.IdleSuspend = 3600 })
	started := time.Now()
	live.set(sb.ID, protocol.SessionInfo{Name: "s", LastActivity: started, Busy: true})
	c.add(5 * time.Hour)
	if n, _ := e.Svc.SuspendIdle(ctx); n != 0 {
		t.Fatal("o agente está num comando que não escreve nada")
	}
	live.set(sb.ID, protocol.SessionInfo{Name: "s", LastActivity: started})
	if n, _ := e.Svc.SuspendIdle(ctx); n != 1 {
		t.Fatal("sem comando, vale a última atividade")
	}
}

func TestCadaTimeSuspendeNoSeuTempo(t *testing.T) {
	ctx := context.Background()
	live := &cptest.Live{}
	e := cptest.Setup(t, live, nil)
	e.Team(t, "web", map[*cp.User]cp.TeamRole{&e.Ana: cp.TeamMember})
	team, _ := e.Store.GetTeam(ctx, "web")
	team.Policy.Limits.IdleSuspend = new(int64(600))
	if err := e.Store.UpdateTeam(ctx, team); err != nil {
		t.Fatal(err)
	}
	c := &clock{at: time.Now()}
	e.Svc.UseClock(c.now)
	setLimits(t, e, func(l *cp.Limits) { l.IdleSuspend = 3600 })
	mine := cptest.RunningSandbox(t, e)
	shared, err := e.Svc.CreateSandbox(ctx, e.Ana, cp.CreateSandboxRequest{Blueprint: "linux-claude", TeamID: "web"})
	if err != nil {
		t.Fatal(err)
	}
	cptest.WaitState(t, e, shared.ID, cp.StateRunning)
	live.Connected = []cp.LiveSandbox{{ID: mine.ID}, {ID: shared.ID}}
	c.add(20 * time.Minute)
	if n, err := e.Svc.SuspendIdle(ctx); n != 1 || err != nil {
		t.Fatalf("%d %v", n, err)
	}
	cptest.WaitState(t, e, shared.ID, cp.StateSuspended)
	cptest.WaitState(t, e, mine.ID, cp.StateRunning)
}

func TestLimiteDeLigadas(t *testing.T) {
	ctx := context.Background()
	e := cptest.Setup(t, nil, nil)
	setLimits(t, e, func(l *cp.Limits) { l.SandboxesPerUser, l.RunningPerUser = 5, 1 })
	create := func(u cp.User) (cp.Sandbox, error) {
		return e.Svc.CreateSandbox(ctx, u, cp.CreateSandboxRequest{Blueprint: "linux-claude"})
	}
	first := cptest.RunningSandbox(t, e)
	_, err := create(e.Ana)
	var full *cp.RunningLimitError
	if !errors.As(err, &full) || !errors.Is(err, cp.ErrConflict) || len(full.Sandboxes) != 1 || full.Sandboxes[0].ID != first.ID {
		t.Fatalf("a recusa diz quais estão ligadas: %v", err)
	}
	if strings.Contains(err.Error(), first.ID) {
		t.Fatalf("o texto também chega a agentes, e não diz quais são: %v", err)
	}
	if _, err := create(e.Bia); err != nil {
		t.Fatalf("o limite é por pessoa: %v", err)
	}
	if _, err := e.Svc.Suspend(ctx, e.Ana, first.ID); err != nil {
		t.Fatal(err)
	}
	second, err := create(e.Ana) // a que está sendo suspensa já cedeu a vaga
	if err != nil {
		t.Fatal(err)
	}
	cptest.WaitState(t, e, second.ID, cp.StateRunning)
	cptest.WaitState(t, e, first.ID, cp.StateSuspended)
	if _, err := e.Svc.Resume(ctx, e.Ana, first.ID); !errors.As(err, &full) || full.Sandboxes[0].ID != second.ID {
		t.Fatalf("retomar também conta: %v", err)
	}
	if err := e.Svc.Room(ctx, e.Ana.ID, "", false); !errors.As(err, &full) {
		t.Fatalf("sem vaga: %v", err)
	}
	setLimits(t, e, func(l *cp.Limits) { l.RunningPerUser = 0 })
	if _, err := e.Svc.Resume(ctx, e.Ana, first.ID); err != nil {
		t.Fatalf("0 não limita: %v", err)
	}
}

func TestTamanhoValeAoCriarEAoRetomar(t *testing.T) {
	ctx := context.Background()
	e := cptest.Setup(t, nil, nil)
	setLimits(t, e, func(l *cp.Limits) {
		l.Sizes = []cp.Size{{Name: "Pequeno", CPUs: 1, MemoryMB: 1024}, {Name: "Grande", CPUs: 4, MemoryMB: 8192}}
	})
	if _, err := e.Svc.CreateSandbox(ctx, e.Ana, cp.CreateSandboxRequest{Blueprint: "linux-claude", Size: "Enorme"}); !errors.Is(err, cp.ErrInvalidInput) {
		t.Fatalf("fora do catálogo: %v", err)
	}
	sb, err := e.Svc.CreateSandbox(ctx, e.Ana, cp.CreateSandboxRequest{Blueprint: "linux-claude", Size: "Pequeno"})
	if err != nil {
		t.Fatal(err)
	}
	cptest.WaitState(t, e, sb.ID, cp.StateRunning)
	if s := e.Prov.Specs[0]; s.CPUs != 1 || s.MemoryMB != 1024 {
		t.Fatalf("ao criar: %+v", s)
	}
	if err := e.Svc.ResizeSandbox(ctx, e.Bia, sb.ID, "Grande"); err == nil {
		t.Fatal("outra pessoa não muda o tamanho")
	}
	if err := e.Svc.ResizeSandbox(ctx, e.Ana, sb.ID, "Enorme"); !errors.Is(err, cp.ErrInvalidInput) {
		t.Fatalf("fora do catálogo: %v", err)
	}
	if err := e.Svc.ResizeSandbox(ctx, e.Ana, sb.ID, "Grande"); err != nil {
		t.Fatal(err)
	}
	_, _ = e.Svc.Suspend(ctx, e.Ana, sb.ID)
	e.Svc.Wait()
	_, _ = e.Svc.Resume(ctx, e.Ana, sb.ID)
	cptest.WaitState(t, e, sb.ID, cp.StateRunning)
	if e.Prov.Size.CPUs != 4 || e.Prov.Size.MemoryMB != 8192 {
		t.Fatalf("ao retomar: %+v", e.Prov.Size)
	}
}

func TestEfeitoDosLimitesAntesDeSalvar(t *testing.T) {
	ctx := context.Background()
	live := &cptest.Live{}
	e := cptest.Setup(t, live, nil)
	c := &clock{at: time.Now()}
	e.Svc.UseClock(c.now)
	setLimits(t, e, func(l *cp.Limits) { l.SandboxesPerUser = 9 })
	var ids []string
	for i, work := range []cp.WorkState{cp.WorkClean, cp.WorkUnsent, cp.WorkClean, "", ""} {
		sb := cptest.RunningSandbox(t, e)
		ids = append(ids, sb.ID)
		if i < 3 {
			_, _ = e.Svc.Suspend(ctx, e.Ana, sb.ID)
			cptest.WaitState(t, e, sb.ID, cp.StateSuspended)
			_ = e.Store.SetSandboxWork(ctx, sb.ID, work)
		}
	}
	if err := e.Svc.PinSandbox(ctx, e.Ana, ids[2], true); err != nil {
		t.Fatal(err)
	}
	live.Connected = []cp.LiveSandbox{{ID: ids[3]}, {ID: ids[4], Sessions: []protocol.SessionInfo{{Name: "s", Attached: 1}}}}
	c.add(40 * days)
	l := e.Svc.DefaultLimits()
	l.KeepSuspended, l.IdleSuspend, l.RunningPerUser = int64(30*days/time.Second), 3600, 1
	l.Sizes = []cp.Size{{Name: "Pequeno", CPUs: 1, MemoryMB: 1024}}
	got, err := e.Svc.PreviewLimits(ctx, e.Admin, l)
	if want := (cp.LimitsEffect{Suspended: 1, Deleted: 1, Held: 1, OverRunning: 1, Resized: 5}); err != nil || got != want {
		t.Fatalf("%+v %v, esperado %+v", got, err, want)
	}
	if saved, _ := e.Svc.Limits(ctx); saved.KeepSuspended != 0 {
		t.Fatal("a prévia não salva nada")
	}
	if u, err := e.Svc.LimitsUsage(ctx, e.Admin); err != nil || u != (cp.Usage{Running: 2, Suspended: 3}) {
		t.Fatalf("uso: %+v %v", u, err)
	}
	if err := e.Svc.SetLimits(ctx, e.Admin, &l); err != nil {
		t.Fatal(err)
	}
	if err := e.Svc.ReclaimSuspended(ctx); err != nil {
		t.Fatal(err)
	}
	if u, _ := e.Svc.LimitsUsage(ctx, e.Admin); u != (cp.Usage{Running: 2, Suspended: 3, Scheduled: 1, Held: 1}) {
		t.Fatalf("a rotina faz o que a prévia disse: %+v", u)
	}
	bad := l
	bad.KeepSuspended = 1
	if _, err := e.Svc.PreviewLimits(ctx, e.Admin, bad); !errors.Is(err, cp.ErrInvalidInput) {
		t.Errorf("valores inválidos: %v", err)
	}
	_, err1 := e.Svc.PreviewLimits(ctx, e.Ana, l)
	_, err2 := e.Svc.LimitsUsage(ctx, e.Ana)
	if !errors.Is(err1, cp.ErrForbidden) || !errors.Is(err2, cp.ErrForbidden) {
		t.Errorf("só o administrador: %v %v", err1, err2)
	}
}

// Reduzir o prazo máximo encurta o pedido que já existe, contado de quando foi
// feito.
func TestReduzirOMaximoEncurtaQuemJaPediu(t *testing.T) {
	ctx := context.Background()
	live := &cptest.Live{}
	e := cptest.Setup(t, live, nil)
	c := &clock{at: time.Now()}
	e.Svc.UseClock(c.now)
	limits := func(keepOn int64) {
		setLimits(t, e, func(l *cp.Limits) { l.IdleSuspend, l.KeepOnMax = 1800, keepOn })
	}
	limits(8 * 3600)
	sb := cptest.RunningSandbox(t, e)
	live.Connected = []cp.LiveSandbox{{ID: sb.ID}}
	if err := e.Svc.KeepOn(ctx, e.Ana, sb.ID, 8*time.Hour); err != nil {
		t.Fatal(err)
	}
	limits(2 * 3600)
	c.add(time.Hour)
	if n, err := e.Svc.SuspendIdle(ctx); n != 0 || err != nil {
		t.Fatalf("dentro do novo máximo: %d %v", n, err)
	}
	c.add(time.Hour + time.Minute)
	if n, err := e.Svc.SuspendIdle(ctx); n != 1 || err != nil {
		t.Fatalf("depois do novo máximo: %d %v", n, err)
	}
	e.Svc.Wait()
}
