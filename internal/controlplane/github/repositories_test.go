package github

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"remote-agents/internal/controlplane/scm"
)

func TestBuscaDeRepositoriosDoGitHub(t *testing.T) {
	const pages = 7
	var asked []string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer bom" {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"message":"Resource not accessible by personal access token"}`))
			return
		}
		q := r.URL.Query()
		asked = append(asked, r.URL.Path+" "+q.Get("per_page")+" "+q.Get("page"))
		if q.Get("page") != fmt.Sprint(pages) {
			w.Header().Set("Link", `<https://x/?page=1>; rel="prev", <https://x/?page=9>; rel="next"`)
		} else {
			w.Header().Set("Link", `<https://x/?page=1>; rel="first"`)
		}
		_, _ = fmt.Fprintf(w, `[{"full_name":"Acme/api-%s"},{"full_name":"acme/velho-%s","archived":true},{"full_name":"outro/x"}]`, q.Get("page"), q.Get("page"))
	}))
	defer ts.Close()
	c, ctx := NewWithHTTP(ts.Client()), context.Background()

	// O termo casa com o dono e o nome, sem diferenciar maiúsculas; cada busca lê
	// um tanto de páginas e diz de onde continuar.
	first, err := c.SearchRepositories(ctx, ts.URL, "bom", scm.RepoQuery{Term: "ACME/", Page: 1})
	if err != nil || !slices.Equal(first.Paths, []string{"Acme/api-1", "Acme/api-2", "Acme/api-3", "Acme/api-4", "Acme/api-5"}) || first.Next != 6 {
		t.Fatalf("%+v %v", first, err)
	}
	rest, err := c.SearchRepositories(ctx, ts.URL, "bom", scm.RepoQuery{Term: "acme/", Page: first.Next})
	if err != nil || !slices.Equal(rest.Paths, []string{"Acme/api-6", "Acme/api-7"}) || rest.Next != 0 {
		t.Fatalf("%+v %v", rest, err)
	}
	if len(asked) != pages || asked[0] != "/api/v3/user/repos 100 1" {
		t.Errorf("pedidos: %q", asked)
	}
	none, err := c.SearchRepositories(ctx, ts.URL, "bom", scm.RepoQuery{Term: "nada", Page: 7})
	if err != nil || none.Paths == nil || len(none.Paths) != 0 {
		t.Errorf("%+v %v", none, err)
	}
	if _, err := c.SearchRepositories(ctx, ts.URL, "ruim", scm.RepoQuery{}); !errors.Is(err, scm.ErrUnauthorized) || !strings.Contains(err.Error(), "not accessible") {
		t.Errorf("sem permissão: %v", err)
	}
}

// Com muitos resultados, a busca para na página que já basta.
func TestBuscaDoGitHubParaQuandoBasta(t *testing.T) {
	calls := 0
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		w.Header().Set("Link", `<https://x>; rel="next"`)
		_, _ = w.Write([]byte("[" + strings.TrimSuffix(strings.Repeat(`{"full_name":"acme/api"},`, pageSize), ",") + "]"))
	}))
	defer ts.Close()
	got, err := NewWithHTTP(ts.Client()).SearchRepositories(context.Background(), ts.URL, "bom", scm.RepoQuery{})
	if err != nil || calls != 1 || got.Next != 2 || len(got.Paths) != pageSize {
		t.Errorf("%d pedidos, %d itens, próxima %d (%v)", calls, len(got.Paths), got.Next, err)
	}
}
