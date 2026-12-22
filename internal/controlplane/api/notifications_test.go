package api

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"remote-agents/internal/agenttoken"
	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/auth"
	"remote-agents/internal/controlplane/memstore"
)

// chatVault guarda os webhooks e falha quando pedido.
type chatVault struct {
	hooks map[string]string
	err   error
}

func (v *chatVault) ChatWebhook(_ context.Context, userID string) (string, error) {
	return v.hooks[userID], v.err
}

func (v *chatVault) SetChatWebhook(_ context.Context, userID, webhook string) error {
	if v.err == nil {
		v.hooks[userID] = webhook
	}
	return v.err
}

func (v *chatVault) DeleteChatWebhook(_ context.Context, userID string) error {
	if v.err == nil {
		delete(v.hooks, userID)
	}
	return v.err
}

// chatSpace faz o papel do Google Chat.
type chatSpace struct {
	sent []string
	err  error
}

func (c *chatSpace) Send(_ context.Context, webhook, text string) error {
	c.sent = append(c.sent, webhook+"|"+text)
	return c.err
}

func notificationsHarness(t *testing.T) (harness, *chatVault, *chatSpace) {
	t.Helper()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	store := memstore.New()
	services := testServices(cp.Config{AgentKeys: agenttoken.Keys{Current: testKey}}, store, nil, nil)
	authn := auth.NewDev("/api/auth/callback")
	vault, space := &chatVault{hooks: map[string]string{}}, &chatSpace{}
	srv := New(Config{}, services, authn, &fakeRelay{}, log, &NotificationRoutes{Secrets: vault, Chat: space})
	ts := httptest.NewServer(handler(t, srv))
	t.Cleanup(ts.Close)
	return harness{ts: ts, svc: services.Sandboxes, store: store, authn: authn}, vault, space
}

func TestAvisosNoGoogleChatPelaAPI(t *testing.T) {
	h, vault, space := notificationsHarness(t)
	c := h.login(t, ana)
	base := h.ts.URL + "/api/v1/notifications"
	const hook = "https://chat.googleapis.com/v1/spaces/AAA/messages?key=k&token=t"
	if status, body := do(t, c, http.MethodGet, base, "", nil); status != http.StatusOK || body != `{"googleChat":false}`+"\n" {
		t.Fatalf("sem avisos: %d %s", status, body)
	}
	if status, _ := do(t, c, http.MethodPut, base+"/google-chat", `{"url":"https://evil.com/x"}`, csrf); status != http.StatusUnprocessableEntity || len(space.sent) != 0 {
		t.Fatalf("só um webhook do Google Chat: %d", status)
	}
	space.err = errors.New("o Google Chat recusou o aviso (404)")
	if status, body := do(t, c, http.MethodPut, base+"/google-chat", `{"url":" `+hook+` "}`, csrf); status != http.StatusUnprocessableEntity || !strings.Contains(body, "404") || len(vault.hooks) != 0 {
		t.Fatalf("o espaço que recusa não é guardado: %d %s", status, body)
	}
	space.err = nil
	if status, _ := do(t, c, http.MethodPut, base+"/google-chat", `{"url":"`+hook+`"}`, csrf); status != http.StatusNoContent {
		t.Fatalf("ligar: %d", status)
	}
	if len(space.sent) != 2 || !strings.HasPrefix(space.sent[1], hook+"|Os avisos da Remote Agents chegam neste espaço") {
		t.Fatalf("a mensagem de boas-vindas confirma o espaço: %v", space.sent)
	}
	status, body := do(t, c, http.MethodGet, base, "", nil)
	if status != http.StatusOK || body != `{"googleChat":true}`+"\n" || strings.Contains(body, "token") {
		t.Fatalf("ligado, sem devolver o webhook: %d %s", status, body)
	}
	if status, _ := do(t, c, http.MethodDelete, base+"/google-chat", "", csrf); status != http.StatusNoContent || len(vault.hooks) != 0 {
		t.Fatalf("desligar: %d", status)
	}
	audit, _ := h.store.PageAudit(context.Background(), cp.PageQuery{Limit: 5})
	if len(audit) != 3 || audit[0].Action != "notifications.google_chat" || audit[0].Detail != "desligado" {
		t.Fatalf("auditoria: %+v", audit)
	}

	vault.err = errors.New("cofre fora")
	for _, r := range []struct{ method, url, body string }{
		{http.MethodGet, base, ""},
		{http.MethodPut, base + "/google-chat", `{"url":"` + hook + `"}`},
		{http.MethodDelete, base + "/google-chat", ""},
	} {
		if status, _ := do(t, c, r.method, r.url, r.body, csrf); status != http.StatusBadGateway {
			t.Errorf("%s %s com o cofre fora: %d", r.method, r.url, status)
		}
	}
	if status, _ := do(t, c, http.MethodPut, base+"/google-chat", `{`, csrf); status != http.StatusBadRequest {
		t.Fatalf("corpo inválido: %d", status)
	}
}
