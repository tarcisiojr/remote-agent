package relay

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"remote-agents/internal/agenttoken"
	"remote-agents/internal/protocol"
)

func TestMuitasSandboxesEsperamAVez(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := newCrowd(2, 1, 20*time.Second)
		var now, most, served atomic.Int64
		var all sync.WaitGroup
		for i := range 10 {
			all.Go(func() {
				leave, err := c.enter(t.Context(), string(rune('a'+i)))
				if err != nil {
					t.Error(err)
					return
				}
				defer leave()
				most.Store(max(most.Load(), now.Add(1)))
				time.Sleep(time.Second)
				now.Add(-1)
				served.Add(1)
			})
		}
		all.Wait()
		if served.Load() != 10 || most.Load() > 2 {
			t.Errorf("%d atendidas, %d ao mesmo tempo", served.Load(), most.Load())
		}
		if len(c.now) != 0 {
			t.Errorf("ficaram contas: %v", c.now)
		}
	})
}

func TestUmaSandboxNaoOcupaOLugarDasOutras(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := newCrowd(2, 1, 20*time.Second)
		leave, err := c.enter(t.Context(), "a")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := c.enter(t.Context(), "a"); !errors.Is(err, errCrowded) {
			t.Errorf("%v", err)
		}
		other, err := c.enter(t.Context(), "b")
		if err != nil {
			t.Fatal(err)
		}
		began := time.Now()
		if _, err := c.enter(t.Context(), "c"); !errors.Is(err, errCrowded) || time.Since(began) != 20*time.Second {
			t.Errorf("%v em %s", err, time.Since(began))
		}
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if _, err := c.enter(ctx, "c"); !errors.Is(err, context.Canceled) {
			t.Errorf("%v", err)
		}
		other()
		leave()
		if leave, err = c.enter(t.Context(), "a"); err != nil {
			t.Fatalf("o lugar não voltou: %v", err)
		}
		leave()
	})
}

func TestVariaveisEPerfilTemLimite(t *testing.T) {
	platform := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "ok") }))
	defer platform.Close()
	a := newAccessRelay(t, oneKey)
	a.srv.asking = newCrowd(1, 1, time.Millisecond)
	get := func(path string) int {
		req, _ := http.NewRequest(http.MethodGet, a.ts.URL+path, nil)
		req.Header.Set("Authorization", "Bearer "+tok("sbx-a"))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		return resp.StatusCode
	}
	leave, err := a.srv.asking.enter(t.Context(), "sbx-outra")
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{protocol.AgentVariablesPath, protocol.AgentProfilePath} {
		if code := get(path); code != http.StatusServiceUnavailable {
			t.Errorf("%s com tudo ocupado: %d", path, code)
		}
	}
	leave()
	for _, path := range []string{protocol.AgentVariablesPath, protocol.AgentProfilePath} {
		if code := get(path); code != http.StatusOK {
			t.Errorf("%s: %d", path, code)
		}
	}
}

// O token do ambiente, que o agentd antigo mostra ao voltar, também é perguntado.
func TestTokenDoAmbienteTemLimite(t *testing.T) {
	a := newAccessRelay(t, oneKey)
	a.srv.asking = newCrowd(1, 1, time.Millisecond)
	boot := a.issue(t, oneKey, agenttoken.Boot, "sbx-a", time.Hour)
	leave, err := a.srv.asking.enter(t.Context(), "sbx-outra")
	if err != nil {
		t.Fatal(err)
	}
	if tools, _ := a.status(t, boot); tools != http.StatusUnauthorized {
		t.Errorf("com tudo ocupado: %d", tools)
	}
	a.mu.Lock()
	if a.issued != "" {
		t.Error("perguntou ao control plane sem lugar")
	}
	a.mu.Unlock()
	leave()
	if tools, _ := a.status(t, boot); tools != http.StatusOK {
		t.Errorf("com lugar: %d", tools)
	}
}
