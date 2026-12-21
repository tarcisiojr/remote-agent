package github

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"remote-agents/internal/controlplane/scm"
)

type ghComment struct {
	User struct {
		Login string `json:"login"`
	} `json:"user"`
	Body      string    `json:"body"`
	CreatedAt time.Time `json:"created_at"`
}

// GetIssue lê a issue e os comentários mais recentes.
func (c *Client) GetIssue(ctx context.Context, base, token, project string, number int) (scm.Issue, error) {
	repo, err := repoPath(project)
	if err != nil {
		return scm.Issue{}, err
	}
	var raw struct {
		Title  string `json:"title"`
		Body   string `json:"body"`
		State  string `json:"state"`
		Labels []struct {
			Name string `json:"name"`
		} `json:"labels"`
		User struct {
			Login string `json:"login"`
		} `json:"user"`
		URL      string `json:"html_url"`
		Comments int    `json:"comments"`
	}
	issue := fmt.Sprintf("%s/issues/%d", repo, number)
	if err := c.do(ctx, base, token, http.MethodGet, issue, nil, &raw); err != nil {
		return scm.Issue{}, err
	}
	out := scm.Issue{Title: raw.Title, Body: raw.Body, State: raw.State, Author: raw.User.Login, URL: raw.URL, Labels: []string{}}
	for _, l := range raw.Labels {
		out.Labels = append(out.Labels, l.Name)
	}
	out.Comments, err = c.lastComments(ctx, base, token, issue, raw.Comments)
	return out, err
}

// lastComments lê as duas últimas páginas: a última pode ter um só comentário.
func (c *Client) lastComments(ctx context.Context, base, token, issue string, total int) ([]scm.IssueComment, error) {
	out := []scm.IssueComment{}
	last := (total + scm.MaxIssueComments - 1) / scm.MaxIssueComments
	for page := max(last-1, 1); page <= last; page++ {
		var raw []ghComment
		path := fmt.Sprintf("%s/comments?per_page=%d&page=%d", issue, scm.MaxIssueComments, page)
		if err := c.do(ctx, base, token, http.MethodGet, path, nil, &raw); err != nil {
			return nil, err
		}
		for _, r := range raw {
			out = append(out, scm.IssueComment{Author: r.User.Login, Body: r.Body, CreatedAt: r.CreatedAt})
		}
	}
	return out[max(len(out)-scm.MaxIssueComments, 0):], nil
}
