package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
)

func TestSoAPessoaRespondePeloLogin(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t)
	c, other := h.login(t, ana), h.login(t, bia)
	owner, err := h.store.UpsertUser(ctx, cp.User{Subject: ana.Subject, Email: ana.Email, Name: ana.Name, Role: ana.Role})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	if err := h.store.PutAgentLogin(ctx, owner.ID, cp.AgentLogin{Agent: "claude", AgentLoginData: cp.AgentLoginData{
		Accounts: []string{"org-a"}, Found: true, Current: "org-b", SeenAt: now, Asked: &cp.AskedLogin{From: "org-a", To: "org-b", At: now},
	}}); err != nil {
		t.Fatal(err)
	}
	base := h.ts.URL + "/api/v1/agent-logins"
	state := func(c *http.Client) string {
		t.Helper()
		status, body := do(t, c, http.MethodGet, base, "", nil)
		var list cp.AgentLoginList
		if err := json.Unmarshal([]byte(body), &list); status != http.StatusOK || err != nil {
			t.Fatalf("%d %s", status, body)
		}
		return string(list.Items[0].State) + " " + list.Items[0].Account
	}
	if got := state(c); got != "asked org-b" {
		t.Errorf("a dona: %s", got)
	}
	if got := state(other); got != "none " {
		t.Errorf("outra pessoa só vê os dela: %s", got)
	}
	confirm := base + "/claude/confirm"
	for what, call := range map[string]struct {
		client  *http.Client
		url     string
		body    string
		headers map[string]string
		want    int
	}{
		"sem entrar":         {&http.Client{}, confirm, `{"account":"org-b"}`, csrf, http.StatusUnauthorized},
		"de outro site":      {c, confirm, `{"account":"org-b"}`, nil, http.StatusForbidden},
		"outra pessoa":       {other, confirm, `{"account":"org-b"}`, csrf, http.StatusConflict},
		"sem dizer a conta":  {c, confirm, `{}`, csrf, http.StatusUnprocessableEntity},
		"corpo inválido":     {c, confirm, `{`, csrf, http.StatusBadRequest},
		"conta que mudou":    {c, confirm, `{"account":"org-c"}`, csrf, http.StatusConflict},
		"apagar a que não é": {c, base + "/claude/erase", `{"account":"org-a"}`, csrf, http.StatusConflict},
		"agente que não há":  {c, base + "/inventado/erase", `{"account":""}`, csrf, http.StatusNotFound},
	} {
		if status, body := do(t, call.client, http.MethodPost, call.url, call.body, call.headers); status != call.want {
			t.Errorf("%s: %d %s, esperado %d", what, status, body, call.want)
		}
	}
	if err := h.store.SetAPITokenPolicy(ctx, cp.APITokenPolicy{Enabled: true, MaxDays: 90}); err != nil {
		t.Fatal(err)
	}
	_, body := do(t, c, http.MethodPost, h.ts.URL+"/api/v1/tokens", `{"name":"CI","scopes":["sandboxes:write"],"expiresInDays":1}`, csrf)
	var token struct{ Secret string }
	if err := json.Unmarshal([]byte(body), &token); err != nil || token.Secret == "" {
		t.Fatalf("token de API: %s", body)
	}
	if status, body := do(t, &http.Client{}, http.MethodPost, confirm, `{"account":"org-b"}`, map[string]string{"Authorization": "Bearer " + token.Secret}); status != http.StatusForbidden || !strings.Contains(body, "token_not_allowed") {
		t.Errorf("um agente com um token de API não responde: %d %s", status, body)
	}
	if got := state(c); got != "asked org-b" {
		t.Fatalf("nada disso responde: %s", got)
	}
	if status, body := do(t, c, http.MethodPost, confirm, `{"account":"org-b"}`, csrf); status != http.StatusNoContent || state(c) != "known org-b" {
		t.Errorf("a dona responde: %d %s", status, body)
	}
	if status, body := do(t, c, http.MethodPost, base+"/claude/erase", `{"account":"org-b"}`, csrf); status != http.StatusNoContent || state(c) != "none " {
		t.Errorf("e apaga: %d %s", status, body)
	}
}
