package github

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"remote-agents/internal/controlplane/scm"
)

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
		CreatedAt time.Time `json:"created_at"`
		Body      string    `json:"body"`
		Path      string    `json:"path"`
		Line      int       `json:"line"`
		User      struct {
			Login string `json:"login"`
		} `json:"user"`
	} `json:"comment"`
	PullRequest struct {
		Number  int      `json:"number"`
		HTMLURL string   `json:"html_url"`
		Merged  bool     `json:"merged"`
		Draft   bool     `json:"draft"`
		Head    pullHead `json:"head"`
	} `json:"pull_request"`
	WorkflowRun struct {
		HeadBranch     string `json:"head_branch"`
		HeadRepository struct {
			FullName string `json:"full_name"`
		} `json:"head_repository"`
	} `json:"workflow_run"`
}

// verifyHook confere a assinatura (X-Hub-Signature-256) sobre o corpo.
func verifyHook(secret scm.HookSecret, header http.Header, body []byte) bool {
	got, err := hex.DecodeString(strings.TrimPrefix(header.Get("X-Hub-Signature-256"), "sha256="))
	mac := hmac.New(sha256.New, []byte(secret.Value))
	mac.Write(body)
	return err == nil && hmac.Equal(got, mac.Sum(nil))
}

// payloadOf tira o JSON do formulário, que é o content type padrão do GitHub ao
// criar um webhook. A assinatura é sobre o corpo inteiro.
func payloadOf(header http.Header, body []byte) []byte {
	if !strings.HasPrefix(header.Get("Content-Type"), "application/x-www-form-urlencoded") {
		return body
	}
	form, err := url.ParseQuery(string(body))
	if err != nil {
		return body
	}
	return []byte(form.Get("payload"))
}

// parseHook interpreta um webhook do GitHub (ver scm.Provider).
func parseHook(header http.Header, body []byte) (any, error) {
	body = payloadOf(header, body)
	var p payload
	if err := json.Unmarshal(body, &p); err != nil {
		return nil, fmt.Errorf("webhook do GitHub inválido: %w", err)
	}
	comment := &scm.NoteEvent{Project: p.Repository.FullName, Author: p.Comment.User.Login, Body: p.Comment.Body, At: p.Comment.CreatedAt}
	switch header.Get("X-GitHub-Event") + "." + p.Action {
	case "issues.labeled", "issues.opened":
		ev := &scm.IssueEvent{
			Project: p.Repository.FullName, IID: p.Issue.Number, Title: p.Issue.Title, Description: p.Issue.Body,
			URL: p.Issue.HTMLURL, Opened: p.Action == "opened", Author: p.Sender.Login, Opener: p.Issue.User.Login,
		}
		// Uma issue aberta já com labels gera um "labeled" para cada uma.
		if p.Label.Name != "" {
			ev.Labels = []string{p.Label.Name}
		}
		return ev, nil
	case "pull_request.closed":
		return &scm.CloseEvent{
			Project: p.Repository.FullName, MRIID: p.PullRequest.Number, URL: p.PullRequest.HTMLURL, Merged: p.PullRequest.Merged,
			Branch: p.PullRequest.Head.branchIn(p.Repository.FullName), Author: p.Sender.Login,
		}, nil
	case "pull_request.opened", "pull_request.reopened", "pull_request.ready_for_review", "pull_request.synchronize":
		kind := map[string]string{"ready_for_review": scm.ChangeReady, "synchronize": scm.ChangePushed}[p.Action]
		if kind == "" {
			kind = scm.ChangeOpened
		}
		pr := p.PullRequest
		return &scm.ChangeEvent{
			Project: p.Repository.FullName, IID: pr.Number, Kind: kind, Head: pr.Head.SHA, Draft: pr.Draft,
			Fork: pr.Head.branchIn(p.Repository.FullName) == "",
		}, nil
	case "workflow_run.completed":
		run := p.WorkflowRun
		if !strings.EqualFold(run.HeadRepository.FullName, p.Repository.FullName) { // de um fork
			return nil, nil
		}
		return &scm.CheckEvent{Project: p.Repository.FullName, Branch: run.HeadBranch}, nil
	case "issue_comment.created":
		if p.Issue.PullRequest != nil {
			comment.MRIID = p.Issue.Number
			return comment, nil
		}
		comment.IssueIID = p.Issue.Number
		comment.Title, comment.Description, comment.URL, comment.Opener = p.Issue.Title, p.Issue.Body, p.Issue.HTMLURL, p.Issue.User.Login
		return comment, nil
	case "pull_request_review_comment.created":
		comment.MRIID = p.PullRequest.Number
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
