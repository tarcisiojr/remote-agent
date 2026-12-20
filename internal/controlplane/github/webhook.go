package github

import (
	"encoding/json"
	"fmt"
)

// IssueEvent é uma issue que foi aberta ou recebeu uma label.
type IssueEvent struct {
	Project     string
	Number      int
	Title       string
	Description string
	URL         string
	Opened      bool
	Label       string // vazia quando a issue foi aberta
	Sender      string // quem abriu a issue ou pôs a label
	Opener      string // quem escreveu a issue
}

// CommentEvent é um comentário novo num pull request ou numa issue.
type CommentEvent struct {
	Project string
	Number  int
	// Issue indica que o comentário é numa issue.
	Issue bool
	// Os dados da issue e quem a escreveu; vazios nos pull requests.
	Title, Description, URL, Opener string
	// Branch é a origem do PR; vazio nos comentários gerais, que não a trazem.
	Branch string
	// Fork indica que a origem é outro repositório.
	Fork     bool
	Author   string
	Body     string
	Location string // "arquivo:linha" nos comentários de revisão
}

// CloseEvent é um pull request fechado, com ou sem merge.
type CloseEvent struct {
	Project string
	Number  int
	URL     string
	Branch  string // vazio quando a origem é outro repositório
	Merged  bool
	Sender  string // quem fechou
}

type payload struct {
	Action     string `json:"action"`
	Repository struct {
		FullName string `json:"full_name"`
	} `json:"repository"`
	Sender struct {
		Login string `json:"login"`
	} `json:"sender"`
	Label struct {
		Name string `json:"name"`
	} `json:"label"`
	Issue struct {
		Number      int             `json:"number"`
		Title       string          `json:"title"`
		Body        string          `json:"body"`
		HTMLURL     string          `json:"html_url"`
		PullRequest json.RawMessage `json:"pull_request"`
		User        struct {
			Login string `json:"login"`
		} `json:"user"`
	} `json:"issue"`
	Comment struct {
		Body string `json:"body"`
		Path string `json:"path"`
		Line int    `json:"line"`
		User struct {
			Login string `json:"login"`
		} `json:"user"`
	} `json:"comment"`
	PullRequest struct {
		Number  int      `json:"number"`
		HTMLURL string   `json:"html_url"`
		Merged  bool     `json:"merged"`
		Head    pullHead `json:"head"`
	} `json:"pull_request"`
}

// ParseWebhook interpreta um webhook do GitHub; event vem do cabeçalho
// X-GitHub-Event. Devolve *IssueEvent, *CommentEvent, *CloseEvent ou nil para os ignorados.
func ParseWebhook(event string, body []byte) (any, error) {
	var p payload
	if err := json.Unmarshal(body, &p); err != nil {
		return nil, fmt.Errorf("webhook do GitHub inválido: %w", err)
	}
	comment := &CommentEvent{Project: p.Repository.FullName, Author: p.Comment.User.Login, Body: p.Comment.Body}
	switch event + "." + p.Action {
	case "issues.labeled", "issues.opened":
		return &IssueEvent{
			Project: p.Repository.FullName, Number: p.Issue.Number, Title: p.Issue.Title, Description: p.Issue.Body,
			URL: p.Issue.HTMLURL, Opened: p.Action == "opened", Label: p.Label.Name, Sender: p.Sender.Login, Opener: p.Issue.User.Login,
		}, nil
	case "pull_request.closed":
		return &CloseEvent{
			Project: p.Repository.FullName, Number: p.PullRequest.Number, URL: p.PullRequest.HTMLURL, Merged: p.PullRequest.Merged,
			Branch: p.PullRequest.Head.branchIn(p.Repository.FullName), Sender: p.Sender.Login,
		}, nil
	case "issue_comment.created":
		comment.Issue = p.Issue.PullRequest == nil
		comment.Number = p.Issue.Number
		if comment.Issue {
			comment.Title, comment.Description, comment.URL, comment.Opener = p.Issue.Title, p.Issue.Body, p.Issue.HTMLURL, p.Issue.User.Login
		}
		return comment, nil
	case "pull_request_review_comment.created":
		comment.Number = p.PullRequest.Number
		comment.Branch = p.PullRequest.Head.branchIn(p.Repository.FullName)
		comment.Fork = comment.Branch == ""
		comment.Location = p.Comment.Path
		if p.Comment.Line > 0 {
			comment.Location = fmt.Sprintf("%s:%d", p.Comment.Path, p.Comment.Line)
		}
		return comment, nil
	}
	return nil, nil
}
