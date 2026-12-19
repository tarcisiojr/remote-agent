package github

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"remote-agents/internal/controlplane/scm"
)

func TestClienteGitHub(t *testing.T) {
	var last map[string]any
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer bom" || r.Header.Get("X-GitHub-Api-Version") == "" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /api/v3/user":
			_ = json.NewEncoder(w).Encode(map[string]string{"login": "ana"})
		case "POST /api/v3/repos/dono/api/pulls":
			last = nil
			_ = json.NewDecoder(r.Body).Decode(&last)
			if last["head"] == "invalido" {
				w.WriteHeader(http.StatusUnprocessableEntity)
				_, _ = w.Write([]byte(`{"message":"Validation Failed","errors":[{"message":"A pull request already exists"},{"field":"head","code":"invalid"},"texto"]}`))
				return
			}
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{"number": 12, "html_url": "https://github.com/dono/api/pull/12"})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer ts.Close()
	c, ctx := NewWithHTTP(ts.Client()), context.Background()

	if user, err := c.CurrentUser(ctx, ts.URL+"/", "bom"); err != nil || user != "ana" {
		t.Fatalf("CurrentUser = %q, %v", user, err)
	}
	if _, err := c.CurrentUser(ctx, ts.URL, "ruim"); !errors.Is(err, scm.ErrUnauthorized) || strings.Contains(err.Error(), "ruim") {
		t.Fatalf("token ruim: %v", err)
	}
	req := scm.MergeRequest{SourceBranch: "agent/x", TargetBranch: "main", Title: "Corrige login", Description: "d"}
	pr, err := c.CreateMergeRequest(ctx, ts.URL, "bom", "dono/api", req)
	if err != nil || pr.IID != 12 || !strings.HasSuffix(pr.WebURL, "/pull/12") {
		t.Fatalf("CreateMergeRequest = %+v, %v", pr, err)
	}
	if last["draft"] != true || last["title"] != "Corrige login" || last["head"] != "agent/x" || last["base"] != "main" || last["body"] != "d" {
		t.Fatalf("pedido: %v", last)
	}
	req.SourceBranch = "invalido"
	_, err = c.CreateMergeRequest(ctx, ts.URL, "bom", "dono/api", req)
	if err == nil || !strings.Contains(err.Error(), "Validation Failed; A pull request already exists; head invalid") {
		t.Fatalf("o motivo do 422 deveria aparecer: %v", err)
	}
	for _, bad := range []string{"sozinho", "a/b/c"} {
		if _, err := c.CreateMergeRequest(ctx, ts.URL, "bom", bad, req); err == nil || !strings.Contains(err.Error(), "inválido") {
			t.Errorf("%q: %v", bad, err)
		}
	}
}

func TestEnderecoDaAPI(t *testing.T) {
	for base, want := range map[string]string{
		"https://github.com":       "https://api.github.com",
		"https://GitHub.com:443":   "https://api.github.com",
		"https://git.empresa.com/": "https://git.empresa.com/api/v3",
	} {
		if got := apiURL(base); got != want {
			t.Errorf("apiURL(%q) = %q", base, got)
		}
	}
}
