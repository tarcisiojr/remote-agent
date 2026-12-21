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
		{http.MethodGet, "", http.StatusOK, `"custom":false,"enabled":false,"default":false},{"id":"opencode"`},
		{http.MethodPut, `{"enabled":["aider"],"default":"aider"}`, http.StatusUnprocessableEntity, "não conhece"},
		{http.MethodPut, "{", http.StatusBadRequest, ""},
		{http.MethodDelete, "", http.StatusNoContent, ""},
		{http.MethodGet, "", http.StatusOK, `"hosts":[".anthropic.com",".claude.ai",".claude.com"],"env":[],"custom":false,"enabled":true,"default":true`},
	} {
		if status, got := do(t, c, s.method, url, s.body, csrf); status != s.status || !strings.Contains(got, s.want) {
			t.Errorf("%s %s: %d %s", s.method, s.body, status, got)
		}
	}
}

func TestAdministradorCadastraAgentes(t *testing.T) {
	h := newFullHarness(t)
	base := h.ts.URL + "/api/v1/agents/custom"
	body := `{"id":"acme","name":"Acme","args":["acme","launch","claude"],"base":"claude","prompt":"none","hosts":["llm.acme.com"],"env":["ACME_TOKEN"]}`
	if status, _ := do(t, h.login(t, ana), http.MethodPost, base, body, csrf); status != http.StatusForbidden {
		t.Fatalf("dev: %d", status)
	}
	c := h.login(t, ops)
	for _, s := range []struct {
		method, url, body string
		status            int
		want              string
	}{
		{http.MethodPost, base, body, http.StatusCreated, `"command":"acme launch claude"`},
		{http.MethodPost, base, body, http.StatusConflict, ""},
		{http.MethodPost, base, "{", http.StatusBadRequest, ""},
		{http.MethodPut, base + "/acme", strings.Replace(body, `"Acme"`, `"Acme 2"`, 1), http.StatusOK, `"name":"Acme 2"`},
		{http.MethodPut, base + "/acme", "{", http.StatusBadRequest, ""},
		{http.MethodPut, base + "/nada", body, http.StatusNotFound, ""},
		{http.MethodGet, h.ts.URL + "/api/v1/agents", "", http.StatusOK, `"id":"acme"`},
		{http.MethodDelete, base + "/acme", "", http.StatusNoContent, ""},
		{http.MethodDelete, base + "/acme", "", http.StatusNotFound, ""},
	} {
		if status, got := do(t, c, s.method, s.url, s.body, csrf); status != s.status || !strings.Contains(got, s.want) {
			t.Errorf("%s %s: %d %s", s.method, s.url, status, got)
		}
	}
}
