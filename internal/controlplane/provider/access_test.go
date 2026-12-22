package provider_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"remote-agents/internal/agenttoken"
	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/provider"
)

// Uma sandbox de mais de 30 dias tinha no ambiente um token vencido, e retomar só
// ligava o mesmo container: ela nunca mais conectava. Vale nos dois providers.
func TestSandboxVelhaVoltaAConectar(t *testing.T) {
	ctx := context.Background()
	keys := agenttoken.Keys{Current: cptest.Key}
	for name, simulated := range provider.Simulated() {
		t.Run(name, func(t *testing.T) {
			e := cptest.Setup(t, nil, nil)
			prov, env := simulated(t)
			e.Build(cp.Config{AgentKeys: keys, MaxPerUser: 2, SandboxImage: "img:dev", Network: "net"}, e.Store, prov, nil, nil)
			now := time.Now()
			e.Svc.UseClock(func() time.Time { return now })
			sb := cptest.RunningSandbox(t, e)
			before := env(sb.ProviderRef)
			cycle := func() map[string]string {
				t.Helper()
				if _, err := e.Svc.Suspend(ctx, e.Ana, sb.ID); err != nil {
					t.Fatal(err)
				}
				cptest.WaitState(t, e, sb.ID, cp.StateSuspended)
				now = now.Add(31 * 24 * time.Hour)
				if _, err := e.Svc.Resume(ctx, e.Ana, sb.ID); err != nil {
					t.Fatal(err)
				}
				sb = cptest.WaitState(t, e, sb.ID, cp.StateRunning)
				return env(sb.ProviderRef)
			}
			after := cycle()
			if _, err := keys.Verify(before["AGENTD_TOKEN"], now); !errors.Is(err, agenttoken.ErrExpired) {
				t.Fatalf("o token de antes: %v", err)
			}
			if _, err := keys.Verify(after["AGENTD_TOKEN"], now); err != nil {
				t.Errorf("o container retomado não consegue entrar: %v", err)
			}
			if !strings.Contains(sb.LastError, "tinha vencido") {
				t.Errorf("aviso: %q", sb.LastError)
			}
			// Quem renova não precisa de outro container, por mais que o tempo passe.
			reply, err := e.Svc.RenewAgent(ctx, sb.ID, after["AGENTD_CREDENTIAL"])
			if err != nil {
				t.Fatal(err)
			}
			if kept := cycle(); kept["AGENTD_CREDENTIAL"] != after["AGENTD_CREDENTIAL"] || sb.LastError != "" {
				t.Errorf("o container deveria ser o mesmo: %q", sb.LastError)
			}
			if _, err := e.Svc.RenewAgent(ctx, sb.ID, reply.Credential); err != nil {
				t.Errorf("a credencial guardada não vence: %v", err)
			}
		})
	}
}
