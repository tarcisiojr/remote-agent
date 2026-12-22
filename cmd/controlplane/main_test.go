package main

import (
	"strings"
	"testing"
	"time"

	"remote-agents/internal/controlplane/provider"
)

func TestRelaySemTLSSoNoAmbienteLocal(t *testing.T) {
	for _, c := range []struct {
		agent, api string
		ok         bool
	}{
		{"wss://relay:8080", "https://relay:8080", true},
		{"ws://relay:8080", "https://relay:8080", false},
		{"wss://relay:8080", "http://relay:8080", false},
	} {
		if err := requireRelayTLS(c.agent, c.api); (err == nil) != c.ok {
			t.Errorf("%s %s: %v", c.agent, c.api, err)
		}
	}
}

func TestProviderDesconhecido(t *testing.T) {
	t.Setenv("CP_PROVIDER", "vmware")
	if _, err := computeProvider(); err == nil {
		t.Fatal("um provider desconhecido não pode cair no padrão")
	}
}

func TestInstanciaDoDocker(t *testing.T) {
	t.Setenv("CP_PROVIDER", "docker")
	for _, id := range []string{"", "a", "ra-e2e-79d871-1-abc", strings.Repeat("x", 63)} {
		t.Setenv("CP_INSTANCE_ID", id)
		p, err := computeProvider()
		if err != nil {
			t.Errorf("%q: %v", id, err)
			continue
		}
		if docker, ok := p.(*provider.Docker); !ok || docker.Instance != id {
			t.Errorf("%q não chegou ao provider: %+v", id, p)
		}
	}
	// O valor vira rótulo e filtro do Docker: nada que mude o sentido deles.
	for _, id := range []string{"-a", "Maiuscula", "a b", "a=b", `a"]`, "a\n", "ação", strings.Repeat("x", 64)} {
		t.Setenv("CP_INSTANCE_ID", id)
		if _, err := computeProvider(); err == nil || !strings.Contains(err.Error(), "CP_INSTANCE_ID") {
			t.Errorf("%q deveria ser recusado: %v", id, err)
		}
	}
}

func TestRitmoDasRotinas(t *testing.T) {
	const key = "CP_LOST_AFTER"
	for raw, want := range map[string]time.Duration{"": 2 * time.Minute, "10s": 10 * time.Second, "1s": time.Second} {
		t.Setenv(key, raw)
		if got, err := interval(key, 2*time.Minute); err != nil || got != want {
			t.Errorf("%q: %v %v", raw, got, err)
		}
	}
	// Zero ou negativo derrubaria o processo ao criar a rotina.
	for _, raw := range []string{"0", "-1m", "999ms", "10", "logo"} {
		t.Setenv(key, raw)
		if _, err := interval(key, 2*time.Minute); err == nil || !strings.Contains(err.Error(), key) {
			t.Errorf("%q deveria ser recusado: %v", raw, err)
		}
	}
}

func TestLimiteDeRepeticoes(t *testing.T) {
	for value, want := range map[string]int{"": 3, "1": 1, "100": 100, "0": 0, "101": 0, "-1": 0, "x": 0} {
		t.Setenv("CP_AGENT_REPEAT_LIMIT", value)
		if got, err := repeatLimit(); got != want || (err == nil) != (want > 0) {
			t.Errorf("%q: %d %v", value, got, err)
		}
	}
}
