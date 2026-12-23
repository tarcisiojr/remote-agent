package gitlab

import (
	"cmp"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"remote-agents/internal/controlplane/scm"
)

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
		CreatedAt    string `json:"created_at"`
		// Status e Ref só vêm nos pipelines.
		Status string `json:"status"`
		Ref    string `json:"ref"`
		// Os seguintes só vêm nos merge requests. OldRev, só com commits novos.
		SourceBranch    string `json:"source_branch"`
		SourceProjectID int    `json:"source_project_id"`
		TargetProjectID int    `json:"target_project_id"`
		Draft           bool   `json:"draft"`
		OldRev          string `json:"oldrev"`
		LastCommit      struct {
			ID string `json:"id"`
		} `json:"last_commit"`
	} `json:"object_attributes"`
	Labels  []label `json:"labels"`
	Changes struct {
		Labels struct {
			Previous []label `json:"previous"`
			Current  []label `json:"current"`
		} `json:"labels"`
		Draft struct {
			Previous bool `json:"previous"`
			Current  bool `json:"current"`
		} `json:"draft"`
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

// entered são as colunas em que o cartão pode ter entrado: as das labels novas,
// Closed, e Open quando a issue abriu ou perdeu uma label. Arrastar no quadro
// usa o mesmo serviço do GitLab que mudar as labels, e o evento é o mesmo.
func entered(p payload, gained []string) []string {
	out := []string{}
	for _, l := range gained {
		out = append(out, labelColumn(l))
	}
	now, lost := titles(p.Changes.Labels.Current), false
	for _, l := range titles(p.Changes.Labels.Previous) {
		lost = lost || !containsFold(now, l)
	}
	switch action := p.ObjectAttributes.Action; {
	case action == "close":
		return []string{closedColumn}
	case action == "open" || action == "reopen" || lost:
		out = append(out, openColumn)
	}
	return out
}

// hookTime lê uma data de webhook: conforme a versão, o GitLab a escreve de um jeito ou do
// outro. Zero, ele não a mandou.
func hookTime(text string) time.Time {
	for _, layout := range []string{time.RFC3339, "2006-01-02 15:04:05 MST", "2006-01-02 15:04:05 -0700"} {
		if at, err := time.Parse(layout, text); err == nil {
			return at.UTC()
		}
	}
	return time.Time{}
}

// verifyHook confere, em tempo constante, o segredo que o GitLab envia.
func verifyHook(secret scm.HookSecret, header http.Header, _ []byte) bool {
	sum := sha256.Sum256([]byte(header.Get("X-Gitlab-Token")))
	return subtle.ConstantTimeCompare([]byte(hex.EncodeToString(sum[:])), []byte(secret.Hash)) == 1
}

// changeEvent é o MR que abriu, saiu de rascunho ou recebeu commits; nil, foi outra
// mudança, como a do título.
func changeEvent(p payload) any {
	a, kind := p.ObjectAttributes, ""
	switch {
	case a.Action == "open" || a.Action == "reopen":
		kind = scm.ChangeOpened
	case a.Action == "update" && p.Changes.Draft.Previous && !p.Changes.Draft.Current:
		kind = scm.ChangeReady
	case a.Action == "update" && a.OldRev != "":
		kind = scm.ChangePushed
	default:
		return nil
	}
	return &scm.ChangeEvent{Project: p.Project.Path, IID: a.IID, Kind: kind, Head: a.LastCommit.ID, Draft: a.Draft, Fork: a.SourceProjectID != a.TargetProjectID}
}

// parseHook interpreta o corpo de um webhook do GitLab (ver scm.Provider).
func parseHook(_ http.Header, body []byte) (any, error) {
	var p payload
	if err := json.Unmarshal(body, &p); err != nil {
		return nil, fmt.Errorf("webhook do GitLab inválido: %w", err)
	}
	switch p.ObjectKind {
	case "issue":
		a := p.ObjectAttributes
		ev := &scm.IssueEvent{
			Project: p.Project.Path, IID: a.IID, Title: a.Title, Description: a.Description, URL: a.URL,
			Opened: a.Action == "open" || a.Action == "reopen", Author: p.User.Username, Opener: p.opener(a.AuthorID),
		}
		// "update" também vem quando muda o título: só as labels novas contam.
		prev := titles(p.Changes.Labels.Previous)
		for _, label := range titles(p.Labels) {
			if ev.Opened || containsFold(titles(p.Changes.Labels.Current), label) && !containsFold(prev, label) {
				ev.Labels = append(ev.Labels, label)
			}
		}
		ev.Entered = entered(p, ev.Labels)
		return ev, nil
	case "merge_request":
		a := p.ObjectAttributes
		if a.Action != "merge" && a.Action != "close" {
			return changeEvent(p), nil
		}
		ev := &scm.CloseEvent{Project: p.Project.Path, MRIID: a.IID, URL: a.URL, Merged: a.Action == "merge", Author: p.User.Username}
		if a.SourceProjectID == a.TargetProjectID {
			ev.Branch = a.SourceBranch
		}
		return ev, nil
	case "pipeline":
		if !finished(p.ObjectAttributes.Status) {
			return nil, nil
		}
		// Num pipeline de MR, ref é uma referência do servidor, e não o branch.
		return &scm.CheckEvent{Project: p.Project.Path, Branch: cmp.Or(p.MergeRequest.SourceBranch, p.ObjectAttributes.Ref)}, nil
	case "note":
		if p.ObjectAttributes.NoteableType == "Issue" {
			return &scm.NoteEvent{
				Project: p.Project.Path, IssueIID: p.Issue.IID, Title: p.Issue.Title, Description: p.Issue.Description, URL: p.Issue.URL, Opener: p.opener(p.Issue.AuthorID),
				Author: p.User.Username, Body: p.ObjectAttributes.Note, At: hookTime(p.ObjectAttributes.CreatedAt),
			}, nil
		}
		if p.ObjectAttributes.NoteableType != "MergeRequest" {
			return nil, nil
		}
		return &scm.NoteEvent{
			Project: p.Project.Path, MRIID: p.MergeRequest.IID, Branch: p.MergeRequest.SourceBranch,
			Author: p.User.Username, Body: p.ObjectAttributes.Note, At: hookTime(p.ObjectAttributes.CreatedAt),
		}, nil
	}
	return nil, nil
}
