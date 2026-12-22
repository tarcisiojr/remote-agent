package github

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"remote-agents/internal/controlplane/scm"
)

const (
	// pageSize é o máximo que o GitHub devolve por página.
	pageSize = 100
	// maxScan é quantas páginas uma busca lê antes de devolver o que achou.
	maxScan = 5
)

// SearchRepositories procura o termo entre os repositórios que o token alcança.
// A busca do GitHub traria também os públicos de todo mundo: aqui a lista da
// pessoa é lida e filtrada, dos mexidos há menos tempo aos mais antigos.
func (c *Client) SearchRepositories(ctx context.Context, base, token string, q scm.RepoQuery) (scm.RepoPage, error) {
	out := scm.RepoPage{Paths: []string{}, Next: max(q.Page, 1)}
	term := strings.ToLower(q.Term)
	for range maxScan {
		var repos []struct {
			FullName string `json:"full_name"`
			Archived bool   `json:"archived"`
		}
		endpoint := fmt.Sprintf("%s/user/repos?sort=pushed&per_page=%d&page=%d", apiURL(base), pageSize, out.Next)
		header, err := c.api.DoHeader(ctx, http.MethodGet, endpoint, headers(token), nil, &repos)
		if err != nil {
			return scm.RepoPage{}, err
		}
		for _, r := range repos {
			if !r.Archived && strings.Contains(strings.ToLower(r.FullName), term) {
				out.Paths = append(out.Paths, r.FullName)
			}
		}
		if !scm.HasNextPage(header) {
			out.Next = 0
			break
		}
		out.Next++
		if len(out.Paths) >= scm.RepoPageSize {
			break
		}
	}
	return out, nil
}
