package gitlab

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"remote-agents/internal/controlplane/scm"
)

// SearchRepositories procura o termo no caminho dos projetos de que a pessoa é
// membro, dos mexidos há menos tempo aos mais antigos.
func (c *Client) SearchRepositories(ctx context.Context, base, token string, q scm.RepoQuery) (scm.RepoPage, error) {
	page := max(q.Page, 1)
	query := url.Values{
		"membership": {"true"}, "simple": {"true"}, "archived": {"false"}, "order_by": {"last_activity_at"},
		"per_page": {strconv.Itoa(scm.RepoPageSize)}, "page": {strconv.Itoa(page)},
	}
	if q.Term != "" {
		query.Set("search", q.Term)
		query.Set("search_namespaces", "true") // sem isso, "acme/api" não acharia nada
	}
	var projects []struct {
		Path string `json:"path_with_namespace"`
	}
	header := http.Header{}
	header.Set("PRIVATE-TOKEN", token)
	got, err := c.api.DoHeader(ctx, http.MethodGet, strings.TrimRight(base, "/")+"/api/v4/projects?"+query.Encode(), header, nil, &projects)
	if err != nil {
		return scm.RepoPage{}, err
	}
	out := scm.RepoPage{Paths: []string{}}
	for _, p := range projects {
		out.Paths = append(out.Paths, p.Path)
	}
	if scm.HasNextPage(got) {
		out.Next = page + 1
	}
	return out, nil
}
