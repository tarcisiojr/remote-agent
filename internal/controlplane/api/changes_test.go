package api

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
)

type workspaceStub struct{}

func (workspaceStub) Workspace(_ context.Context, _, path string, out any) error {
	return json.Unmarshal([]byte(`{"path":"`+path+`","patch":"+x"}`), out)
}

func TestMudancasPelaAPI(t *testing.T) {
	h := newHarness(t)
	h.svc.UseWorkspace(workspaceStub{})
	c := h.login(t, ana)
	_, body := do(t, c, http.MethodPost, h.ts.URL+"/api/v1/sandboxes", `{"blueprint":"linux-claude"}`, csrf)
	var sb struct{ ID string }
	_ = json.Unmarshal([]byte(body), &sb)
	h.svc.Wait()
	status, body := do(t, c, http.MethodGet, h.ts.URL+"/api/v1/sandboxes/"+sb.ID+"/changes?path=a.go", "", nil)
	if status != http.StatusOK || body != `{"path":"a.go","patch":"+x"}` {
		t.Fatalf("mudanças: %d %s", status, body)
	}
	if status, _ := do(t, h.login(t, bia), http.MethodGet, h.ts.URL+"/api/v1/sandboxes/"+sb.ID+"/changes", "", nil); status != http.StatusNotFound {
		t.Fatalf("de outra pessoa: %d", status)
	}
}
