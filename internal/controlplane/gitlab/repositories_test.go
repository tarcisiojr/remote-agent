package gitlab

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"

	"remote-agents/internal/controlplane/scm"
)

func TestBuscaDeRepositoriosDoGitLab(t *testing.T) {
	var last url.Values
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer bom" {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":"insufficient_scope","error_description":"The request requires higher privileges"}`))
			return
		}
		last = r.URL.Query()
		if r.URL.Path != "/api/v4/projects" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if last.Get("page") == "1" {
			w.Header().Set("Link", `<https://x/?page=2>; rel="next", <https://x/?page=1>; rel="first"`)
		}
		_, _ = w.Write([]byte(`[{"path_with_namespace":"acme/web/site"},{"path_with_namespace":"acme/api"}]`))
	}))
	defer ts.Close()
	c, ctx := NewWithHTTP(ts.Client()), context.Background()

	got, err := c.SearchRepositories(ctx, ts.URL+"/", "bom", scm.RepoQuery{Term: "acme/a&b=c", Page: 1})
	if err != nil || !slices.Equal(got.Paths, []string{"acme/web/site", "acme/api"}) || got.Next != 2 {
		t.Fatalf("%+v %v", got, err)
	}
	if last.Get("search") != "acme/a&b=c" || last.Get("search_namespaces") != "true" || last.Get("membership") != "true" || last.Get("archived") != "false" || last.Has("b") {
		t.Errorf("pedido: %v", last)
	}
	if got, err = c.SearchRepositories(ctx, ts.URL, "bom", scm.RepoQuery{Page: 2}); err != nil || got.Next != 0 || last.Has("search") || last.Get("page") != "2" {
		t.Errorf("última página, sem termo: %+v %v %v", got, last, err)
	}
	if _, err := c.SearchRepositories(ctx, ts.URL, "ruim", scm.RepoQuery{}); !errors.Is(err, scm.ErrUnauthorized) || strings.Contains(err.Error(), "ruim") {
		t.Errorf("sem permissão: %v", err)
	}
}
