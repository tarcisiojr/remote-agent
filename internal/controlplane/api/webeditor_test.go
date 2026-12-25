package api

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"remote-agents/internal/agenttoken"
	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/preview"
	"remote-agents/internal/controlplane/provider"
	"remote-agents/internal/controlplane/webeditor"
)

// editorHost sobe editores que já nascem atendendo, e é também o Relay que os alcança.
type editorHost struct {
	mu      sync.Mutex
	running map[string]provider.WebEditor
}

func (h *editorHost) StartWebEditor(_ context.Context, spec provider.WebEditorSpec) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.running[spec.ID] = provider.WebEditor{ID: spec.ID, SandboxID: spec.SandboxID, Running: true}
	return nil
}

func (h *editorHost) StopWebEditor(_ context.Context, id string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.running, id)
	return nil
}

func (h *editorHost) WebEditors(context.Context) ([]provider.WebEditor, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []provider.WebEditor
	for _, e := range h.running {
		out = append(out, e)
	}
	return out, nil
}

func (h *editorHost) Revoke(context.Context, string, time.Time) error { return nil }

func (h *editorHost) DialPort(_ context.Context, id string, _ int) (net.Conn, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.running[id].Running {
		return nil, errors.New("sem conexão")
	}
	here, there := net.Pipe()
	go func() {
		defer there.Close()
		if _, err := http.ReadRequest(bufio.NewReader(there)); err == nil {
			_, _ = io.WriteString(there, "HTTP/1.1 200 OK\r\nContent-Length: 6\r\nConnection: close\r\n\r\neditor")
		}
	}()
	return here, nil
}

func fakeWebEditors(cfg cp.Config, svc *cp.Service, login func(ctx context.Context, userID, loginID string) error, log *slog.Logger) *webeditor.Service {
	host := &editorHost{running: map[string]provider.WebEditor{}}
	editors := webeditor.New(webeditor.Deps{
		Platform: svc, Runner: host, Relay: host, Keys: cfg.AgentKeys, Login: login, Changed: func() {}, Log: log, Now: time.Now, After: time.After,
	})
	svc.UseWebEditors(editors)
	return editors
}

func TestEditorNoNavegadorPelaAPI(t *testing.T) {
	ctx := context.Background()
	host := &editorHost{}
	proxy := preview.New(preview.Config{Domain: "preview.localhost", Keys: agenttoken.Keys{Current: testKey}, Platform: "http://plataforma"}, host, nil)
	h := newHarnessOn(t, Config{PublicURL: "/entrar", Preview: proxy}, cp.Config{AgentKeys: agenttoken.Keys{Current: testKey}, Preview: true, WebEditorImage: "editor:1"}, nil)
	c, other, admin := h.login(t, ana), h.login(t, bia), h.login(t, ops)
	sb := newSandbox(t, h, c)
	api := h.ts.URL + "/api/v1/"
	mine := api + "sandboxes/" + sb.ID + "/web-editor"

	if status, body := do(t, c, http.MethodPost, mine, "", csrf); status != http.StatusForbidden || !strings.Contains(body, "web_editor_not_allowed") {
		t.Fatalf("de fábrica, desligado: %d %s", status, body)
	}
	rule := func(on bool) {
		t.Helper()
		if err := h.store.SetOrganization(ctx, cp.Organization{Name: "Acme", Policy: cp.TeamPolicy{Sandbox: cp.SandboxRules{WebEditor: &on}}}); err != nil {
			t.Fatal(err)
		}
	}
	rule(true)
	for name, who := range map[string]*http.Client{"outra pessoa": other, "quem administra": admin} {
		for _, method := range []string{http.MethodGet, http.MethodPost, http.MethodDelete} {
			if status, _ := do(t, who, method, mine, "", csrf); status != http.StatusNotFound {
				t.Errorf("%s, %s: %d", name, method, status)
			}
		}
	}
	if status, _ := do(t, c, http.MethodPost, mine, "", nil); status != http.StatusForbidden {
		t.Errorf("outro site abre um editor: %d", status)
	}
	if status, body := do(t, c, http.MethodPost, mine, "", csrf); status != http.StatusAccepted || !strings.Contains(body, `"status":"starting"`) {
		t.Fatalf("abrir: %d %s", status, body)
	}
	state := func(want webeditor.Status) webeditor.Editor {
		t.Helper()
		for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(5 * time.Millisecond) {
			var out webeditor.State
			status, body := do(t, c, http.MethodGet, mine, "", nil)
			if err := json.Unmarshal([]byte(body), &out); status != http.StatusOK || err != nil || time.Now().After(deadline) {
				t.Fatalf("estado: %d %s", status, body)
			}
			if out.Editor != nil && out.Editor.Status == want {
				return *out.Editor
			}
		}
	}
	e := state(webeditor.Ready)

	page := func(who *http.Client, id string) (*http.Response, string) {
		t.Helper()
		resp, err := noRedirect(who).Get(api + "web-editors/" + id + "/open")
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		return resp, string(body)
	}
	resp, _ := page(c, e.ID)
	link := resp.Header.Get("Location")
	if resp.StatusCode != http.StatusSeeOther || !strings.HasPrefix(link, "http://"+e.ID+"-13337.preview.localhost"+preview.LoginPath) {
		t.Fatalf("a dona: %d %s", resp.StatusCode, link)
	}
	for i, want := range []int{http.StatusSeeOther, http.StatusUnauthorized} {
		w := httptest.NewRecorder()
		proxy.ServeHTTP(w, httptest.NewRequest(http.MethodGet, link, nil))
		if w.Code != want {
			t.Errorf("o link serve uma vez; na %dª: %d", i+1, w.Code)
		}
	}
	if resp, _ := page(http.DefaultClient, e.ID); resp.Header.Get("Location") != "/entrar" {
		t.Errorf("sem login: %d %v", resp.StatusCode, resp.Header)
	}
	for name, who := range map[string]*http.Client{"outra pessoa": other, "quem administra": admin} {
		if resp, _ := page(who, e.ID); resp.StatusCode != http.StatusNotFound {
			t.Errorf("%s: %d", name, resp.StatusCode)
		}
	}
	if status, body := do(t, admin, http.MethodGet, api+"policy/web-editor", "", nil); status != http.StatusOK || strings.TrimSpace(body) != `{"editors":1}` {
		t.Errorf("quantos estão abertos: %d %s", status, body)
	}

	// Desligada, o endereço diz de quem é a regra.
	rule(false)
	if resp, body := page(c, e.ID); resp.StatusCode != http.StatusForbidden || !strings.Contains(body, "a organização não deixa abrir o editor no navegador") {
		t.Errorf("desligada: %d %s", resp.StatusCode, body)
	}
	rule(true)
	if status, body := do(t, c, http.MethodDelete, mine, "", csrf); status != http.StatusNoContent {
		t.Fatalf("encerrar: %d %s", status, body)
	}
	if ended := state(webeditor.Ended); ended.Reason != "você o encerrou" {
		t.Errorf("%+v", ended)
	}
	if resp, body := page(c, e.ID); resp.StatusCode != http.StatusGone || !strings.Contains(body, "você o encerrou") {
		t.Errorf("encerrado: %d %s", resp.StatusCode, body)
	}
	if _, err := h.svc.Suspend(ctx, cp.User{ID: sb.OwnerID, Role: cp.RoleDev}, sb.ID); err != nil {
		t.Fatal(err)
	}
	h.svc.Wait()
	if status, _ := do(t, c, http.MethodPost, mine, "", csrf); status != http.StatusConflict {
		t.Errorf("suspensa: %d", status)
	}
}

func TestInstalacaoSemEditorNoNavegadorPelaAPI(t *testing.T) {
	h := newHarness(t)
	c := h.login(t, ana)
	sb := newSandbox(t, h, c)
	if err := h.store.SetOrganization(context.Background(), cp.Organization{Name: "Acme", Policy: cp.TeamPolicy{Sandbox: cp.SandboxRules{WebEditor: new(true)}}}); err != nil {
		t.Fatal(err)
	}
	mine := h.ts.URL + "/api/v1/sandboxes/" + sb.ID + "/web-editor"
	if status, body := do(t, c, http.MethodPost, mine, "", csrf); status != http.StatusConflict || !strings.Contains(body, "web_editor_unavailable") {
		t.Errorf("abrir: %d %s", status, body)
	}
	if _, body := do(t, c, http.MethodGet, mine, "", nil); !strings.Contains(body, `"missing":"domain"`) {
		t.Errorf("a tela precisa dizer o que falta: %s", body)
	}
}
