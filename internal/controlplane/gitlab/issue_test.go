package gitlab

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"remote-agents/internal/controlplane/scm"
)

func TestLerIssueSemNotasDoSistema(t *testing.T) {
	notes := `[{"author":{"username":"bia"},"body":"novo","created_at":"2026-12-02T10:00:00Z"},
		{"author":{"username":"ana"},"body":"mudou a label","system":true},
		{"author":{"username":"ana"},"body":"antigo","created_at":"2026-12-01T10:00:00Z"}]`
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.EscapedPath() {
		case "/api/v4/projects/g%2Fp/issues/3":
			_, _ = w.Write([]byte(`{"title":"Bug","description":"d","state":"opened","labels":["agent"],"author":{"username":"ana"},"web_url":"https://gl/3"}`))
		case "/api/v4/projects/g%2Fp/issues/4":
			_, _ = w.Write([]byte(`{"title":"Feito","state":"closed"}`))
		case "/api/v4/projects/g%2Fp/issues/3/notes":
			if r.URL.Query().Get("sort") != "desc" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			_, _ = w.Write([]byte(notes))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer ts.Close()
	c := NewWithHTTP(ts.Client())
	issue, err := c.GetIssue(context.Background(), ts.URL, "t", "g/p", 3)
	if err != nil || issue.State != scm.IssueOpen || issue.Body != "d" || issue.Author != "ana" || issue.URL != "https://gl/3" {
		t.Fatalf("issue: %+v %v", issue, err)
	}
	if len(issue.Comments) != 2 || issue.Comments[0].Body != "antigo" || issue.Comments[1].Author != "bia" {
		t.Fatalf("comentários: %+v", issue.Comments)
	}
	if _, err := c.GetIssue(context.Background(), ts.URL, "t", "g/p", 4); err == nil {
		t.Error("sem as notas, a leitura falha")
	}
	if _, err := c.GetIssue(context.Background(), ts.URL, "t", "g/p", 9); err == nil {
		t.Error("issue inexistente")
	}
}
