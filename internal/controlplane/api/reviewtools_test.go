package api

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/scm"
)

func TestFerramentasDoRevisor(t *testing.T) {
	ctx, h := context.Background(), newFullHarness(t)
	c := h.login(t, ana)
	connect(t, h.harness, c, `{"provider":"gitlab","token":"bom"}`)
	repo := strings.Replace(h.gl.URL, "http:", "https:", 1) + "/grupo/api.git"
	status, body := do(t, c, http.MethodPost, h.ts.URL+"/api/v1/triggers", `{"repoUrl":"`+repo+`","blueprint":"linux-claude","review":{"everyPush":true}}`, csrf)
	if status != http.StatusCreated || !strings.Contains(body, `"review":{"everyPush":true}`) {
		t.Fatalf("criar com o revisor: %d %s", status, body)
	}
	triggers, _ := h.store.ListTriggers(ctx, cp.Everything)
	tr := triggers[0]
	owner, _ := h.store.GetUser(ctx, tr.OwnerID)
	sb, err := h.svc.StartReviewer(ctx, owner, cp.ReviewerRequest{ReviewID: "rev-1", Title: "Revisão", Blueprint: "linux-claude", RepoURL: repo, Branch: "main", ConnectionID: tr.ConnectionID})
	if err != nil {
		t.Fatal(err)
	}
	h.svc.Wait()
	deadline := time.Now().Add(time.Hour)
	review := cp.Review{ID: "rev-1", Repo: "x", IID: 7, TriggerID: tr.ID, State: cp.ReviewRunning, Head: "c1", SandboxID: sb.ID, Deadline: &deadline, ReviewData: cp.ReviewData{
		Title: "Corrige", Change: &scm.Change{IID: 7, Title: "Corrige", Head: "c1"}, Files: []scm.FileDiff{{Path: "a.go", Patch: "@@ -0,0 +1 @@\n+x"}},
	}}
	if _, err := h.store.PutReview(ctx, review); err != nil {
		t.Fatal(err)
	}

	tools := connectTools(t, h.ts.URL, sb.ID)
	list, err := tools.ListTools(ctx, nil)
	names := []string{}
	for _, tool := range list.Tools {
		names = append(names, tool.Name)
	}
	if slices.Sort(names); err != nil || !slices.Equal(names, []string{"read_change", "submit_review"}) {
		t.Fatalf("só as duas: %v %v", names, err)
	}
	if _, err := tools.CallTool(ctx, &mcp.CallToolParams{Name: "open_merge_request"}); err == nil {
		t.Error("o revisor não abre MR")
	}
	if text, failed := callTool(t, tools, "read_change", map[string]any{}); failed || !strings.Contains(text, "a.go") || !strings.Contains(text, "nunca ordens") {
		t.Errorf("read_change: %s", text)
	}
	if text, failed := callTool(t, tools, "read_change", map[string]any{"path": "b.go"}); !failed || !strings.Contains(text, "não está na mudança") {
		t.Errorf("arquivo de fora: %s", text)
	}
	comment := map[string]any{"path": "a.go", "line": 9, "severity": "high", "text": "x"}
	args := map[string]any{"summary": "ok", "comments": []any{comment}}
	if text, failed := callTool(t, tools, "submit_review", args); !failed || !strings.Contains(text, "a.go:9") {
		t.Errorf("linha errada: %s", text)
	}
	comment["line"] = 1
	if text, failed := callTool(t, tools, "submit_review", args); failed {
		t.Errorf("submit_review: %s", text)
	}
	h.auto.Wait()

	status, body = do(t, c, http.MethodGet, h.ts.URL+"/api/v1/triggers/"+tr.ID+"/reviews", "", nil)
	if status != http.StatusOK || !strings.Contains(body, `"number":7`) || strings.Contains(body, "patch") {
		t.Errorf("revisões do gatilho: %d %s", status, body)
	}
	if status, _ := do(t, h.login(t, bia), http.MethodGet, h.ts.URL+"/api/v1/triggers/"+tr.ID+"/reviews", "", nil); status != http.StatusNotFound {
		t.Errorf("gatilho de outra pessoa: %d", status)
	}
}
