package github

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"remote-agents/internal/controlplane/scm"
)

// pull é um PR como a API o devolve.
type pull struct {
	Number  int      `json:"number"`
	Title   string   `json:"title"`
	Body    string   `json:"body"`
	HTMLURL string   `json:"html_url"`
	State   string   `json:"state"`
	Draft   bool     `json:"draft"`
	Head    pullHead `json:"head"`
	Base    pullHead `json:"base"`
	User    struct {
		Login string `json:"login"`
	} `json:"user"`
}

func (pr pull) change(project string) scm.Change {
	return scm.Change{
		IID: pr.Number, Title: pr.Title, Description: pr.Body, URL: pr.HTMLURL, Author: pr.User.Login,
		SourceBranch: pr.Head.Ref, TargetBranch: pr.Base.Ref, Head: pr.Head.SHA, Base: pr.Base.SHA,
		Draft: pr.Draft, Open: pr.State == "open", Fork: pr.Head.branchIn(project) == "", Ref: fmt.Sprintf("refs/pull/%d/head", pr.Number),
	}
}

// GetChange lê o PR.
func (c *Client) GetChange(ctx context.Context, base, token, project string, number int) (scm.Change, error) {
	repo, err := repoPath(project)
	if err != nil {
		return scm.Change{}, err
	}
	var pr pull
	if err := c.do(ctx, base, token, http.MethodGet, fmt.Sprintf("%s/pulls/%d", repo, number), nil, &pr); err != nil {
		return scm.Change{}, err
	}
	pr.Number = number
	return pr.change(project), nil
}

// OpenChanges procura os PRs abertos do branch. Filtrado pelo dono, o de um fork não vem.
func (c *Client) OpenChanges(ctx context.Context, base, token, project, branch string) ([]scm.Change, error) {
	repo, err := repoPath(project)
	if err != nil {
		return nil, err
	}
	owner, _, _ := strings.Cut(project, "/")
	var list []pull
	query := url.Values{"state": {"open"}, "head": {owner + ":" + branch}, "sort": {"created"}, "direction": {"desc"}, "per_page": {"100"}}
	if err := c.do(ctx, base, token, http.MethodGet, repo+"/pulls?"+query.Encode(), nil, &list); err != nil {
		return nil, err
	}
	out := []scm.Change{}
	for _, pr := range list {
		out = append(out, pr.change(project))
	}
	return out, nil
}

// ChangeFiles lê o diff do PR. O GitHub não devolve o de um arquivo grande demais.
func (c *Client) ChangeFiles(ctx context.Context, base, token, project string, number, limit int) ([]scm.FileDiff, error) {
	const perPage = 100
	repo, err := repoPath(project)
	if err != nil {
		return nil, err
	}
	out, size := []scm.FileDiff{}, 0
	for page := 1; ; page++ {
		var files []struct {
			Filename string `json:"filename"`
			Previous string `json:"previous_filename"`
			Patch    string `json:"patch"`
			Changes  int    `json:"changes"`
		}
		path := fmt.Sprintf("%s/pulls/%d/files?page=%d&per_page=%d", repo, number, page, perPage)
		if err := c.do(ctx, base, token, http.MethodGet, path, nil, &files); err != nil {
			return nil, err
		}
		for _, f := range files {
			if size += len(f.Filename) + len(f.Patch); size > limit {
				return nil, scm.ErrChangeTooLarge
			}
			old := f.Previous
			if old == "" {
				old = f.Filename
			}
			out = append(out, scm.FileDiff{Path: f.Filename, OldPath: old, Patch: f.Patch, Omitted: f.Patch == "" && f.Changes > 0})
		}
		if len(files) < perPage {
			return out, nil
		}
	}
}

// A proteção clássica: refUpdateRule é a que vale para a conta, visível a todos, e
// branchProtectionRule, a escrita na regra, que só quem administra vê.
const threadsQuery = `query($owner: String!, $name: String!, $ref: String!) {
  repository(owner: $owner, name: $name) {
    ref(qualifiedName: $ref) {
      refUpdateRule { requiresConversationResolution }
      branchProtectionRule { requiresConversationResolution }
    }
  }
}`

// ThreadsBlockMerge diz se um conjunto de regras ou a proteção do branch exige as
// conversas resolvidas.
func (c *Client) ThreadsBlockMerge(ctx context.Context, base, token, project, branch string) (bool, error) {
	repo, err := repoPath(project)
	if err != nil {
		return true, err
	}
	var rules []struct {
		Type       string `json:"type"`
		Parameters struct {
			Resolved bool `json:"required_review_thread_resolution"`
		} `json:"parameters"`
	}
	err = c.do(ctx, base, token, http.MethodGet, repo+"/rules/branches/"+url.PathEscape(branch)+"?per_page=100", nil, &rules)
	if err != nil && scm.StatusOf(err) != http.StatusNotFound { // um Enterprise antigo não tem conjuntos de regras
		return true, err
	}
	for _, r := range rules {
		if r.Type == "pull_request" && r.Parameters.Resolved {
			return true, nil
		}
	}
	type rule struct {
		Resolved bool `json:"requiresConversationResolution"`
	}
	var data struct {
		Repository struct {
			Ref struct {
				Update     rule `json:"refUpdateRule"`
				Protection rule `json:"branchProtectionRule"`
			} `json:"ref"`
		} `json:"repository"`
	}
	owner, name, _ := strings.Cut(project, "/")
	vars := map[string]any{"owner": owner, "name": name, "ref": "refs/heads/" + branch}
	if err := c.graphql(ctx, base, token, threadsQuery, vars, &data); err != nil {
		return true, err
	}
	return data.Repository.Ref.Update.Resolved || data.Repository.Ref.Protection.Resolved, nil
}

// posted é um comentário publicado.
type posted struct {
	ID int64 `json:"id"`
}

func (p posted) id() string { return strconv.FormatInt(p.ID, 10) }

// PutChangeNote publica ou troca um comentário da conversa do PR.
func (c *Client) PutChangeNote(ctx context.Context, base, token, project string, number int, id, text string) (string, error) {
	repo, err := repoPath(project)
	if err != nil {
		return "", err
	}
	method, path := http.MethodPost, fmt.Sprintf("%s/issues/%d/comments", repo, number)
	if id != "" {
		method, path = http.MethodPatch, repo+"/issues/comments/"+url.PathEscape(id)
	}
	var note posted
	err = c.do(ctx, base, token, method, path, map[string]string{"body": text}, &note)
	return note.id(), err
}

// PutLineComment publica ou troca um comentário na linha. É um comentário avulso: a API
// de reviews, que aprova e pede mudanças, não é usada.
func (c *Client) PutLineComment(ctx context.Context, base, token, project string, change scm.Change, lc scm.LineComment) (scm.LineComment, error) {
	repo, err := repoPath(project)
	if err != nil {
		return lc, err
	}
	if lc.ID != "" {
		err := c.do(ctx, base, token, http.MethodPatch, repo+"/pulls/comments/"+url.PathEscape(lc.ID), map[string]string{"body": lc.Text}, nil)
		if err == nil && lc.Settled {
			err = c.resolveThread(ctx, base, token, project, change.IID, lc.ID)
			if unresolved(err) {
				lc.Unresolved, err = err, nil
			}
		}
		return lc, err
	}
	var note posted
	body := map[string]any{"body": lc.Text, "commit_id": change.Head, "path": lc.Path, "line": lc.Line, "side": "RIGHT"}
	if err := c.do(ctx, base, token, http.MethodPost, fmt.Sprintf("%s/pulls/%d/comments", repo, change.IID), body, &note); err != nil {
		return lc, err
	}
	lc.ID = note.id()
	return lc, nil
}

const (
	reviewThreads = `query($owner: String!, $name: String!, $number: Int!, $after: String) {
  repository(owner: $owner, name: $name) {
    pullRequest(number: $number) {
      reviewThreads(first: 100, after: $after) {
        pageInfo { hasNextPage endCursor }
        nodes { id isResolved comments(first: 1) { nodes { url } } }
      }
    }
  }
}`
	resolveThread = `mutation($id: ID!) { resolveReviewThread(input: {threadId: $id}) { thread { id } } }`
)

var errNoThread = errors.New("a conversa do comentário não foi encontrada no PR")

// resolveThread resolve a conversa que o comentário começou.
func (c *Client) resolveThread(ctx context.Context, base, token, project string, number int, comment string) error {
	owner, name, _ := strings.Cut(project, "/")
	vars := map[string]any{"owner": owner, "name": name, "number": number, "after": nil}
	for {
		var data struct {
			Repository struct {
				PullRequest struct {
					Threads struct {
						Page struct {
							More bool   `json:"hasNextPage"`
							End  string `json:"endCursor"`
						} `json:"pageInfo"`
						Nodes []struct {
							ID       string `json:"id"`
							Resolved bool   `json:"isResolved"`
							Comments struct {
								Nodes []struct {
									URL string `json:"url"`
								} `json:"nodes"`
							} `json:"comments"`
						} `json:"nodes"`
					} `json:"reviewThreads"`
				} `json:"pullRequest"`
			} `json:"repository"`
		}
		if err := c.graphql(ctx, base, token, reviewThreads, vars, &data); err != nil {
			return err
		}
		threads := data.Repository.PullRequest.Threads
		for _, t := range threads.Nodes {
			// O número do comentário só vem inteiro no endereço dele.
			if len(t.Comments.Nodes) == 0 || !strings.HasSuffix(t.Comments.Nodes[0].URL, "#discussion_r"+comment) {
				continue
			}
			if t.Resolved {
				return nil
			}
			return c.graphql(ctx, base, token, resolveThread, map[string]any{"id": t.ID}, &struct{}{})
		}
		if !threads.Page.More {
			return errNoThread
		}
		vars["after"] = threads.Page.End
	}
}

// unresolved diz se a conversa só ficou aberta: o texto já diz que ela acabou, e isso
// não é uma falha da revisão.
func unresolved(err error) bool {
	var query *queryError
	return errors.Is(err, errNoThread) || scm.Refused(err) || errors.As(err, &query)
}

// Maintains diz se o usuário tem o papel maintain ou admin no repositório.
func (c *Client) Maintains(ctx context.Context, base, token, project, username string) (bool, error) {
	repo, err := repoPath(project)
	if err != nil {
		return false, err
	}
	var p struct {
		Permission string `json:"permission"`
		Role       string `json:"role_name"`
	}
	err = c.do(ctx, base, token, http.MethodGet, repo+"/collaborators/"+url.PathEscape(username)+"/permission", nil, &p)
	if scm.StatusOf(err) == http.StatusNotFound {
		return false, nil
	}
	return p.Permission == "admin" || p.Role == "maintain", err
}
