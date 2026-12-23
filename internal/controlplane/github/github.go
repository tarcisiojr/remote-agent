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

// Provider descreve o GitHub à plataforma. base é o endereço sugerido ao
// conectar a conta.
func Provider(base string, client *Client) scm.Provider {
	return scm.Provider{
		ID: scm.GitHub, Name: "GitHub", BaseURL: base, PublicURL: PublicURL, GitUser: "x-access-token",
		Change: "PR", Mark: "#", CreateAction: "pull_request.create",
		Client: client, OAuth: client, Installations: client, VerifyHook: verifyHook, ParseHook: parseHook,
		NoImages:   "o GitHub não tem uma API documentada para enviar imagens a um PR. Baixe o print e anexe na página do PR",
		PollBoards: true, // projects_v2_item só existe em webhooks de organização
	}
}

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

// graphqlURL devolve o endereço da API GraphQL do servidor.
func graphqlURL(base string) string {
	if scm.SameHost(base, PublicURL) {
		return "https://api.github.com/graphql"
	}
	return strings.TrimRight(base, "/") + "/api/graphql"
}

func headers(token string) http.Header {
	header := http.Header{}
	header.Set("Authorization", "Bearer "+token)
	header.Set("Accept", "application/vnd.github+json")
	header.Set("X-GitHub-Api-Version", "2022-11-28")
	return header
}

func (c *Client) do(ctx context.Context, base, token, method, path string, body, out any) error {
	return c.api.Do(ctx, method, apiURL(base)+path, headers(token), body, out)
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

// repoPath monta o caminho da API de um repositório "dono/nome".
func repoPath(project string) (string, error) {
	owner, repo, ok := strings.Cut(project, "/")
	if !ok || strings.Contains(repo, "/") {
		return "", fmt.Errorf("repositório do GitHub inválido: %q (use dono/repositório)", project)
	}
	return "/repos/" + url.PathEscape(owner) + "/" + url.PathEscape(repo), nil
}

// CreateMergeRequest abre o pull request como draft: a revisão humana é
// obrigatória. Se o repositório não aceita drafts, o erro do GitHub é devolvido
// em vez de abrir um PR já pronto para merge.
func (c *Client) CreateMergeRequest(ctx context.Context, base, token, project string, mr scm.MergeRequest) (scm.CreatedMR, error) {
	repo, err := repoPath(project)
	if err != nil {
		return scm.CreatedMR{}, err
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
	if err := c.do(ctx, base, token, http.MethodPost, repo+"/pulls", body, &out); err != nil {
		return scm.CreatedMR{}, err
	}
	return scm.CreatedMR{IID: out.Number, WebURL: out.HTMLURL}, nil
}

// pullHead é a origem de um pull request.
type pullHead struct {
	Ref  string `json:"ref"`
	SHA  string `json:"sha"`
	Repo struct {
		FullName string `json:"full_name"`
	} `json:"repo"`
}

// branchIn devolve o branch se ele fica no próprio projeto: um fork pode ter um
// branch com o mesmo nome do de uma tarefa.
func (h pullHead) branchIn(project string) string {
	if !strings.EqualFold(h.Repo.FullName, project) {
		return ""
	}
	return h.Ref
}

// MergeRequestBranch devolve o branch de origem do PR, ou vazio se ele vem de um fork.
func (c *Client) MergeRequestBranch(ctx context.Context, base, token, project string, number int) (string, error) {
	repo, err := repoPath(project)
	if err != nil {
		return "", err
	}
	var pr struct {
		Head pullHead `json:"head"`
	}
	if err := c.do(ctx, base, token, http.MethodGet, fmt.Sprintf("%s/pulls/%d", repo, number), nil, &pr); err != nil {
		return "", err
	}
	return pr.Head.branchIn(project), nil
}

// DefaultBranch devolve o branch padrão. Num repositório vazio, o GitHub diz o
// que ele terá.
func (c *Client) DefaultBranch(ctx context.Context, base, token, project string) (string, error) {
	repo, err := repoPath(project)
	if err != nil {
		return "", err
	}
	var r struct {
		DefaultBranch string `json:"default_branch"`
	}
	if err := c.do(ctx, base, token, http.MethodGet, repo, nil, &r); err != nil {
		return "", err
	}
	if r.DefaultBranch == "" {
		return "", scm.ErrNoDefaultBranch
	}
	return r.DefaultBranch, nil
}

// CommentIssue comenta numa issue; no GitHub, issues e PRs dividem a mesma rota.
func (c *Client) CommentIssue(ctx context.Context, base, token, project string, number int, text string) error {
	return c.CommentMergeRequest(ctx, base, token, project, number, text)
}

// labelMissing é a resposta do GitHub ao tirar uma label que a issue não tem.
const labelMissing = "Label does not exist"

// UpdateIssue muda as labels e o estado de uma issue. Uma label nova é criada no repositório.
func (c *Client) UpdateIssue(ctx context.Context, base, token, project string, number int, change scm.IssueChange) error {
	repo, err := repoPath(project)
	if err != nil {
		return err
	}
	issue := fmt.Sprintf("%s/issues/%d", repo, number)
	if len(change.AddLabels) > 0 {
		if err := c.do(ctx, base, token, http.MethodPost, issue+"/labels", map[string][]string{"labels": change.AddLabels}, nil); err != nil {
			return err
		}
	}
	for _, label := range change.RemoveLabels {
		err := c.do(ctx, base, token, http.MethodDelete, issue+"/labels/"+url.PathEscape(label), nil, nil)
		if err != nil && !strings.Contains(err.Error(), labelMissing) {
			return err
		}
	}
	if change.State == "" {
		return nil
	}
	return c.do(ctx, base, token, http.MethodPatch, issue, map[string]string{"state": change.State}, nil)
}

// LabelMergeRequest põe uma label no PR, que para isso é uma issue. O GitHub cria
// a que não existe se a conta puder escrever no repositório.
func (c *Client) LabelMergeRequest(ctx context.Context, base, token, project string, number int, label string) error {
	return c.UpdateIssue(ctx, base, token, project, number, scm.IssueChange{AddLabels: []string{label}})
}

// CommentMergeRequest publica um comentário no PR.
func (c *Client) CommentMergeRequest(ctx context.Context, base, token, project string, number int, text string) error {
	repo, err := repoPath(project)
	if err != nil {
		return err
	}
	return c.do(ctx, base, token, http.MethodPost, fmt.Sprintf("%s/issues/%d/comments", repo, number), map[string]string{"body": text}, nil)
}
