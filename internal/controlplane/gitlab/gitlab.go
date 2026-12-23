// Package gitlab é o conector do control plane com o GitLab: valida tokens,
// abre merge requests e comenta neles, sempre com o token do próprio usuário.
package gitlab

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"remote-agents/internal/controlplane/scm"
)

// PublicURL é o endereço do GitLab público.
const PublicURL = "https://gitlab.com"

// Provider descreve o GitLab à plataforma. base é o endereço sugerido ao
// conectar a conta.
func Provider(base string, client *Client) scm.Provider {
	return scm.Provider{
		ID: scm.GitLab, Name: "GitLab", BaseURL: base, PublicURL: PublicURL, GitUser: "oauth2",
		Change: "MR", Mark: "!", CreateAction: "merge_request.create",
		Client: client, OAuth: client, Images: client, VerifyHook: verifyHook, ParseHook: parseHook,
	}
}

// Client acessa a API v4 do GitLab.
type Client struct{ api *scm.Caller }

// New cria o cliente.
func New() *Client { return NewWithHTTP(nil) }

// NewWithHTTP usa um http.Client específico (testes).
func NewWithHTTP(c *http.Client) *Client {
	return &Client{api: scm.NewCaller("GitLab", c, errorMessage)}
}

func errorMessage(body []byte) string {
	var e struct {
		Message any    `json:"message"`
		Error   string `json:"error"`
	}
	_ = json.Unmarshal(body, &e)
	if e.Message != nil {
		return fmt.Sprint(e.Message)
	}
	return e.Error
}

func (c *Client) do(ctx context.Context, base, token, method, path string, body, out any) error {
	return c.api.Do(ctx, method, strings.TrimRight(base, "/")+"/api/v4"+path, headers(token), body, out)
}

// headers serve ao token pessoal e ao do OAuth, que não vale em PRIVATE-TOKEN.
func headers(token string) http.Header {
	return http.Header{"Authorization": {"Bearer " + token}}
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

// CreateMergeRequest abre o MR como draft: a revisão humana é obrigatória.
func (c *Client) CreateMergeRequest(ctx context.Context, base, token, project string, mr scm.MergeRequest) (scm.CreatedMR, error) {
	title := mr.Title
	if !strings.HasPrefix(strings.ToLower(title), "draft:") {
		title = "Draft: " + title
	}
	description := mr.Description
	if mr.ByAgent {
		description = plainText(description)
	}
	body := map[string]any{
		"source_branch":        mr.SourceBranch,
		"target_branch":        mr.TargetBranch,
		"title":                title,
		"description":          description,
		"remove_source_branch": true,
	}
	var out struct {
		IID    int    `json:"iid"`
		WebURL string `json:"web_url"`
	}
	path := "/projects/" + url.PathEscape(project) + "/merge_requests"
	if err := c.do(ctx, base, token, http.MethodPost, path, body, &out); err != nil {
		return scm.CreatedMR{}, err
	}
	return scm.CreatedMR{IID: out.IID, WebURL: out.WebURL}, nil
}

// MergeRequestBranch devolve o branch de origem do MR, ou vazio se ele vem de um fork.
func (c *Client) MergeRequestBranch(ctx context.Context, base, token, project string, iid int) (string, error) {
	var mr struct {
		SourceBranch    string `json:"source_branch"`
		SourceProjectID int    `json:"source_project_id"`
		TargetProjectID int    `json:"target_project_id"`
	}
	path := fmt.Sprintf("/projects/%s/merge_requests/%d", url.PathEscape(project), iid)
	if err := c.do(ctx, base, token, http.MethodGet, path, nil, &mr); err != nil || mr.SourceProjectID != mr.TargetProjectID {
		return "", err
	}
	return mr.SourceBranch, nil
}

// LabelMergeRequest põe uma label no MR.
func (c *Client) LabelMergeRequest(ctx context.Context, base, token, project string, iid int, label string) error {
	path := fmt.Sprintf("/projects/%s/merge_requests/%d", url.PathEscape(project), iid)
	return c.do(ctx, base, token, http.MethodPut, path, map[string]string{"add_labels": label}, nil)
}

// DefaultBranch devolve o branch padrão do projeto, ou vazio se ele não tem commits.
func (c *Client) DefaultBranch(ctx context.Context, base, token, project string) (string, error) {
	var p struct {
		DefaultBranch string `json:"default_branch"`
		Empty         bool   `json:"empty_repo"`
	}
	if err := c.do(ctx, base, token, http.MethodGet, "/projects/"+url.PathEscape(project), nil, &p); err != nil {
		return "", err
	}
	// Quem não pode ler o código recebe o projeto sem o branch.
	if p.DefaultBranch == "" && !p.Empty {
		return "", scm.ErrNoDefaultBranch
	}
	return p.DefaultBranch, nil
}

// CommentMergeRequest publica um comentário no MR.
func (c *Client) CommentMergeRequest(ctx context.Context, base, token, project string, iid int, text string) error {
	return c.comment(ctx, base, token, project, "merge_requests", iid, text)
}

// CommentIssue comenta numa issue.
func (c *Client) CommentIssue(ctx context.Context, base, token, project string, iid int, text string) error {
	return c.comment(ctx, base, token, project, "issues", iid, text)
}

// UpdateIssue muda as labels e o estado de uma issue.
func (c *Client) UpdateIssue(ctx context.Context, base, token, project string, iid int, change scm.IssueChange) error {
	body := map[string]string{}
	if len(change.AddLabels) > 0 {
		body["add_labels"] = strings.Join(change.AddLabels, ",")
	}
	if len(change.RemoveLabels) > 0 {
		body["remove_labels"] = strings.Join(change.RemoveLabels, ",")
	}
	if event := map[string]string{scm.IssueOpen: "reopen", scm.IssueClosed: "close"}[change.State]; event != "" {
		body["state_event"] = event
	}
	return c.do(ctx, base, token, http.MethodPut, fmt.Sprintf("/projects/%s/issues/%d", url.PathEscape(project), iid), body, nil)
}

func (c *Client) comment(ctx context.Context, base, token, project, kind string, iid int, text string) error {
	path := fmt.Sprintf("/projects/%s/%s/%d/notes", url.PathEscape(project), kind, iid)
	return c.do(ctx, base, token, http.MethodPost, path, map[string]string{"body": plainText(text)}, nil)
}
