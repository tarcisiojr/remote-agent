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

const days = 24 * time.Hour

// clock é o relógio que os testes adiantam e atrasam.
type clock struct {
	mu sync.Mutex
	at time.Time
}

func (c *clock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.at
}

func (c *clock) add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.at = c.at.Add(d)
}

// forgotten é uma sandbox suspensa, com o trabalho nesse estado.
type forgotten struct {
	cptest.Env
	t     *testing.T
	id    string
	clock *clock
	chat  *chat
}

func forget(t *testing.T, work cp.WorkState, keep time.Duration) *forgotten {
	t.Helper()
	ctx := context.Background()
	f := &forgotten{Env: cptest.Setup(t, nil, nil), t: t, clock: &clock{at: time.Now()}, chat: &chat{}}
	f.Svc.UseClock(f.clock.now)
	f.Svc.UseNotifier(f.chat, "https://agents.example.com")
	f.id = cptest.RunningSandbox(t, f.Env).ID
	if _, err := f.Svc.Suspend(ctx, f.Ana, f.id); err != nil {
		t.Fatal(err)
	}
	cptest.WaitState(t, f.Env, f.id, cp.StateSuspended)
	if err := f.Store.SetSandboxWork(ctx, f.id, work); err != nil {
		t.Fatal(err)
	}
	f.keep(keep)
	return f
}

// keep muda o prazo das suspensas.
func (f *forgotten) keep(d time.Duration) {
	f.t.Helper()
	l := f.Svc.DefaultLimits()
	l.KeepSuspended = int64(d / time.Second)
	if err := f.Store.SetLimits(context.Background(), &l); err != nil {
		f.t.Fatal(err)
	}
}

// round roda a limpeza uma vez.
func (f *forgotten) round() {
	f.t.Helper()
	if err := f.Svc.ReclaimSuspended(context.Background()); err != nil {
		f.t.Fatal(err)
	}
	f.Svc.Wait()
}

func (f *forgotten) sandbox() cp.Sandbox {
	f.t.Helper()
	sb, err := f.Store.GetSandbox(context.Background(), f.id)
	if err != nil {
		f.t.Fatal(err)
	}
	return sb
}

func (f *forgotten) gone() bool {
	_, err := f.Store.GetSandbox(context.Background(), f.id)
	return errors.Is(err, cp.ErrNotFound)
}

func (f *forgotten) lifecycle() cp.Lifecycle {
	f.t.Helper()
	v, err := f.Svc.View(context.Background(), f.Ana, f.id)
	if err != nil {
		f.t.Fatal(err)
	}
	return v.Lifecycle
}

func TestSuspensaEsquecidaAvisaEsperaEApaga(t *testing.T) {
	f := forget(t, cp.WorkClean, 30*days)
	f.round()
	if sb := f.sandbox(); sb.DeleteAt != nil || len(f.chat.all()) != 0 {
		t.Fatalf("cedo demais: %+v", sb.Retention)
	}
	if l := f.lifecycle(); l.DeleteAt == nil || l.DeleteNoticed || l.Origin != cp.FromOrganization {
		t.Fatalf("a previsão aparece antes do aviso: %+v", l)
	}
	f.clock.add(24 * days)
	f.round()
	sb := f.sandbox()
	if sb.DeleteAt == nil || sb.DeleteAt.Before(f.clock.now().Add(6*days)) || !sb.NoticeSent || sb.State != cp.StateSuspended {
		t.Fatalf("aviso: %+v", sb.Retention)
	}
	f.round() // não repete o aviso
	sent := f.chat.all()
	if len(sent) != 1 || !strings.Contains(sent[0], sb.DeleteAt.UTC().Format("02/01/2006")) || !strings.Contains(sent[0], f.id) {
		t.Fatalf("canal: %v", sent)
	}
	if l := f.lifecycle(); !l.DeleteNoticed || !l.DeleteAt.Equal(*sb.DeleteAt) {
		t.Fatalf("a sandbox mostra a data: %+v", l)
	}
	f.clock.add(5 * days)
	f.round()
	if f.gone() {
		t.Fatal("apagou antes da data")
	}
	f.clock.add(3 * days)
	f.round()
	if !f.gone() {
		t.Fatal("a data passou")
	}
	audit, _ := f.Store.PageAudit(context.Background(), cp.PageQuery{Limit: 2})
	if audit[0].Action != "sandbox.delete_expired" || audit[1].Action != "sandbox.delete_notice" {
		t.Fatalf("auditoria: %+v", audit)
	}
}

func TestDesligadaPorPadraoELigarDaSeteDias(t *testing.T) {
	f := forget(t, cp.WorkClean, 0)
	f.clock.add(300 * days)
	f.round()
	if sb := f.sandbox(); sb.DeleteAt != nil || f.lifecycle() != (cp.Lifecycle{}) {
		t.Fatalf("desligada: %+v", sb.Retention)
	}
	for _, keep := range []time.Duration{90 * days, 7 * days} { // ligar, e depois encurtar
		f.keep(keep)
		f.round()
		if sb := f.sandbox(); sb.DeleteAt == nil || sb.DeleteAt.Before(f.clock.now().Add(7*days-time.Second)) {
			t.Fatalf("prazo de %s: %+v", keep, sb.Retention)
		}
	}
	if len(f.chat.all()) != 1 {
		t.Fatalf("a data prometida não muda: %v", f.chat.all())
	}
	f.keep(0)
	f.round()
	f.clock.add(30 * days)
	f.round()
	if sb := f.sandbox(); sb.DeleteAt != nil {
		t.Fatalf("desligar desfaz: %+v", sb.Retention)
	}
}

func TestMudancasEntreOAvisoEAExclusao(t *testing.T) {
	ctx := context.Background()
	for name, c := range map[string]struct {
		change func(f *forgotten)
		gone   bool
	}{
		"nada":              {func(*forgotten) {}, true},
		"reinício":          {func(f *forgotten) { f.restart() }, true},
		"prazo encurtado":   {func(f *forgotten) { f.keep(8 * days) }, true},
		"prazo ampliado":    {func(f *forgotten) { f.keep(300 * days) }, false},
		"limpeza desligada": {func(f *forgotten) { f.keep(0) }, false},
		"relógio volta":     {func(f *forgotten) { f.clock.add(-60 * days) }, false},
		"fixada":            {func(f *forgotten) { f.must(f.Svc.PinSandbox(ctx, f.Ana, f.id, true)) }, false},
		"fixada e solta": {func(f *forgotten) {
			f.must(f.Svc.PinSandbox(ctx, f.Ana, f.id, true))
			f.must(f.Svc.PinSandbox(ctx, f.Ana, f.id, false))
		}, false}, // a contagem do aviso recomeça
		"retomada": {func(f *forgotten) {
			_, err := f.Svc.Resume(ctx, f.Ana, f.id)
			f.must(err)
			f.Svc.Wait()
		}, false},
	} {
		t.Run(name, func(t *testing.T) {
			f := forget(t, cp.WorkClean, 30*days)
			f.clock.add(30 * days)
			f.round()
			c.change(f)
			f.clock.add(7*days + time.Hour)
			f.round()
			if f.gone() != c.gone {
				t.Fatalf("apagada: %v, esperado %v", f.gone(), c.gone)
			}
		})
	}
}

func (f *forgotten) must(err error) {
	f.t.Helper()
	if err != nil {
		f.t.Fatal(err)
	}
}

// restart troca o serviço por outro sobre os mesmos dados, como num reinício.
func (f *forgotten) restart() {
	f.Build(cp.Config{AgentKeys: agenttoken.Keys{Current: cptest.Key}}, f.Store, f.Prov, nil, nil)
	f.Svc.UseClock(f.clock.now)
	f.Svc.UseNotifier(f.chat, "")
}

func TestCanalDeAvisoForaDoAr(t *testing.T) {
	f := forget(t, cp.WorkClean, 30*days)
	f.chat.err = errors.New("canal fora")
	f.clock.add(30 * days)
	f.round()
	if sb := f.sandbox(); sb.DeleteAt == nil || sb.NoticeSent {
		t.Fatalf("o aviso da interface vale, e o do canal fica por enviar: %+v", sb.Retention)
	}
	// Volta na véspera: a data é adiada para quem só soube agora ter três dias.
	f.clock.add(7*days - time.Hour)
	f.chat.err = nil
	f.round()
	sb := f.sandbox()
	if !sb.NoticeSent || sb.DeleteAt.Before(f.clock.now().Add(3*days)) {
		t.Fatalf("entrega atrasada: %+v", sb.Retention)
	}
	f.clock.add(2 * time.Hour)
	f.round()
	if f.gone() {
		t.Fatal("a data antiga não vale mais")
	}

	// Se nunca volta, vale o aviso da interface.
	f = forget(t, cp.WorkClean, 30*days)
	f.chat.err = errors.New("canal fora")
	f.clock.add(30 * days)
	f.round()
	f.clock.add(7*days + time.Hour)
	f.round()
	if !f.gone() {
		t.Fatal("o canal fora do ar não guarda a sandbox para sempre")
	}
}

func TestTrabalhoNaoEnviadoNuncaEhApagado(t *testing.T) {
	for work, hold := range map[cp.WorkState]string{cp.WorkUnsent: cp.HoldUnsent, cp.WorkUnknown: cp.HoldUnknown, "": cp.HoldUnknown} {
		f := forget(t, work, 30*days)
		for range 5 {
			f.clock.add(100 * days)
			f.round()
		}
		if sb := f.sandbox(); sb.DeleteAt != nil || sb.State != cp.StateSuspended {
			t.Errorf("%q: %+v", work, sb)
		}
		if sent := f.chat.all(); len(sent) != 1 || !strings.Contains(sent[0], "continua guardada") {
			t.Errorf("%q: o dono é avisado uma vez: %v", work, sent)
		}
		if l := f.lifecycle(); l.Hold != hold || l.DeleteAt != nil {
			t.Errorf("%q: %+v", work, l)
		}
	}
}

func TestSuspenderGuardaOQueNaoFoiEnviado(t *testing.T) {
	ctx := context.Background()
	for name, c := range map[string]struct {
		data string
		err  error
		busy bool
		live bool
		want cp.WorkState
	}{
		"tudo enviado":       {data: `{"repo":true,"unsent":{"commits":0,"files":0,"stashes":0}}`, live: true, want: cp.WorkClean},
		"commit local":       {data: `{"unsent":{"commits":1}}`, live: true, want: cp.WorkUnsent},
		"arquivo novo":       {data: `{"unsent":{"files":1}}`, live: true, want: cp.WorkUnsent},
		"guardado no stash":  {data: `{"unsent":{"stashes":1}}`, live: true, want: cp.WorkUnsent},
		"agentd antigo":      {data: `{"repo":true}`, live: true, want: cp.WorkUnknown},
		"não respondeu":      {err: errors.New("prazo"), live: true, want: cp.WorkUnknown},
		"desconectada":       {data: `{"unsent":{}}`, want: cp.WorkUnknown},
		"agente num comando": {data: `{"unsent":{}}`, live: true, busy: true, want: cp.WorkUnknown},
	} {
		live := &liveSessions{}
		e := cptest.Setup(t, live, nil)
		e.Svc.UseWorkspace(&workspaceStub{data: c.data, err: c.err})
		sb := cptest.RunningSandbox(t, e)
		if c.live {
			s := alerted("s1", "", "", time.Time{}, 0)
			s.Alert, s.Busy = nil, c.busy
			live.set(sb.ID, s)
		}
		if _, err := e.Svc.Suspend(ctx, e.Ana, sb.ID); err != nil {
			t.Fatal(err)
		}
		if got := cptest.WaitState(t, e, sb.ID, cp.StateSuspended); got.Work != c.want {
			t.Errorf("%s: %q, esperado %q", name, got.Work, c.want)
		}
	}
}

func TestLimpezaRodaSozinha(t *testing.T) {
	f := forget(t, cp.WorkClean, 7*days)
	f.clock.add(30 * days)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { f.Svc.WatchReclaim(ctx, time.Millisecond); close(done) }()
	for deadline := time.Now().Add(5 * time.Second); f.sandbox().DeleteAt == nil; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("ninguém foi avisado")
		}
	}
	cancel()
	<-done
}
