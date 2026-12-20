package gitlab

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"remote-agents/internal/controlplane/scm"
)

func fakeGitLab(t *testing.T) (*httptest.Server, *map[string]any) {
	t.Helper()
	last := map[string]any{}
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("PRIVATE-TOKEN") != "bom" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch {
		case r.URL.Path == "/api/v4/user":
			_ = json.NewEncoder(w).Encode(map[string]string{"username": "ana"})
		case strings.HasSuffix(r.URL.RawPath, "/merge_requests") || strings.HasSuffix(r.URL.Path, "/merge_requests"):
			_ = json.NewDecoder(r.Body).Decode(&last)
			last["_path"] = r.URL.RawPath
			if last["source_branch"] == "conflito" {
				w.WriteHeader(http.StatusConflict)
				_, _ = w.Write([]byte(`{"message":["Another open merge request already exists"]}`))
				return
			}
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{"iid": 12, "web_url": "https://gitlab.com/g/p/-/merge_requests/12"})
		case strings.HasSuffix(r.URL.Path, "/notes"), r.Method == http.MethodPut && strings.HasSuffix(r.URL.Path, "/issues/4"):
			_ = json.NewDecoder(r.Body).Decode(&last)
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{}`))
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"404 Not Found"}`))
		}
	}))
	t.Cleanup(ts.Close)
	return ts, &last
}

func TestClienteGitLab(t *testing.T) {
	ts, last := fakeGitLab(t)
	c := NewWithHTTP(ts.Client())
	ctx := context.Background()

	user, err := c.CurrentUser(ctx, ts.URL, "bom")
	if err != nil || user != "ana" {
		t.Fatalf("CurrentUser = %q, %v", user, err)
	}
	if _, err := c.CurrentUser(ctx, ts.URL, "ruim"); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("token ruim: %v", err)
	}

	mr, err := c.CreateMergeRequest(ctx, ts.URL, "bom", "g/p", MergeRequest{SourceBranch: "agent/issue-1", TargetBranch: "main", Title: "Corrige login"})
	if err != nil || mr.IID != 12 || !strings.HasSuffix(mr.WebURL, "/12") {
		t.Fatalf("CreateMergeRequest = %+v, %v", mr, err)
	}
	if (*last)["title"] != "Draft: Corrige login" || (*last)["_path"] != "/api/v4/projects/g%2Fp/merge_requests" {
		t.Fatalf("pedido: %v", *last)
	}
	_, _ = c.CreateMergeRequest(ctx, ts.URL, "bom", "g/p", MergeRequest{SourceBranch: "x", TargetBranch: "main", Title: "Draft: já é"})
	if (*last)["title"] != "Draft: já é" {
		t.Fatalf("não deveria duplicar o prefixo: %v", (*last)["title"])
	}
	if _, err := c.CreateMergeRequest(ctx, ts.URL, "bom", "g/p", MergeRequest{SourceBranch: "conflito", TargetBranch: "main", Title: "x"}); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("erro do GitLab deveria trazer a mensagem: %v", err)
	}
	if err := c.CommentMergeRequest(ctx, ts.URL, "bom", "g/p", 12, "oi"); err != nil || (*last)["body"] != "oi" {
		t.Fatalf("CommentMergeRequest: %v %v", err, *last)
	}
	if err := c.CommentIssue(ctx, ts.URL, "bom", "g/p", 4, "na issue"); err != nil || (*last)["body"] != "na issue" {
		t.Fatalf("CommentIssue: %v %v", err, *last)
	}
	change := scm.IssueChange{State: scm.IssueClosed, AddLabels: []string{"a", "b"}, RemoveLabels: []string{"c"}}
	if err := c.UpdateIssue(ctx, ts.URL, "bom", "g/p", 4, change); err != nil || (*last)["state_event"] != "close" || (*last)["add_labels"] != "a,b" || (*last)["remove_labels"] != "c" {
		t.Fatalf("UpdateIssue: %v %v", err, *last)
	}
	if err := New().CommentMergeRequest(ctx, "http://127.0.0.1:1", "bom", "g/p", 1, "x"); err == nil {
		t.Fatal("GitLab fora do ar deveria falhar")
	}
	if err := c.do(ctx, ts.URL, "bom", http.MethodGet, "/nada", nil, nil); err == nil || !strings.Contains(err.Error(), "404") {
		t.Fatalf("404: %v", err)
	}
}

func TestProjectPath(t *testing.T) {
	ok := map[string]string{
		"https://gitlab.com/grupo/api.git":      "grupo/api",
		"https://gitlab.com/grupo/sub/projeto/": "grupo/sub/projeto",
		"https://GITLAB.com/grupo/api":          "grupo/api",
	}
	for in, want := range ok {
		if got, err := ProjectPath(in, "https://gitlab.com"); err != nil || got != want {
			t.Errorf("ProjectPath(%q) = %q, %v", in, got, err)
		}
	}
	for _, bad := range []string{"https://github.com/a/b", "https://gitlab.com/sozinho", "::", ""} {
		if _, err := ProjectPath(bad, "https://gitlab.com"); err == nil {
			t.Errorf("%q deveria falhar", bad)
		}
	}
}

func TestParseWebhook(t *testing.T) {
	issue := `{"object_kind":"issue","project":{"path_with_namespace":"g/p"},
		"object_attributes":{"iid":5,"title":"Bug","description":"desc","url":"u","action":"update"},
		"labels":[{"title":"agent"},{"title":"bug"}],
		"changes":{"labels":{"previous":[{"title":"bug"}],"current":[{"title":"bug"},{"title":"Agent"}]}}}`
	ev, err := ParseWebhook([]byte(issue))
	ie, ok := ev.(*IssueEvent)
	if err != nil || !ok || ie.IID != 5 || !ie.HasLabel("AGENT") || !ie.LabelJustAdded("agent") || ie.LabelJustAdded("bug") {
		t.Fatalf("issue: %+v %v", ev, err)
	}

	note := `{"object_kind":"note","project":{"path_with_namespace":"g/p"},"user":{"username":"ana"},
		"object_attributes":{"note":"/agent x","noteable_type":"MergeRequest","url":"u"},
		"merge_request":{"iid":9,"source_branch":"agent/issue-5"}}`
	ev, err = ParseWebhook([]byte(note))
	ne, ok := ev.(*NoteEvent)
	if err != nil || !ok || ne.MRIID != 9 || ne.Author != "ana" || ne.SourceBranch != "agent/issue-5" {
		t.Fatalf("note: %+v %v", ev, err)
	}

	ev, err = ParseWebhook([]byte(`{"object_kind":"note","issue":{"iid":5},"object_attributes":{"note":"/agent x","noteable_type":"Issue"}}`))
	if ne, ok := ev.(*NoteEvent); err != nil || !ok || ne.IssueIID != 5 || ne.MRIID != 0 {
		t.Fatalf("comentário na issue: %+v %v", ev, err)
	}
	for _, c := range []struct {
		action, source string
		want           *CloseEvent
	}{
		{"merge", "1", &CloseEvent{Project: "g/p", MRIID: 4, URL: "https://gl/4", Branch: "agent/issue-5", Merged: true, Author: "ana"}},
		{"close", "2", &CloseEvent{Project: "g/p", MRIID: 4, URL: "https://gl/4", Author: "ana"}}, // fork
		{"open", "1", nil},
	} {
		ev, err := ParseWebhook(fmt.Appendf(nil, `{"object_kind":"merge_request","project":{"path_with_namespace":"g/p"},"user":{"username":"ana"},
			"object_attributes":{"iid":4,"url":"https://gl/4","action":%q,"source_branch":"agent/issue-5","source_project_id":%s,"target_project_id":1}}`, c.action, c.source))
		got, _ := ev.(*CloseEvent)
		if err != nil || (got == nil) != (c.want == nil) || got != nil && *got != *c.want {
			t.Errorf("%s: %+v %v", c.action, ev, err)
		}
	}
	for author, want := range map[int]string{1: "ana", 2: ""} { // o GitLab só dá o nome de quem causou o evento
		ev, _ := ParseWebhook(fmt.Appendf(nil, `{"object_kind":"issue","user":{"id":1,"username":"ana"},"object_attributes":{"author_id":%d}}`, author))
		if ie, ok := ev.(*IssueEvent); !ok || ie.Opener != want {
			t.Errorf("autor %d: %+v", author, ev)
		}
	}
	for _, ignored := range []string{
		`{"object_kind":"note","object_attributes":{"noteable_type":"Commit"}}`,
		`{"object_kind":"push"}`,
	} {
		if ev, err := ParseWebhook([]byte(ignored)); ev != nil || err != nil {
			t.Errorf("%s deveria ser ignorado: %v %v", ignored, ev, err)
		}
	}
	if _, err := ParseWebhook([]byte("{")); err == nil {
		t.Fatal("JSON inválido deveria falhar")
	}
}

func TestBranchDoMR(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.EscapedPath() {
		case "/api/v4/projects/g%2Fp/merge_requests/1":
			_, _ = w.Write([]byte(`{"source_branch":"agent/issue-1","source_project_id":5,"target_project_id":5}`))
		case "/api/v4/projects/g%2Fp/merge_requests/2":
			_, _ = w.Write([]byte(`{"source_branch":"agent/issue-1","source_project_id":6,"target_project_id":5}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer ts.Close()
	c := NewWithHTTP(ts.Client())
	for iid, want := range map[int]string{1: "agent/issue-1", 2: ""} {
		if got, err := c.MergeRequestBranch(context.Background(), ts.URL, "bom", "g/p", iid); err != nil || got != want {
			t.Errorf("MR %d: %q %v", iid, got, err)
		}
	}
	if _, err := c.MergeRequestBranch(context.Background(), ts.URL, "bom", "g/p", 3); err == nil {
		t.Error("MR inexistente deveria falhar")
	}
}
