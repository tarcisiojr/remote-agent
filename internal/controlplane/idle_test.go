package controlplane_test

import (
	"context"
	"errors"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/protocol"
)

func TestSuspendeSoSandboxesOciosas(t *testing.T) {
	ctx := context.Background()
	old, recent := time.Now().Add(-3*time.Hour), time.Now()
	session := func(last time.Time, attached int) []protocol.SessionInfo {
		return []protocol.SessionInfo{{Name: "velha", LastActivity: old}, {Name: "s", LastActivity: last, Attached: attached}}
	}
	// O limite negativo põe tudo no passado, sem depender da precisão do relógio.
	tests := []struct {
		name     string
		sessions []protocol.SessionInfo
		offline  bool
		timeout  time.Duration
		want     cp.SandboxState
	}{
		{"agente parado e ninguém olhando", session(old, 0), false, -time.Second, cp.StateSuspended},
		{"sem sessões", nil, false, -time.Second, cp.StateSuspended},
		{"terminal aberto", session(old, 1), false, -time.Second, cp.StateRunning},
		{"agente trabalhando", session(recent.Add(time.Hour), 0), false, -time.Second, cp.StateRunning},
		{"recém-criada", nil, false, time.Hour, cp.StateRunning},
		{"desconectada do Relay", nil, true, -time.Second, cp.StateRunning},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			live := &fakeLive{}
			e := setup(t, live, nil)
			sb := sandboxRodando(t, e)
			live.list = []cp.LiveSandbox{{ID: "sbx-desconhecida"}}
			if !tt.offline {
				live.list = append(live.list, cp.LiveSandbox{ID: sb.ID, Sessions: tt.sessions})
			}
			n, err := e.svc.SuspendIdle(ctx, tt.timeout)
			if err != nil || (n == 1) != (tt.want == cp.StateSuspended) {
				t.Fatalf("SuspendIdle = %d, %v", n, err)
			}
			waitState(t, e, sb.ID, tt.want)
			audit, _ := e.store.PageAudit(ctx, cp.PageQuery{Limit: 1})
			if tt.want == cp.StateSuspended && (audit[0].Action != "sandbox.suspend_idle" || audit[0].Actor != "Plataforma") {
				t.Fatalf("auditoria: %+v", audit)
			}
		})
	}
}

func TestOciosidadeSemRelay(t *testing.T) {
	ctx := context.Background()
	if n, err := setup(t, nil, nil).svc.SuspendIdle(ctx, time.Nanosecond); n != 0 || err != nil {
		t.Fatalf("sem Relay configurado: %d %v", n, err)
	}
	e := setup(t, fakeLive{err: errors.New("relay fora")}, nil)
	sb := sandboxRodando(t, e)
	if _, err := e.svc.SuspendIdle(ctx, time.Nanosecond); err == nil {
		t.Fatal("o erro do Relay deveria aparecer")
	}
	waitState(t, e, sb.ID, cp.StateRunning)
}

func TestWatchIdle(t *testing.T) {
	live := &fakeLive{}
	e := setup(t, live, nil)
	sb := sandboxRodando(t, e)
	live.list = []cp.LiveSandbox{{ID: sb.ID}}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	// Negativo só para o teste: põe tudo no passado.
	_ = e.store.SetLimits(ctx, &cp.Limits{IdleSuspend: -1})
	go func() { e.svc.WatchIdle(ctx, time.Millisecond); close(done) }()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if got, _ := e.store.GetSandbox(ctx, sb.ID); got.State == cp.StateSuspended {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("a sandbox ociosa não foi suspensa")
		}
		time.Sleep(time.Millisecond)
	}
	cancel()
	<-done
}
