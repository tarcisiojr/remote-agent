// Package gitlab é o conector do control plane com o GitLab: valida tokens,
// abre merge requests e comenta neles, sempre com o token do próprio usuário.
package gitlab

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// ErrUnauthorized indica token inválido ou sem permissão.
var ErrUnauthorized = errors.New("token do GitLab recusado")

// Client acessa a API v4 do GitLab.
type Client struct {
	http *http.Client
}

// New cria o cliente.
func New() *Client { return &Client{http: &http.Client{Timeout: 15 * time.Second}} }

// NewWithHTTP usa um http.Client específico (testes).
func NewWithHTTP(c *http.Client) *Client { return &Client{http: c} }

func (c *Client) do(ctx context.Context, base, token, method, path string, body, out any) error {
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			return err
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(base, "/")+"/api/v4"+path, &buf)
	if err != nil {
		return err
	}
	req.Header.Set("PRIVATE-TOKEN", token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("GitLab indisponível: %w", err)
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return ErrUnauthorized
	case resp.StatusCode >= 300:
		var e struct {
			Message any    `json:"message"`
			Error   string `json:"error"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&e)
		msg := e.Error
		if e.Message != nil {
			msg = fmt.Sprint(e.Message)
		}
		return fmt.Errorf("GitLab respondeu %d: %s", resp.StatusCode, msg)
	}
	if out != nil {
		return json.NewDecoder(resp.Body).Decode(out)
	}
	return nil
}

// CurrentUser devolve o usuário dono do token (valida o token).
func (c *Client) CurrentUser(ctx context.Context, base, token string) (string, error) {
	var u struct {
		Username string `json:"username"`
	}
	if err := c.do(ctx, base, token, http.MethodGet, "/user", nil, &u); err != nil {
		return "", err
	}
	return u.Username, nil
}

// MergeRequest é o pedido de abertura de MR.
type MergeRequest struct {
	SourceBranch string `json:"sourceBranch"`
	TargetBranch string `json:"targetBranch"`
	Title        string `json:"title"`
	Description  string `json:"description"`
}

// CreatedMR é o MR aberto.
type CreatedMR struct {
	IID    int    `json:"iid"`
	WebURL string `json:"webUrl"`
}

// CreateMergeRequest abre o MR como draft: a revisão humana é obrigatória.
func (c *Client) CreateMergeRequest(ctx context.Context, base, token, project string, mr MergeRequest) (CreatedMR, error) {
	title := mr.Title
	if !strings.HasPrefix(strings.ToLower(title), "draft:") {
		title = "Draft: " + title
	}
	body := map[string]any{
		"source_branch":        mr.SourceBranch,
		"target_branch":        mr.TargetBranch,
		"title":                title,
		"description":          mr.Description,
		"remove_source_branch": true,
	}
	var out struct {
		IID    int    `json:"iid"`
		WebURL string `json:"web_url"`
	}
	path := "/projects/" + url.PathEscape(project) + "/merge_requests"
	if err := c.do(ctx, base, token, http.MethodPost, path, body, &out); err != nil {
		return CreatedMR{}, err
	}
	return CreatedMR{IID: out.IID, WebURL: out.WebURL}, nil
}

// CommentMergeRequest publica um comentário no MR.
func (c *Client) CommentMergeRequest(ctx context.Context, base, token, project string, iid int, text string) error {
	path := fmt.Sprintf("/projects/%s/merge_requests/%d/notes", url.PathEscape(project), iid)
	return c.do(ctx, base, token, http.MethodPost, path, map[string]string{"body": text}, nil)
}

// ProjectPath extrai "grupo/projeto" de uma URL de repositório HTTPS,
// conferindo que ela é do mesmo GitLab da credencial.
func ProjectPath(repoURL, base string) (string, error) {
	r, err1 := url.Parse(repoURL)
	b, err2 := url.Parse(base)
	if err1 != nil || err2 != nil || r.Host == "" {
		return "", fmt.Errorf("URL de repositório inválida: %q", repoURL)
	}
	if !strings.EqualFold(r.Host, b.Host) {
		return "", fmt.Errorf("o repositório (%s) não é do GitLab configurado (%s)", r.Host, b.Host)
	}
	path := strings.TrimSuffix(strings.Trim(r.Path, "/"), ".git")
	if strings.Count(path, "/") < 1 {
		return "", fmt.Errorf("URL de repositório sem grupo/projeto: %q", repoURL)
	}
	return path, nil
}
