package gitlab

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"time"

	"remote-agents/internal/controlplane/scm"
)

// GetIssue lê a issue e os comentários mais recentes, sem as notas do sistema
// ("mudou a label", "fechou").
func (c *Client) GetIssue(ctx context.Context, base, token, project string, iid int) (scm.Issue, error) {
	var raw struct {
		Title       string   `json:"title"`
		Description string   `json:"description"`
		State       string   `json:"state"`
		Labels      []string `json:"labels"`
		Author      struct {
			Username string `json:"username"`
		} `json:"author"`
		URL      string    `json:"web_url"`
		ClosedAt time.Time `json:"closed_at"`
	}
	issue := fmt.Sprintf("/projects/%s/issues/%d", url.PathEscape(project), iid)
	if err := c.do(ctx, base, token, http.MethodGet, issue, nil, &raw); err != nil {
		return scm.Issue{}, err
	}
	state := scm.IssueOpen
	if raw.State == "closed" {
		state = scm.IssueClosed
	}
	out := scm.Issue{Title: raw.Title, Body: raw.Description, State: state, Author: raw.Author.Username, URL: raw.URL, ClosedAt: raw.ClosedAt, Labels: append([]string{}, raw.Labels...)}
	var notes []struct {
		Author struct {
			Username string `json:"username"`
		} `json:"author"`
		Body      string    `json:"body"`
		System    bool      `json:"system"`
		CreatedAt time.Time `json:"created_at"`
	}
	path := fmt.Sprintf("%s/notes?sort=desc&order_by=created_at&per_page=%d", issue, 2*scm.MaxIssueComments)
	if err := c.do(ctx, base, token, http.MethodGet, path, nil, &notes); err != nil {
		return scm.Issue{}, err
	}
	out.Comments = []scm.IssueComment{}
	for _, n := range notes {
		if !n.System && len(out.Comments) < scm.MaxIssueComments {
			out.Comments = append(out.Comments, scm.IssueComment{Author: n.Author.Username, Body: n.Body, CreatedAt: n.CreatedAt})
		}
	}
	slices.Reverse(out.Comments)
	return out, nil
}

// ClosingChanges são os MRs abertos que fecham a issue quando forem aceitos.
func (c *Client) ClosingChanges(ctx context.Context, base, token, project string, iid int) ([]scm.ClosingChange, error) {
	var raw []struct {
		IID       int       `json:"iid"`
		URL       string    `json:"web_url"`
		State     string    `json:"state"`
		CreatedAt time.Time `json:"created_at"`
	}
	path := fmt.Sprintf("/projects/%s/issues/%d/closed_by?per_page=100", url.PathEscape(project), iid)
	if err := c.do(ctx, base, token, http.MethodGet, path, nil, &raw); err != nil {
		return nil, err
	}
	out := []scm.ClosingChange{}
	for _, mr := range raw {
		if mr.State == "opened" {
			out = append(out, scm.ClosingChange{Number: mr.IID, URL: mr.URL, CreatedAt: mr.CreatedAt})
		}
	}
	return out, nil
}
