package gitlab

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"slices"

	"remote-agents/internal/controlplane/scm"
)

// Colunas que todo quadro do GitLab tem, além das de labels.
const (
	columnOpen   = "Open"
	columnClosed = "Closed"
)

// board é um quadro do projeto; cada lista é uma label.
type board struct {
	ID    int    `json:"id"`
	Name  string `json:"name"`
	Lists []struct {
		Label *struct {
			Name string `json:"name"`
		} `json:"label"`
	} `json:"lists"`
}

func (b board) labels() []string {
	names := []string{}
	for _, l := range b.Lists {
		if l.Label != nil {
			names = append(names, l.Label.Name)
		}
	}
	return names
}

func (b board) title() string {
	if b.Name == "" {
		return "quadro"
	}
	return b.Name
}

// issueState é o que importa de uma issue para movê-la.
type issueState struct {
	IID    int      `json:"iid"`
	State  string   `json:"state"`
	Labels []string `json:"labels"`
}

// MoveIssue troca as labels da issue para pô-la na coluna: no GitLab, as
// colunas de um quadro são labels, além de Open e Closed.
func (c *Client) MoveIssue(ctx context.Context, base, token, project string, iid int, column string) ([]string, error) {
	var boards []board
	path := "/projects/" + url.PathEscape(project)
	if err := c.do(ctx, base, token, http.MethodGet, path+"/boards", nil, &boards); err != nil {
		return nil, err
	}
	var issue issueState
	if err := c.do(ctx, base, token, http.MethodGet, fmt.Sprintf("%s/issues/%d", path, iid), nil, &issue); err != nil {
		return nil, err
	}
	change, moved, err := planMove(boards, issue, column)
	if err != nil || change.State == "" && len(change.AddLabels)+len(change.RemoveLabels) == 0 {
		return moved, err
	}
	return moved, c.UpdateIssue(ctx, base, token, project, iid, change)
}

// planMove decide a mudança na issue. Ir para uma lista tira as labels das
// outras listas dos mesmos quadros, como faz arrastar o cartão no GitLab.
func planMove(boards []board, issue issueState, column string) (scm.IssueChange, []string, error) {
	if len(boards) == 0 {
		return scm.IssueChange{}, nil, scm.ErrNoBoard
	}
	var change scm.IssueChange
	reopen := func() {
		if issue.State == "closed" {
			change.State = scm.IssueOpen
		}
	}
	all := boardTitles(boards)
	switch {
	case scm.SameColumn(column, columnClosed):
		if issue.State != "closed" {
			change.State = scm.IssueClosed
		}
		return change, all, nil
	case scm.SameColumn(column, columnOpen):
		change.RemoveLabels = listLabels(boards, issue.Labels, "")
		reopen()
		return change, all, nil
	}
	var target string
	var hit []board
	for _, b := range boards {
		if i := slices.IndexFunc(b.labels(), func(l string) bool { return scm.SameColumn(l, column) }); i >= 0 {
			target, hit = b.labels()[i], append(hit, b)
		}
	}
	if len(hit) == 0 {
		return change, nil, &scm.ColumnError{Column: column, Available: columns(boards)}
	}
	change.RemoveLabels = listLabels(hit, issue.Labels, target)
	if !slices.Contains(issue.Labels, target) {
		change.AddLabels = []string{target}
	}
	reopen()
	return change, boardTitles(hit), nil
}

// listLabels são as labels da issue que são listas dos quadros, menos keep.
func listLabels(boards []board, have []string, keep string) []string {
	out := []string{}
	for _, b := range boards {
		for _, l := range b.labels() {
			if l != keep && slices.Contains(have, l) && !slices.Contains(out, l) {
				out = append(out, l)
			}
		}
	}
	return out
}

func columns(boards []board) []string {
	out := []string{columnOpen}
	for _, b := range boards {
		for _, l := range b.labels() {
			out = scm.AddColumn(out, l)
		}
	}
	return append(out, columnClosed)
}

func boardTitles(boards []board) []string {
	out := []string{}
	for _, b := range boards {
		out = append(out, b.title())
	}
	return out
}
