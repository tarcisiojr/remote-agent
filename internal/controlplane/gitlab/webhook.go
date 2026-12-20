package gitlab

import (
	"encoding/json"
	"fmt"
	"strings"
)

// IssueEvent é uma issue aberta ou alterada.
type IssueEvent struct {
	Project     string
	IID         int
	Title       string
	Description string
	URL         string
	Action      string
	Labels      []string
	// AddedLabels são as labels incluídas nesta alteração (só em "update").
	AddedLabels []string
	Author      string // quem fez a alteração
	Opener      string // quem escreveu a issue; vazio quando não é o Author
}

// HasLabel informa se a issue tem a label (sem diferenciar maiúsculas).
func (e IssueEvent) HasLabel(label string) bool { return containsFold(e.Labels, label) }

// LabelJustAdded informa se a label entrou nesta alteração.
func (e IssueEvent) LabelJustAdded(label string) bool { return containsFold(e.AddedLabels, label) }

// NoteEvent é um comentário num merge request ou, com IssueIID, numa issue.
type NoteEvent struct {
	Project      string
	MRIID        int
	IssueIID     int
	Title        string // da issue, como os dois seguintes
	Description  string
	IssueURL     string
	Opener       string // quem escreveu a issue; vazio quando não é o Author
	SourceBranch string
	Author       string
	Body         string
	URL          string
}

// CloseEvent é um merge request fechado, com ou sem merge.
type CloseEvent struct {
	Project string
	MRIID   int
	URL     string
	Branch  string // vazio quando a origem é outro projeto
	Merged  bool
	Author  string // quem fechou
}

func containsFold(list []string, s string) bool {
	for _, v := range list {
		if strings.EqualFold(v, s) {
			return true
		}
	}
	return false
}

type label struct {
	Title string `json:"title"`
}

type payload struct {
	ObjectKind string `json:"object_kind"`
	Project    struct {
		Path string `json:"path_with_namespace"`
	} `json:"project"`
	User struct {
		ID       int    `json:"id"`
		Username string `json:"username"`
	} `json:"user"`
	ObjectAttributes struct {
		IID          int    `json:"iid"`
		AuthorID     int    `json:"author_id"`
		Title        string `json:"title"`
		Description  string `json:"description"`
		URL          string `json:"url"`
		Action       string `json:"action"`
		Note         string `json:"note"`
		NoteableType string `json:"noteable_type"`
		// Os três seguintes só vêm nos merge requests.
		SourceBranch    string `json:"source_branch"`
		SourceProjectID int    `json:"source_project_id"`
		TargetProjectID int    `json:"target_project_id"`
	} `json:"object_attributes"`
	Labels  []label `json:"labels"`
	Changes struct {
		Labels struct {
			Previous []label `json:"previous"`
			Current  []label `json:"current"`
		} `json:"labels"`
	} `json:"changes"`
	Issue struct {
		IID         int    `json:"iid"`
		AuthorID    int    `json:"author_id"`
		Title       string `json:"title"`
		Description string `json:"description"`
		URL         string `json:"url"`
	} `json:"issue"`
	MergeRequest struct {
		IID          int    `json:"iid"`
		SourceBranch string `json:"source_branch"`
	} `json:"merge_request"`
}

// opener devolve o nome de quem escreveu a issue. O GitLab só manda o id dessa
// pessoa; o nome é conhecido quando foi ela mesma que causou o evento.
func (p payload) opener(authorID int) string {
	if authorID == 0 || authorID != p.User.ID {
		return ""
	}
	return p.User.Username
}

func titles(ls []label) []string {
	out := make([]string, 0, len(ls))
	for _, l := range ls {
		out = append(out, l.Title)
	}
	return out
}

// ParseWebhook interpreta o corpo de um webhook do GitLab. Devolve
// *IssueEvent, *NoteEvent (comentários em MR e issue), *CloseEvent ou nil para eventos ignorados.
func ParseWebhook(body []byte) (any, error) {
	var p payload
	if err := json.Unmarshal(body, &p); err != nil {
		return nil, fmt.Errorf("webhook do GitLab inválido: %w", err)
	}
	switch p.ObjectKind {
	case "issue":
		prev := titles(p.Changes.Labels.Previous)
		var added []string
		for _, cur := range titles(p.Changes.Labels.Current) {
			if !containsFold(prev, cur) {
				added = append(added, cur)
			}
		}
		a := p.ObjectAttributes
		return &IssueEvent{
			Project: p.Project.Path, IID: a.IID, Title: a.Title, Description: a.Description,
			URL: a.URL, Action: a.Action, Labels: titles(p.Labels), AddedLabels: added, Author: p.User.Username, Opener: p.opener(a.AuthorID),
		}, nil
	case "merge_request":
		a := p.ObjectAttributes
		if a.Action != "merge" && a.Action != "close" {
			return nil, nil
		}
		ev := &CloseEvent{Project: p.Project.Path, MRIID: a.IID, URL: a.URL, Merged: a.Action == "merge", Author: p.User.Username}
		if a.SourceProjectID == a.TargetProjectID {
			ev.Branch = a.SourceBranch
		}
		return ev, nil
	case "note":
		if p.ObjectAttributes.NoteableType == "Issue" {
			return &NoteEvent{
				Project: p.Project.Path, IssueIID: p.Issue.IID, Title: p.Issue.Title, Description: p.Issue.Description, IssueURL: p.Issue.URL, Opener: p.opener(p.Issue.AuthorID),
				Author: p.User.Username, Body: p.ObjectAttributes.Note, URL: p.ObjectAttributes.URL,
			}, nil
		}
		if p.ObjectAttributes.NoteableType != "MergeRequest" {
			return nil, nil
		}
		return &NoteEvent{
			Project: p.Project.Path, MRIID: p.MergeRequest.IID, SourceBranch: p.MergeRequest.SourceBranch,
			Author: p.User.Username, Body: p.ObjectAttributes.Note, URL: p.ObjectAttributes.URL,
		}, nil
	}
	return nil, nil
}
