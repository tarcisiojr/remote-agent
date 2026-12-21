package api

import (
	"net/http"
	"strings"
	"testing"
)

func TestAgentesHomologadosSaoDoAdministrador(t *testing.T) {
	h := newFullHarness(t)
	url := h.ts.URL + "/api/v1/agents"
	dev := h.login(t, ana)
	if status, got := do(t, dev, http.MethodGet, url, "", csrf); status != http.StatusOK || !strings.Contains(got, `"id":"opencode"`) {
		t.Fatalf("todos veem, para escolher na sessão: %d %s", status, got)
	}
	if status, _ := do(t, dev, http.MethodPut, url, `{"enabled":["claude"],"default":"claude"}`, csrf); status != http.StatusForbidden {
		t.Fatalf("dev não muda: %d", status)
	}
	c := h.login(t, ops)
	for _, s := range []struct {
		method, body string
		status       int
		want         string
	}{
		{http.MethodPut, `{"enabled":["opencode"],"default":"opencode"}`, http.StatusNoContent, ""},
		{http.MethodGet, "", http.StatusOK, `"id":"claude","name":"Claude Code","command":"claude","hosts":[".anthropic.com",".claude.ai",".claude.com"],"enabled":false`},
		{http.MethodPut, `{"enabled":["aider"],"default":"aider"}`, http.StatusUnprocessableEntity, "não conhece"},
		{http.MethodPut, "{", http.StatusBadRequest, ""},
		{http.MethodDelete, "", http.StatusNoContent, ""},
		{http.MethodGet, "", http.StatusOK, `"id":"claude","name":"Claude Code","command":"claude","hosts":[".anthropic.com",".claude.ai",".claude.com"],"enabled":true,"default":true`},
	} {
		if status, got := do(t, c, s.method, url, s.body, csrf); status != s.status || !strings.Contains(got, s.want) {
			t.Errorf("%s %s: %d %s", s.method, s.body, status, got)
		}
	}
}
