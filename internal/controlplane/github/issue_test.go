package github

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
)

func TestLerIssueComOsUltimosComentarios(t *testing.T) {
	total := 21
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v3/repos/dono/api/issues/5":
			fmt.Fprintf(w, `{"title":"Bug","body":"texto","state":"open","labels":[{"name":"agent"}],"user":{"login":"ana"},"html_url":"https://gh/5","comments":%d}`, total)
		case "/api/v3/repos/dono/api/issues/5/comments":
			if r.URL.Query().Get("per_page") != "20" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			page, _ := strconv.Atoi(r.URL.Query().Get("page"))
			var out []map[string]any
			for i := (page-1)*20 + 1; i <= min(page*20, total); i++ {
				out = append(out, map[string]any{"user": map[string]string{"login": "bia"}, "body": strconv.Itoa(i), "created_at": "2026-12-01T10:00:00Z"})
			}
			_ = json.NewEncoder(w).Encode(out)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer ts.Close()
	c := NewWithHTTP(ts.Client())
	issue, err := c.GetIssue(context.Background(), ts.URL, "t", "dono/api", 5)
	if err != nil || issue.Title != "Bug" || issue.Author != "ana" || issue.URL != "https://gh/5" || len(issue.Labels) != 1 {
		t.Fatalf("issue: %+v %v", issue, err)
	}
	if len(issue.Comments) != 20 || issue.Comments[0].Body != "2" || issue.Comments[19].Body != "21" || issue.Comments[0].Author != "bia" {
		t.Fatalf("comentários: %d %+v", len(issue.Comments), issue.Comments[0])
	}
	total = 0
	if issue, err := c.GetIssue(context.Background(), ts.URL, "t", "dono/api", 5); err != nil || len(issue.Comments) != 0 || issue.Comments == nil {
		t.Fatalf("sem comentários: %+v %v", issue.Comments, err)
	}
	if _, err := c.GetIssue(context.Background(), ts.URL, "t", "sem-barra", 5); err == nil {
		t.Error("repositório inválido")
	}
	if _, err := c.GetIssue(context.Background(), ts.URL, "t", "dono/api", 6); err == nil {
		t.Error("issue inexistente")
	}
	total = 3
	ts.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v3/repos/dono/api/issues/5" {
			_, _ = w.Write([]byte(`{"title":"Bug","comments":3}`))
			return
		}
		w.WriteHeader(http.StatusInternalServerError)
	})
	if _, err := c.GetIssue(context.Background(), ts.URL, "t", "dono/api", 5); err == nil {
		t.Error("falha nos comentários")
	}
}
