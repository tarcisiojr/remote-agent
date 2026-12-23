package relay

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"remote-agents/internal/agenttoken"
	"remote-agents/internal/protocol"
)

func platformRelay(t *testing.T, platformURL string) *httptest.Server {
	t.Helper()
	srv, err := NewServer(Config{AgentKeys: agenttoken.Keys{Current: testKey}, APIToken: "interno", PlatformURL: platformURL}, slog.New(slog.NewTextHandler(io.Discard, nil)))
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

func TestVariaveisSeguemComASandboxDoToken(t *testing.T) {
	platform := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, r.Method+" "+r.URL.Path+" "+strings.Join(r.Header.Values(protocol.SandboxHeader), "+"))
	}))
	defer platform.Close()
	ts := platformRelay(t, platform.URL)
	call := func(method, token string) (int, string) {
		req, _ := http.NewRequest(method, ts.URL+protocol.AgentVariablesPath, nil)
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
	if status, got := call(http.MethodGet, tok("sbx-a")); status != http.StatusOK || got != "GET /internal/variables sbx-a" {
		t.Errorf("%d %q", status, got)
	}
	if status, _ := call(http.MethodGet, "falso"); status != http.StatusUnauthorized {
		t.Errorf("token falso: %d", status)
	}
	if status, _ := call(http.MethodPost, tok("sbx-a")); status == http.StatusOK {
		t.Error("a sandbox só lê")
	}
}

func TestFerramentasDesligadasEConfiguracaoInvalida(t *testing.T) {
	if status, _ := callPlatform(t, platformRelay(t, ""), tok("sbx-a")); status != http.StatusNotFound {
		t.Fatalf("sem control plane: %d", status)
	}
	for _, cfg := range []Config{
		{AgentKeys: agenttoken.Keys{Current: testKey}, APIToken: "x", PlatformURL: "controlplane:8090"},
		{AgentKeys: agenttoken.Keys{Current: testKey}, PlatformURL: "http://controlplane:8090"},
	} {
		if _, err := NewServer(cfg, slog.Default()); err == nil {
			t.Errorf("deveria recusar %q", cfg.PlatformURL)
		}
	}
}

func TestGitSegueComASandboxDoToken(t *testing.T) {
	platform := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, strings.Join([]string{r.URL.String(), strings.Join(r.Header.Values(protocol.SandboxHeader), "+"), r.Header.Get("Authorization"), r.Header.Get(protocol.SessionHeader)}, "|"))
	}))
	defer platform.Close()
	ts := platformRelay(t, platform.URL)
	user := "sandbox"
	call := func(password string) (*http.Response, string) {
		req, _ := http.NewRequest(http.MethodGet, ts.URL+protocol.AgentGitPath+"github.com/a/b/info/refs?service=git-upload-pack", nil)
		req.SetBasicAuth(user, password)
		req.Header.Set(protocol.SandboxHeader, "sbx-vitima")
		req.Header.Set(protocol.SessionHeader, "cabecalho")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		data, _ := io.ReadAll(resp.Body)
		return resp, string(data)
	}
	if _, got := call(tok("sbx-a")); got != "/internal/git/github.com/a/b/info/refs?service=git-upload-pack|sbx-a|Bearer interno|" {
		t.Fatalf("%q", got)
	}
	// A sessão vem no usuário da credencial; um id inválido não passa.
	for name, session := range map[string]string{"session.s1": "s1", "session.../x": "", "s1": ""} {
		user = name
		if _, got := call(tok("sbx-a")); !strings.HasSuffix(got, "|Bearer interno|"+session) {
			t.Errorf("usuário %s: %q", name, got)
		}
	}
	if resp, _ := call("falso"); resp.StatusCode != http.StatusUnauthorized || !strings.HasPrefix(resp.Header.Get("WWW-Authenticate"), "Basic") {
		t.Fatalf("token falso: %d %v", resp.StatusCode, resp.Header)
	}
}

// O id do servidor MCP segue no caminho, e a sandbox é a do token.
func TestServidorMCPSegueComASandboxDoToken(t *testing.T) {
	platform := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, strings.Join([]string{r.URL.String(), strings.Join(r.Header.Values(protocol.SandboxHeader), "+"), r.Header.Get("Authorization"), r.Header.Get(protocol.SessionHeader)}, "|"))
	}))
	defer platform.Close()
	ts := platformRelay(t, platform.URL)
	call := func(path, token string) (int, string) {
		req, _ := http.NewRequest(http.MethodPost, ts.URL+path, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set(protocol.SandboxHeader, "sbx-vitima")
		req.Header.Set(protocol.SessionHeader, "s1")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		data, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(data)
	}
	if _, got := call(protocol.AgentMCPServersPath+"mcp-1?x=1", tok("sbx-a")); got != "/internal/mcp-servers/mcp-1|sbx-a|Bearer interno|s1" {
		t.Errorf("%q", got)
	}
	if status, _ := call(protocol.AgentMCPServersPath+"mcp-1", "falso"); status != http.StatusUnauthorized {
		t.Errorf("token falso: %d", status)
	}
	if status, got := call(protocol.AgentMCPServersPath+"mcp-1/profile", tok("sbx-a")); status != http.StatusNotFound {
		t.Errorf("outro caminho: %d %q", status, got)
	}
}

// O perfil é o da sandbox do token: dizer que é outra não adianta.
func TestPerfilSegueComASandboxDoToken(t *testing.T) {
	platform := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, strings.Join([]string{r.Method, r.URL.String(), strings.Join(r.Header.Values(protocol.SandboxHeader), "+"), r.Header.Get("Authorization")}, "|"))
	}))
	defer platform.Close()
	ts := platformRelay(t, platform.URL)
	call := func(method, token string) (int, string) {
		req, _ := http.NewRequest(method, ts.URL+protocol.AgentProfilePath+"?sandbox=sbx-vitima", nil)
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
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		if _, got := call(method, tok("sbx-a")); got != method+"|/internal/profile|sbx-a|Bearer interno" {
			t.Errorf("%q", got)
		}
	}
	if status, _ := call(http.MethodGet, "falso"); status != http.StatusUnauthorized {
		t.Errorf("token falso: %d", status)
	}
	if status, _ := call(http.MethodDelete, tok("sbx-a")); status == http.StatusOK {
		t.Error("só GET e POST")
	}
}
