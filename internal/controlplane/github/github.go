// Package github é o conector do control plane com o GitHub (github.com e
// Enterprise Server): valida tokens e abre pull requests, sempre com o token do
// próprio usuário.
package github

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"remote-agents/internal/controlplane/scm"
)

// PublicURL é o endereço do GitHub público, cuja API fica em outro host.
const PublicURL = "https://github.com"

// Client acessa a API REST do GitHub.
type Client struct{ api *scm.Caller }

// New cria o cliente.
func New() *Client { return NewWithHTTP(nil) }

// NewWithHTTP usa um http.Client específico (testes).
func NewWithHTTP(c *http.Client) *Client {
	return &Client{api: scm.NewCaller("GitHub", c, errorMessage)}
}

// errorMessage junta a mensagem geral e os detalhes: num 422 a geral é só
// "Validation Failed", e o motivo vem em errors.
func errorMessage(body []byte) string {
	var e struct {
		Message string            `json:"message"`
		Errors  []json.RawMessage `json:"errors"`
	}
	_ = json.Unmarshal(body, &e)
	parts := []string{e.Message}
	for _, raw := range e.Errors {
		var detail struct {
			Message string `json:"message"`
			Field   string `json:"field"`
			Code    string `json:"code"`
		}
		if json.Unmarshal(raw, &detail) != nil {
			continue
		}
		if detail.Message == "" {
			detail.Message = strings.TrimSpace(detail.Field + " " + detail.Code)
		}
		parts = append(parts, detail.Message)
	}
	return strings.Join(parts, "; ")
}

// apiURL devolve o endereço da API do servidor.
func apiURL(base string) string {
	if scm.SameHost(base, PublicURL) {
		return "https://api.github.com"
	}
	return strings.TrimRight(base, "/") + "/api/v3"
}

func (c *Client) do(ctx context.Context, base, token, method, path string, body, out any) error {
	header := http.Header{}
	header.Set("Authorization", "Bearer "+token)
	header.Set("Accept", "application/vnd.github+json")
	header.Set("X-GitHub-Api-Version", "2022-11-28")
	return c.api.Do(ctx, method, apiURL(base)+path, header, body, out)
}

// CurrentUser devolve o usuário dono do token (valida o token).
func (c *Client) CurrentUser(ctx context.Context, base, token string) (string, error) {
	var u struct {
		Login string `json:"login"`
	}
	if err := c.do(ctx, base, token, http.MethodGet, "/user", nil, &u); err != nil {
		return "", err
	}
	return u.Login, nil
}

// CreateMergeRequest abre o pull request como draft: a revisão humana é
// obrigatória. Se o repositório não aceita drafts, o erro do GitHub é devolvido
// em vez de abrir um PR já pronto para merge.
func (c *Client) CreateMergeRequest(ctx context.Context, base, token, project string, mr scm.MergeRequest) (scm.CreatedMR, error) {
	owner, repo, ok := strings.Cut(project, "/")
	if !ok || strings.Contains(repo, "/") {
		return scm.CreatedMR{}, fmt.Errorf("repositório do GitHub inválido: %q (use dono/repositório)", project)
	}
	body := map[string]any{
		"head":  mr.SourceBranch,
		"base":  mr.TargetBranch,
		"title": mr.Title,
		"body":  mr.Description,
		"draft": true,
	}
	var out struct {
		Number  int    `json:"number"`
		HTMLURL string `json:"html_url"`
	}
	path := "/repos/" + url.PathEscape(owner) + "/" + url.PathEscape(repo) + "/pulls"
	if err := c.do(ctx, base, token, http.MethodPost, path, body, &out); err != nil {
		return scm.CreatedMR{}, err
	}
	return scm.CreatedMR{IID: out.Number, WebURL: out.HTMLURL}, nil
}
