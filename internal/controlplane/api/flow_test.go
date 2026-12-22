package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	cp "remote-agents/internal/controlplane"
)

// A regra está em automation; aqui, o formato e os erros.
func TestRotasDoFluxo(t *testing.T) {
	h := newFaultyHarness(t)
	c := h.login(t, ops)
	repo := strings.Replace(h.gl.URL, "http:", "https:", 1) + "/g/p"
	connect(t, h.harness, c, `{"provider":"gitlab","token":"bom"}`)
	status, body := do(t, c, http.MethodPost, h.ts.URL+"/api/v1/triggers", `{"repoUrl":"`+repo+`","blueprint":"linux-claude"}`, csrf)
	if status != http.StatusCreated || !strings.Contains(body, `"flow":null`) {
		t.Fatalf("%d %s", status, body)
	}
	var trigger cp.Trigger
	_ = json.Unmarshal([]byte(body), &trigger)
	base := h.ts.URL + "/api/v1/triggers/" + trigger.ID
	for _, rc := range []struct {
		method, path, body string
		status             int
		want               string
	}{
		{"GET", "/boards", "", 200, `"queue":"label:Fila"`},
		{"GET", "/boards?_sort=cor", "", 400, "_sort"},
		{"POST", "/flow/check", `{`, 400, ""},
		{"POST", "/flow/check", `{"boardId":"5","stages":{}}`, 200, "coluna da fila"},
		{"PUT", "/flow", `{`, 400, ""},
		{"PUT", "/flow", `{"boardId":"5","stages":{}}`, 422, "coluna da fila"},
		{"PUT", "/flow", `{"boardId":"5","stages":{"queue":"label:Fila"}}`, 200, `"boardName":"Sprint"`},
		{"DELETE", "/flow", "", 200, `"flow":null`},
	} {
		status, body := do(t, c, rc.method, base+rc.path, rc.body, csrf)
		if status != rc.status || !strings.Contains(body, rc.want) {
			t.Errorf("%s %s %s: %d %s", rc.method, rc.path, rc.body, status, body)
		}
	}
	for _, rc := range [][3]string{{"ListConnections", "GET", "/boards"}, {"Organization", "POST", "/flow/check"}, {"SetTriggerFlow", "DELETE", "/flow"}} {
		h.db.Fail(rc[0])
		if status, body := do(t, c, rc[1], base+rc[2], `{"boardId":"5"}`, csrf); status != http.StatusInternalServerError || strings.Contains(body, "simulada") {
			t.Errorf("%v: %d %s", rc, status, body)
		}
	}
	h.db.Fail("FlowTriggers")
	if status, _ := do(t, c, "GET", h.ts.URL+"/api/v1/tasks", "", nil); status != http.StatusInternalServerError {
		t.Errorf("tarefas com o banco fora: %d", status)
	}
}
