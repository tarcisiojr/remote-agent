package relayclient

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/protocol"
)

func TestListEProxy(t *testing.T) {
	var gotPath, gotAuth, gotCookie string
	relay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth, gotCookie = r.Header.Get("Authorization"), r.Header.Get("Cookie")
		if r.URL.Path == "/v1/sandboxes" {
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []map[string]any{{"id": "sbx-1", "version": "dev"}}})
			return
		}
		gotPath = r.URL.Path
		w.WriteHeader(http.StatusCreated)
	}))
	defer relay.Close()

	c, err := New(relay.URL+"/", "tok", "")
	if err != nil {
		t.Fatal(err)
	}
	list, err := c.List(context.Background())
	if err != nil || len(list) != 1 || list[0].ID != "sbx-1" || gotAuth != "Bearer tok" {
		t.Fatalf("List = %+v, %v, auth=%q", list, err, gotAuth)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/v1/sandboxes/sbx-1/sessions", nil)
	req.Header.Set("Cookie", "ra_session=segredo")
	rec := httptest.NewRecorder()
	c.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated || gotPath != "/v1/sandboxes/sbx-1/sessions" || gotAuth != "Bearer tok" || gotCookie != "" {
		t.Fatalf("proxy: %d path=%q auth=%q cookie=%q", rec.Code, gotPath, gotAuth, gotCookie)
	}
}

func TestErros(t *testing.T) {
	if _, err := New("sem-esquema", "t", ""); err == nil {
		t.Fatal("URL inválida deveria falhar")
	}
	down := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer down.Close()
	c, _ := New(down.URL, "t", "")
	if _, err := c.List(context.Background()); err == nil {
		t.Fatal("status de erro deveria falhar")
	}
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("{")) }))
	defer bad.Close()
	c, _ = New(bad.URL, "t", "")
	if _, err := c.List(context.Background()); err == nil {
		t.Fatal("JSON inválido deveria falhar")
	}
	c, _ = New("http://127.0.0.1:1", "t", "")
	if _, err := c.List(context.Background()); err == nil {
		t.Fatal("Relay fora do ar deveria falhar")
	}
}

func TestSessaoLevaOAgente(t *testing.T) {
	var got struct {
		Command string
		Agent   *protocol.SessionAgent
	}
	relay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&got)
		_ = json.NewEncoder(w).Encode(map[string]string{"name": "s1"})
	}))
	defer relay.Close()
	c, _ := New(relay.URL, "tok", "")
	want := protocol.SessionAgent{ID: "acme-copia", Installed: true}
	if _, err := c.CreateSession(context.Background(), "sbx-1", "", cp.AgentLaunch{Command: "acme", Agent: &want}, nil); err != nil {
		t.Fatal(err)
	}
	if got.Command != "acme" || got.Agent == nil || *got.Agent != want {
		t.Fatalf("o Relay recebeu %+v", got)
	}
}

// Só a sessão que pode ser confundida com outra exige um agentd que as separe.
func TestSessaoAmbiguaExigeAgentdQueSepareOsAgentes(t *testing.T) {
	var requires []string
	relay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Requires []string }
		_ = json.NewDecoder(r.Body).Decode(&body)
		if requires = body.Requires; len(requires) > 0 {
			w.WriteHeader(http.StatusConflict)
			_, _ = w.Write([]byte(`{"error":{"code":"sandbox_outdated","message":"x"}}`))
			return
		}
		_, _ = w.Write([]byte(`{"name":"s1"}`))
	}))
	defer relay.Close()
	c, _ := New(relay.URL, "tok", "")
	if _, err := c.CreateSession(context.Background(), "sbx-1", "", cp.AgentLaunch{Command: "acme"}, nil); err != nil || requires != nil {
		t.Fatalf("sem ambiguidade: %v %v", err, requires)
	}
	_, err := c.CreateSession(context.Background(), "sbx-1", "", cp.AgentLaunch{Command: "acme", Ambiguous: true}, nil)
	if !errors.Is(err, cp.ErrSandboxOutdated) || !slices.Equal(requires, []string{protocol.FeatureSessionAgent}) {
		t.Fatalf("ambígua: %v %v", err, requires)
	}
}

func TestComandosDeSessao(t *testing.T) {
	var got []string
	relay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		got = append(got, r.Method+" "+r.URL.Path+" "+body["name"]+body["command"]+body["text"])
		switch {
		case r.URL.Path == "/v1/sandboxes/sbx-1/sessions":
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]string{"name": "s1"})
		case r.URL.Path == "/v1/sandboxes/sbx-1/sessions/s1/input":
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNotFound)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"message": "sessão não encontrada"}})
		}
	}))
	defer relay.Close()
	c, _ := New(relay.URL, "tok", "")
	ctx := context.Background()
	if name, err := c.CreateSession(ctx, "sbx-1", "", cp.AgentLaunch{Command: "claude"}, nil); err != nil || name != "s1" {
		t.Fatalf("CreateSession = %q, %v", name, err)
	}
	if err := c.SendInput(ctx, "sbx-1", "s1", "continue"); err != nil {
		t.Fatal(err)
	}
	if err := c.SendInput(ctx, "sbx-1", "sumiu", "x"); err == nil || !strings.Contains(err.Error(), "sessão não encontrada") {
		t.Fatalf("erro do Relay deveria trazer a mensagem: %v", err)
	}
	if got[0] != "POST /v1/sandboxes/sbx-1/sessions claude" || got[1] != "POST /v1/sandboxes/sbx-1/sessions/s1/input continue" {
		t.Fatalf("chamadas: %v", got)
	}
	down, _ := New("http://127.0.0.1:1", "t", "")
	if _, err := down.CreateSession(ctx, "x", "", cp.AgentLaunch{Command: "claude"}, nil); err == nil {
		t.Fatal("Relay fora do ar deveria falhar")
	}
}

func TestRelayComCAInterna(t *testing.T) {
	relay := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"items":[{"id":"sbx-1"}]}`))
	}))
	defer relay.Close()
	ca := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: relay.Certificate().Raw}))
	trusted, err := New(relay.URL, "t", ca)
	if err != nil {
		t.Fatal(err)
	}
	if list, err := trusted.List(context.Background()); err != nil || len(list) != 1 {
		t.Fatalf("com a CA: %v %v", list, err)
	}
	rec := httptest.NewRecorder()
	trusted.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/sandboxes", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("proxy com a CA: %d", rec.Code)
	}
	untrusted, _ := New(relay.URL, "t", "")
	if _, err := untrusted.List(context.Background()); err == nil {
		t.Fatal("sem a CA a conexão deveria ser recusada")
	}
	if _, err := New(relay.URL, "t", "não é PEM"); err == nil {
		t.Fatal("CA inválida deveria falhar")
	}
}

func TestDialPort(t *testing.T) {
	relay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/sandboxes/sbx-1/ports/8090" || r.Header.Get("Authorization") != "Bearer tok" {
			http.Error(w, "não", http.StatusForbidden)
			return
		}
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		_, data, err := c.Read(r.Context())
		if err == nil {
			_ = c.Write(r.Context(), websocket.MessageBinary, append([]byte("eco "), data...))
		}
		c.Close(websocket.StatusNormalClosure, "")
	}))
	defer relay.Close()
	c, err := New(relay.URL, "tok", "")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	conn, err := c.DialPort(ctx, "sbx-1", 8090)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_, _ = conn.Write([]byte("oi"))
	got, _ := io.ReadAll(conn)
	if string(got) != "eco oi" {
		t.Fatalf("%q", got)
	}
	if _, err := c.DialPort(ctx, "sbx-2", 8090); err == nil {
		t.Fatal("recusa do Relay")
	}
}

func TestVariaveisDaSandbox(t *testing.T) {
	var got []string
	relay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		got = append(got, r.Method+" "+r.URL.Path+" "+body["value"]+body["text"]+body["want"])
		w.WriteHeader(http.StatusNoContent)
	}))
	defer relay.Close()
	c, _ := New(relay.URL, "tok", "")
	ctx := context.Background()
	if err := c.SetEnv(ctx, "sbx-1", "A", "1"); err != nil {
		t.Fatal(err)
	}
	if err := c.UnsetEnv(ctx, "sbx-1", "A"); err != nil {
		t.Fatal(err)
	}
	if err := c.NoteSession(ctx, "sbx-1", "s1", "q", "A"); err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got[0] != "PUT /v1/sandboxes/sbx-1/env/A 1" || got[1] != "DELETE /v1/sandboxes/sbx-1/env/A " || got[2] != "POST /v1/sandboxes/sbx-1/sessions/s1/notes qA" {
		t.Fatalf("chamadas: %q", got)
	}
}

func TestMudancasDoWorkspace(t *testing.T) {
	relay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("path") == "nada" {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":{"message":"não mudou"}}`))
			return
		}
		_, _ = w.Write([]byte(`{"path":"` + r.URL.Path + "?" + r.URL.RawQuery + `"}`))
	}))
	defer relay.Close()
	c, _ := New(relay.URL, "tok", "")
	var out json.RawMessage
	if err := c.Workspace(context.Background(), "sbx-1", "a b.go", &out); err != nil || string(out) != `{"path":"/v1/sandboxes/sbx-1/workspace?path=a+b.go"}` {
		t.Fatalf("workspace: %s %v", out, err)
	}
	err := c.Workspace(context.Background(), "sbx-1", "nada", &out)
	var status *StatusError
	if !errors.As(err, &status) || status.HTTPStatus() != http.StatusNotFound || err.Error() != "o Relay respondeu 404: não mudou" {
		t.Fatalf("recusa: %v", err)
	}
}

func TestAplicaPerfil(t *testing.T) {
	got := ""
	relay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Method + " " + r.URL.Path
		w.WriteHeader(http.StatusNoContent)
	}))
	defer relay.Close()
	c, _ := New(relay.URL, "tok", "")
	if err := c.ApplyProfile(context.Background(), "sbx-1"); err != nil || got != "POST /v1/sandboxes/sbx-1/profile" {
		t.Fatalf("%q %v", got, err)
	}
}

func TestRevoke(t *testing.T) {
	var got string
	status := http.StatusNoContent
	relay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		got = r.Method + " " + r.URL.Path + " " + strings.TrimSpace(string(body))
		w.WriteHeader(status)
	}))
	defer relay.Close()
	c, _ := New(relay.URL, "tok", "")
	if err := c.Revoke(context.Background(), "sbx-1", time.UnixMilli(1234)); err != nil || got != `POST /v1/sandboxes/sbx-1/revoke {"before":1234}` {
		t.Errorf("%q %v", got, err)
	}
	status = http.StatusBadGateway
	if err := c.Revoke(context.Background(), "sbx-1", time.Now()); err == nil {
		t.Error("a falha precisa chegar a quem revoga")
	}
}

func TestWatch(t *testing.T) {
	relay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/sandboxes/sbx-1/sessions/s1/watch" || r.Header.Get("Authorization") != "Bearer tok" {
			w.WriteHeader(http.StatusConflict)
			_, _ = w.Write([]byte(`{"error":{"message":"suspenda e retome"}}`))
			return
		}
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		_ = c.Write(r.Context(), websocket.MessageBinary, []byte("tela"))
		c.Close(websocket.StatusNormalClosure, "")
	}))
	defer relay.Close()
	c, _ := New(relay.URL, "tok", "")
	ctx := context.Background()
	conn, err := c.Watch(ctx, "sbx-1", "s1")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	if _, got, err := conn.Read(ctx); err != nil || string(got) != "tela" {
		t.Fatalf("%q %v", got, err)
	}
	var refused *StatusError
	if _, err := c.Watch(ctx, "sbx-2", "s1"); !errors.As(err, &refused) || refused.Status != http.StatusConflict || refused.Message != "suspenda e retome" {
		t.Fatalf("recusa: %v", err)
	}
	down, _ := New("http://127.0.0.1:1", "t", "")
	if _, err := down.Watch(ctx, "sbx-1", "s1"); err == nil || errors.As(err, &refused) {
		t.Fatalf("Relay fora do ar: %v", err)
	}
}
