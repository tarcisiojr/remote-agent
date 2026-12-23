package controlplane_test

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/cptest"
)

// recorder guarda as medidas, com "!" nas que falharam.
type recorder struct {
	mu    sync.Mutex
	calls []string
}

func (r *recorder) add(name string, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err != nil {
		name = "!" + name
	}
	r.calls = append(r.calls, name)
}

func (r *recorder) SandboxOperation(op string, _ time.Duration, err error) { r.add(op, err) }
func (r *recorder) Routine(name string, err error)                         { r.add(name, err) }

func (r *recorder) Decision(name string) { r.add(name, nil) }

func (r *recorder) take() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := r.calls
	r.calls = nil
	return out
}

func TestMedeAsOperacoesDasSandboxes(t *testing.T) {
	ctx := context.Background()
	e := cptest.Setup(t, nil, nil)
	m := &recorder{}
	e.Svc.UseMeter(m)
	expect := func(step string, want ...string) {
		t.Helper()
		e.Svc.Wait()
		if got := m.take(); !slices.Equal(got, want) {
			t.Fatalf("%s: %v, esperava %v", step, got, want)
		}
	}
	sb := cptest.RunningSandbox(t, e)
	expect("criar", "create")
	if _, err := e.Svc.Suspend(ctx, e.Ana, sb.ID); err != nil {
		t.Fatal(err)
	}
	expect("suspender", "suspend")
	e.Prov.Fail["start"] = errors.New("sem espaço")
	if _, err := e.Svc.Resume(ctx, e.Ana, sb.ID); err != nil {
		t.Fatal(err)
	}
	expect("retomar com falha", "!resume")
	if err := e.Svc.Delete(ctx, e.Ana, sb.ID); err != nil {
		t.Fatal(err)
	}
	expect("apagar", "delete")
}

func TestMedeAsRotinas(t *testing.T) {
	live := &cptest.Live{}
	e := cptest.Setup(t, live, nil)
	m := &recorder{}
	e.Svc.UseMeter(m)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go e.Svc.WatchIdle(ctx, time.Millisecond)
	go e.Svc.WatchAlerts(ctx, time.Millisecond)
	missing := map[string]bool{cp.RoutineIdle: true, cp.RoutinePrints: true, cp.RoutineRepoBases: true, cp.RoutineAgentImages: true, cp.RoutineAlerts: true}
	for deadline := time.Now().Add(5 * time.Second); len(missing) > 0 && time.Now().Before(deadline); time.Sleep(time.Millisecond) {
		for _, name := range m.take() {
			delete(missing, name)
		}
	}
	if len(missing) > 0 {
		t.Errorf("rotinas sem medida: %v", missing)
	}
}
