package github

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestBranchPadrao(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v3/repos/acme/app":
			_, _ = w.Write([]byte(`{"default_branch":"feature/x"}`))
		case "/api/v3/repos/acme/mudo":
			_, _ = w.Write([]byte(`{}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer ts.Close()
	c := NewWithHTTP(ts.Client())
	if got, err := c.DefaultBranch(context.Background(), ts.URL, "t", "acme/app"); err != nil || got != "feature/x" {
		t.Errorf("branch padrão: %q %v", got, err)
	}
	for _, project := range []string{"acme/mudo", "acme/nenhum", "invalido"} {
		if got, err := c.DefaultBranch(context.Background(), ts.URL, "t", project); err == nil {
			t.Errorf("%s: %q sem erro", project, got)
		}
	}
}
