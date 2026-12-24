package api

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"remote-agents/internal/agenttoken"
	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/auth"
	"remote-agents/internal/controlplane/chat"
	"remote-agents/internal/controlplane/memstore"
	"remote-agents/internal/controlplane/secrets"
	"remote-agents/internal/controlplane/slack"
)

func TestChatPelaAPI(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	store := memstore.New()
	vault := secrets.NewStore(secrets.NewMemory())
	services := testServices(cp.Config{AgentKeys: agenttoken.Keys{Current: testKey}}, store, nil, nil)
	said := make(chan string, 10)
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/auth.test" {
			_, _ = io.WriteString(w, `{"ok":true,"team":"Acme","user":"robo","team_id":"T1","user_id":"UB","bot_id":"B1"}`)
			return
		}
		body, _ := io.ReadAll(r.Body)
		said <- string(body)
		_, _ = io.WriteString(w, `{"ok":true,"ts":"9.9"}`)
	}))
	t.Cleanup(fake.Close)
	live := liveStore{store: store}
	talks := chat.New(chat.Deps{
		Store: store, Vault: vault, Platform: services.Sandboxes, Live: live, HookURL: "https://hooks.example.com", PublicURL: "https://agentes.example.com", Log: log, Now: time.Now,
		Providers: []chat.Provider{slack.New(fake.URL, chat.NewClient(nil))},
	})
	authn := auth.NewDev("/api/auth/callback")
	srv := New(Config{PublicURL: "/"}, services, authn, &fakeRelay{}, log, &ChatRoutes{Chat: talks})
	ts := httptest.NewServer(handler(t, srv))
	t.Cleanup(ts.Close)
	h := harness{ts: ts, svc: services.Sandboxes, store: store, authn: authn}
	admin, person := h.login(t, ops), h.login(t, ana)
	call := func(c *http.Client, want int, method, path, body string) string {
		t.Helper()
		status, out := do(t, c, method, ts.URL+"/api/v1/chat"+path, body, csrf)
		if status != want {
			t.Fatalf("%s %s: %d %s", method, path, status, out)
		}
		return out
	}
	hook := func(body, secret string) (int, string) {
		t.Helper()
		stamp := strconv.FormatInt(time.Now().Unix(), 10)
		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write([]byte("v0:" + stamp + ":" + body))
		status, out := do(t, http.DefaultClient, http.MethodPost, ts.URL+"/api/hooks/chat/slack", body, map[string]string{"X-Slack-Request-Timestamp": stamp, "X-Slack-Signature": "v0=" + hex.EncodeToString(mac.Sum(nil))})
		talks.Wait()
		return status, out
	}

	if status, _ := hook("{}", "s"); status != http.StatusNotFound {
		t.Errorf("de fábrica, desligado: %d", status)
	}
	const settings = `{"enabled":true,"secrets":{"signingSecret":"assina-abc","botToken":"xoxb-abc"}}`
	call(person, http.StatusForbidden, http.MethodPut, "/channels/slack", settings)
	call(person, http.StatusForbidden, http.MethodGet, "/channels", "")
	call(admin, http.StatusNoContent, http.MethodPut, "/channels/slack", settings)
	call(admin, http.StatusNoContent, http.MethodPost, "/channels/slack/test", "")
	call(admin, http.StatusNotFound, http.MethodPut, "/channels/teams", settings)
	if out := call(admin, http.StatusOK, http.MethodGet, "/channels", ""); !strings.Contains(out, "https://hooks.example.com/api/hooks/chat/slack") || strings.Contains(out, "abc") {
		t.Errorf("%s", out)
	}

	if status, out := hook(`{"type":"url_verification","challenge":"c1"}`, "assina-abc"); status != http.StatusOK || !strings.Contains(out, "c1") {
		t.Errorf("%d %s", status, out)
	}
	if status, _ := hook("{}", "outro"); status != http.StatusUnauthorized {
		t.Errorf("sem a assinatura: %d", status)
	}
	if status, _ := hook(strings.Repeat("a", maxChatBody+1), "assina-abc"); status != http.StatusRequestEntityTooLarge {
		t.Errorf("grande: %d", status)
	}
	if status, out := hook("{}", "assina-abc"); status != http.StatusOK || out != "" {
		t.Errorf("%d %q", status, out)
	}

	out := call(person, http.StatusOK, http.MethodPost, "/accounts/slack/code", "")
	_, rest, _ := strings.Cut(out, `"code":"`)
	code, _, _ := strings.Cut(rest, `"`)
	if status, _ := hook(`{"type":"event_callback","team_id":"T1","event_id":"Ev1","event":{"type":"message","channel_type":"im","channel":"D1","user":"U1","text":"`+code+`","ts":"1.2"}}`, "assina-abc"); status != http.StatusOK {
		t.Errorf("%d", status)
	}
	if got := <-said; !strings.Contains(got, "Conta ligada") {
		t.Errorf("%s", got)
	}
	if out := call(person, http.StatusOK, http.MethodGet, "/accounts", ""); !strings.Contains(out, `"linked":true`) || !strings.Contains(out, `"content":false`) {
		t.Errorf("%s", out)
	}
	call(person, http.StatusNoContent, http.MethodDelete, "/accounts/slack", "")
	call(person, http.StatusNotFound, http.MethodDelete, "/accounts/slack", "")
	call(person, http.StatusForbidden, http.MethodDelete, "/channels/slack", "")
	call(admin, http.StatusNoContent, http.MethodDelete, "/channels/slack", "")
}
