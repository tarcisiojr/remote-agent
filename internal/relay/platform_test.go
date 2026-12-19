package relay

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"remote-agents/internal/protocol"
)

func platformRelay(t *testing.T, platformURL string) *httptest.Server {
	t.Helper()
	srv, err := NewServer(Config{AgentKey: testKey, APIToken: "interno", PlatformURL: platformURL}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return ts
}

func callPlatform(t *testing.T, ts *httptest.Server, token string) (int, string) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, ts.URL+protocol.AgentMCPPath+"?x=1", strings.NewReader("corpo"))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set(protocol.SandboxHeader, "sbx-vitima")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(data)
}

func TestFerramentasSeguemComASandboxDoToken(t *testing.T) {
	platform := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		_, _ = io.WriteString(w, strings.Join([]string{r.URL.String(), strings.Join(r.Header.Values(protocol.SandboxHeader), "+"), r.Header.Get("Authorization"), string(body)}, "|"))
	}))
	ts := platformRelay(t, platform.URL)
	// A sandbox vem do token, mesmo que o agente diga ser outra.
	if status, got := callPlatform(t, ts, tok("sbx-a")); status != http.StatusOK || got != "/internal/mcp|sbx-a|Bearer interno|corpo" {
		t.Fatalf("%d %q", status, got)
	}
	if status, _ := callPlatform(t, ts, "falso"); status != http.StatusUnauthorized {
		t.Fatalf("token falso: %d", status)
	}
	platform.Close()
	if status, _ := callPlatform(t, ts, tok("sbx-a")); status != http.StatusBadGateway {
		t.Fatalf("control plane fora do ar: %d", status)
	}
}

func TestFerramentasDesligadasEConfiguracaoInvalida(t *testing.T) {
	if status, _ := callPlatform(t, platformRelay(t, ""), tok("sbx-a")); status != http.StatusNotFound {
		t.Fatalf("sem control plane: %d", status)
	}
	for _, cfg := range []Config{
		{AgentKey: testKey, APIToken: "x", PlatformURL: "controlplane:8090"},
		{AgentKey: testKey, PlatformURL: "http://controlplane:8090"},
	} {
		if _, err := NewServer(cfg, slog.Default()); err == nil {
			t.Errorf("deveria recusar %q", cfg.PlatformURL)
		}
	}
}
