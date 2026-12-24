package github

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"remote-agents/internal/controlplane/scm"
)

func TestParseWebhook(t *testing.T) {
	const repo = `"repository":{"full_name":"dono/api"},"sender":{"login":"ana"}`
	for name, c := range map[string]struct {
		event, body string
		want        any
	}{
		"label": {"issues", `{"action":"labeled",` + repo + `,"label":{"name":"agent"},"issue":{"number":3,"title":"Bug","body":null,"html_url":"u","user":{"login":"visitante"}}}`,
			&scm.IssueEvent{Project: "dono/api", IID: 3, Title: "Bug", URL: "u", Labels: []string{"agent"}, Author: "ana", Opener: "visitante"}},
		"issue aberta": {"issues", `{"action":"opened",` + repo + `,"issue":{"number":3}}`, &scm.IssueEvent{Project: "dono/api", IID: 3, Opened: true, Author: "ana"}},
		"ping":         {"ping", `{"zen":"x"}`, nil},
		"comentário em issue": {"issue_comment", `{"action":"created",` + repo + `,"issue":{"number":3,"title":"T","body":"D","html_url":"u"}}`,
			&scm.NoteEvent{Project: "dono/api", IssueIID: 3, Title: "T", Description: "D", URL: "u"}},
		"comentário editado": {"issue_comment", `{"action":"edited",` + repo + `,"issue":{"number":3,"pull_request":{}}}`, nil},
		"comentário em PR": {"issue_comment", `{"action":"created",` + repo + `,"issue":{"number":9,"pull_request":{}},"comment":{"body":"/agent x","user":{"login":"ana"},"created_at":"2026-12-23T12:00:05Z"}}`,
			&scm.NoteEvent{Project: "dono/api", MRIID: 9, Author: "ana", Body: "/agent x", At: time.Date(2026, 12, 23, 12, 0, 5, 0, time.UTC)}},
		"revisão": {"pull_request_review_comment", `{"action":"created",` + repo + `,"pull_request":{"number":9,"head":{"ref":"agent/issue-3","repo":{"full_name":"dono/api"}}},
			"comment":{"body":"/agent x","path":"a.go","line":4,"user":{"login":"ana"}}}`,
			&scm.NoteEvent{Project: "dono/api", MRIID: 9, Branch: "agent/issue-3", Author: "ana", Body: "/agent x", Location: "a.go:4"}},
		"revisão de fork": {"pull_request_review_comment", `{"action":"created",` + repo + `,"pull_request":{"number":9,"head":{"ref":"agent/issue-3","repo":{"full_name":"intruso/api"}}},
			"comment":{"body":"/agent x","path":"a.go","user":{"login":"ana"}}}`,
			&scm.NoteEvent{Project: "dono/api", MRIID: 9, Fork: true, Author: "ana", Body: "/agent x", Location: "a.go"}},
		"PR aberto": {"pull_request", `{"action":"opened",` + repo + `,"pull_request":{"number":9,"draft":true,"head":{"sha":"h","ref":"x","repo":{"full_name":"dono/api"}}}}`,
			&scm.ChangeEvent{Project: "dono/api", IID: 9, Kind: scm.ChangeOpened, Head: "h", Draft: true}},
		"PR pronto": {"pull_request", `{"action":"ready_for_review",` + repo + `,"pull_request":{"number":9,"head":{"sha":"h","ref":"x","repo":{"full_name":"dono/api"}}}}`,
			&scm.ChangeEvent{Project: "dono/api", IID: 9, Kind: scm.ChangeReady, Head: "h"}},
		"push num PR de fork": {"pull_request", `{"action":"synchronize",` + repo + `,"pull_request":{"number":9,"head":{"sha":"h","ref":"x","repo":null}}}`,
			&scm.ChangeEvent{Project: "dono/api", IID: 9, Kind: scm.ChangePushed, Head: "h", Fork: true}},
		"PR com label": {"pull_request", `{"action":"labeled",` + repo + `,"pull_request":{"number":9}}`, nil},
	} {
		got, err := parseHook(http.Header{"X-Github-Event": {c.event}}, []byte(c.body))
		if err != nil || (c.want == nil) != (got == nil) || c.want != nil && !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %+v %v", name, got, err)
		}
	}
	if _, err := parseHook(http.Header{"X-Github-Event": {"issues"}}, []byte("payload=%7B")); err == nil {
		t.Error("corpo que não é JSON deveria falhar")
	}
}

func TestBranchEComentarioDoPR(t *testing.T) {
	var comment map[string]string
	var calls []string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /api/v3/repos/dono/api/pulls/1":
			_, _ = w.Write([]byte(`{"head":{"ref":"agent/issue-3","repo":{"full_name":"Dono/API"}}}`))
		case "GET /api/v3/repos/dono/api/pulls/2": // o fork foi apagado
			_, _ = w.Write([]byte(`{"head":{"ref":"agent/issue-3","repo":null}}`))
		case "GET /api/v3/repos/dono/api/pulls":
			if q := r.URL.Query(); q.Get("head") != "dono:agent/issue-3" || q.Get("state") != "open" {
				t.Errorf("a busca: %s", r.URL.RawQuery)
			}
			_, _ = w.Write([]byte(`[{"number":7,"state":"open","html_url":"https://x/7","head":{"ref":"agent/issue-3","repo":{"full_name":"dono/api"}}},{"number":8,"state":"open","head":{"ref":"agent/issue-3","repo":null}}]`))
		case "POST /api/v3/repos/dono/api/issues/1/comments":
			_ = json.NewDecoder(r.Body).Decode(&comment)
			w.WriteHeader(http.StatusCreated)
		case "POST /api/v3/repos/dono/api/issues/4/labels", "PATCH /api/v3/repos/dono/api/issues/4", "DELETE /api/v3/repos/dono/api/issues/4/labels/em curso":
			calls = append(calls, r.Method)
		case "DELETE /api/v3/repos/dono/api/issues/4/labels/ausente":
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"message":"Label does not exist"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer ts.Close()
	c, ctx := NewWithHTTP(ts.Client()), context.Background()
	for number, want := range map[int]string{1: "agent/issue-3", 2: ""} {
		if got, err := c.MergeRequestBranch(ctx, ts.URL, "bom", "dono/api", number); err != nil || got != want {
			t.Errorf("PR %d: %q %v", number, got, err)
		}
	}
	open, err := c.OpenChanges(ctx, ts.URL, "bom", "dono/api", "agent/issue-3")
	if err != nil || len(open) != 2 || open[0].IID != 7 || open[0].URL != "https://x/7" || !open[0].Open || open[0].Fork || !open[1].Fork {
		t.Errorf("os PRs do branch: %+v %v", open, err)
	}
	for _, project := range []string{"dono", "dono/outro"} {
		if _, err := c.OpenChanges(ctx, ts.URL, "bom", project, "x"); err == nil {
			t.Errorf("%s: buscou", project)
		}
	}
	if err := c.CommentIssue(ctx, ts.URL, "bom", "dono/api", 1, "olá"); err != nil || comment["body"] != "olá" {
		t.Errorf("comentário: %v %v", comment, err)
	}
	change := scm.IssueChange{State: scm.IssueClosed, AddLabels: []string{"feito"}, RemoveLabels: []string{"em curso", "ausente"}}
	if err := c.UpdateIssue(ctx, ts.URL, "bom", "dono/api", 4, change); err != nil || strings.Join(calls, " ") != "POST DELETE PATCH" {
		t.Errorf("issue: %v %v", calls, err)
	}
	if err := c.LabelMergeRequest(ctx, ts.URL, "bom", "dono/api", 4, "agente"); err != nil || strings.Join(calls, " ") != "POST DELETE PATCH POST" {
		t.Errorf("label do PR: %v %v", calls, err)
	}
	if c.LabelMergeRequest(ctx, ts.URL, "bom", "dono/api", 5, "agente") == nil {
		t.Error("label recusada")
	}
	for _, bad := range []scm.IssueChange{{AddLabels: []string{"x"}}, {RemoveLabels: []string{"x"}}, {State: scm.IssueOpen}} {
		if c.UpdateIssue(ctx, ts.URL, "bom", "dono/api", 5, bad) == nil {
			t.Errorf("%+v deveria falhar", bad)
		}
	}
	if c.UpdateIssue(ctx, ts.URL, "bom", "dono", 5, scm.IssueChange{}) == nil {
		t.Error("projeto inválido")
	}
	for _, project := range []string{"dono", "dono/outro"} {
		_, err := c.MergeRequestBranch(ctx, ts.URL, "bom", project, 1)
		if err == nil || c.CommentMergeRequest(ctx, ts.URL, "bom", project, 1, "x") == nil || strings.Contains(err.Error(), "bom") {
			t.Errorf("%s: %v", project, err)
		}
	}
}
