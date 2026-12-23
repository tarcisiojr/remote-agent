package api

import (
	"context"
	"net/http"
	"strings"
	"testing"

	cp "remote-agents/internal/controlplane"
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
		{http.MethodGet, "", http.StatusOK, `"custom":false,"enabled":false,"default":false,"mcpServers":true},{"id":"opencode"`},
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

func TestInstalacaoDoAgenteSoParaOAdministrador(t *testing.T) {
	h := newFullHarness(t)
	installed := cp.Agent{
		ID: "acme", Name: "Acme", Args: []string{"acme"}, Command: "acme", Prompt: cp.PromptNone, Custom: true, Hosts: []string{}, Env: []string{},
		Install: "RUN npm i -g @acme/cli", Image: "10.0.0.1:5000/remote-agents/agent-acme:1", Build: cp.AgentReady, BuildLog: "ok",
	}
	if err := h.store.SaveCustomAgent(context.Background(), installed); err != nil {
		t.Fatal(err)
	}
	url := h.ts.URL + "/api/v1/agents"
	_, dev := do(t, h.login(t, ana), http.MethodGet, url, "", nil)
	_, admin := do(t, h.login(t, ops), http.MethodGet, url, "", nil)
	if strings.Contains(dev+admin, "10.0.0.1") || strings.Contains(dev, "npm") || !strings.Contains(dev, `"build":"ready"`) {
		t.Fatalf("o endereço da imagem não sai; quem não administra vê só se está pronto: %s", dev)
	}
	if !strings.Contains(admin, `"install":"RUN npm i -g @acme/cli"`) || !strings.Contains(admin, `"buildLog":"ok"`) {
		t.Fatalf("o administrador vê os passos e o log: %s", admin)
	}
}
