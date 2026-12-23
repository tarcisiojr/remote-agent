package gitlab

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"remote-agents/internal/controlplane/scm"
)

// maintainerLevel é o nível de acesso de quem administra um projeto no GitLab.
const maintainerLevel = 40

func changePath(project string, iid int) string {
	return fmt.Sprintf("/projects/%s/merge_requests/%d", url.PathEscape(project), iid)
}

// GetChange lê o MR.
func (c *Client) GetChange(ctx context.Context, base, token, project string, iid int) (scm.Change, error) {
	var mr struct {
		IID          int    `json:"iid"`
		Title        string `json:"title"`
		Description  string `json:"description"`
		WebURL       string `json:"web_url"`
		State        string `json:"state"`
		Draft        bool   `json:"draft"`
		SHA          string `json:"sha"`
		SourceBranch string `json:"source_branch"`
		TargetBranch string `json:"target_branch"`
		SourceID     int    `json:"source_project_id"`
		TargetID     int    `json:"target_project_id"`
		Author       struct {
			Username string `json:"username"`
		} `json:"author"`
		// Diff vem vazio enquanto o GitLab ainda calcula o diff.
		Diff struct {
			Base  string `json:"base_sha"`
			Start string `json:"start_sha"`
			Head  string `json:"head_sha"`
		} `json:"diff_refs"`
	}
	if err := c.do(ctx, base, token, http.MethodGet, changePath(project, iid), nil, &mr); err != nil {
		return scm.Change{}, err
	}
	if mr.Diff.Head == "" || mr.Diff.Head != mr.SHA {
		return scm.Change{}, fmt.Errorf("o GitLab ainda não calculou o diff do MR !%d", iid)
	}
	return scm.Change{
		IID: iid, Title: mr.Title, Description: mr.Description, URL: mr.WebURL, Author: mr.Author.Username,
		SourceBranch: mr.SourceBranch, TargetBranch: mr.TargetBranch, Head: mr.Diff.Head, Base: mr.Diff.Base, Start: mr.Diff.Start,
		Draft: mr.Draft, Open: mr.State == "opened", Fork: mr.SourceID != mr.TargetID, Ref: fmt.Sprintf("refs/merge-requests/%d/head", iid),
	}, nil
}

// ChangeFiles lê o diff do MR.
func (c *Client) ChangeFiles(ctx context.Context, base, token, project string, iid, limit int) ([]scm.FileDiff, error) {
	const perPage = 50
	out, size := []scm.FileDiff{}, 0
	for page := 1; ; page++ {
		var files []struct {
			NewPath   string `json:"new_path"`
			OldPath   string `json:"old_path"`
			Diff      string `json:"diff"`
			Collapsed bool   `json:"collapsed"`
			TooLarge  bool   `json:"too_large"`
		}
		path := fmt.Sprintf("%s/diffs?unidiff=true&page=%d&per_page=%d", changePath(project, iid), page, perPage)
		if err := c.do(ctx, base, token, http.MethodGet, path, nil, &files); err != nil {
			return nil, err
		}
		for _, f := range files {
			if size += len(f.NewPath) + len(f.Diff); size > limit {
				return nil, scm.ErrChangeTooLarge
			}
			out = append(out, scm.FileDiff{Path: f.NewPath, OldPath: f.OldPath, Patch: f.Diff, Omitted: f.Collapsed || f.TooLarge})
		}
		if len(files) < perPage {
			return out, nil
		}
	}
}

// ThreadsBlockMerge diz se o projeto só mescla com as conversas resolvidas.
func (c *Client) ThreadsBlockMerge(ctx context.Context, base, token, project, _ string) (bool, error) {
	var p struct {
		Resolved *bool `json:"only_allow_merge_if_all_discussions_are_resolved"`
	}
	if err := c.do(ctx, base, token, http.MethodGet, "/projects/"+url.PathEscape(project), nil, &p); err != nil {
		return true, err
	}
	return p.Resolved == nil || *p.Resolved, nil // sem o campo, não dá para saber
}

// PutChangeNote publica ou troca um comentário do MR.
func (c *Client) PutChangeNote(ctx context.Context, base, token, project string, iid int, id, text string) (string, error) {
	method, path := http.MethodPost, changePath(project, iid)+"/notes"
	if id != "" {
		method, path = http.MethodPut, path+"/"+url.PathEscape(id)
	}
	var note struct {
		ID int64 `json:"id"`
	}
	err := c.do(ctx, base, token, method, path, map[string]string{"body": plainText(text)}, &note)
	return strconv.FormatInt(note.ID, 10), err
}

// PutLineComment publica ou troca um comentário na linha. O que não vale mais tem a
// conversa resolvida.
func (c *Client) PutLineComment(ctx context.Context, base, token, project string, change scm.Change, lc scm.LineComment) (scm.LineComment, error) {
	path := changePath(project, change.IID) + "/discussions"
	if lc.ID != "" {
		path += "/" + url.PathEscape(lc.Thread)
		err := c.do(ctx, base, token, http.MethodPut, path+"/notes/"+url.PathEscape(lc.ID), map[string]string{"body": plainText(lc.Text)}, nil)
		if err != nil || !lc.Settled {
			return lc, err
		}
		// O texto já diz que não vale mais: a recusa de resolver não é uma falha.
		if err := c.do(ctx, base, token, http.MethodPut, path, map[string]bool{"resolved": true}, nil); err != nil && scm.StatusOf(err) == 0 {
			return lc, err
		}
		return lc, nil
	}
	old := lc.OldPath
	if old == "" {
		old = lc.Path
	}
	var thread struct {
		ID    string `json:"id"`
		Notes []struct {
			ID int64 `json:"id"`
		} `json:"notes"`
	}
	body := map[string]any{"body": plainText(lc.Text), "position": map[string]any{
		"position_type": "text", "base_sha": change.Base, "start_sha": change.Start, "head_sha": change.Head,
		"new_path": lc.Path, "old_path": old, "new_line": lc.Line,
	}}
	if err := c.do(ctx, base, token, http.MethodPost, path, body, &thread); err != nil {
		return lc, err
	}
	if len(thread.Notes) == 0 {
		return lc, fmt.Errorf("o GitLab não devolveu o comentário publicado")
	}
	lc.ID, lc.Thread = strconv.FormatInt(thread.Notes[0].ID, 10), thread.ID
	return lc, nil
}

// Maintains diz se o usuário é maintainer ou owner do projeto.
func (c *Client) Maintains(ctx context.Context, base, token, project, username string) (bool, error) {
	var members []struct {
		Username string `json:"username"`
		Level    int    `json:"access_level"`
		State    string `json:"state"`
	}
	path := "/projects/" + url.PathEscape(project) + "/members/all?per_page=100&query=" + url.QueryEscape(username)
	if err := c.do(ctx, base, token, http.MethodGet, path, nil, &members); err != nil {
		return false, err
	}
	for _, m := range members {
		if strings.EqualFold(m.Username, username) && m.Level >= maintainerLevel && m.State == "active" {
			return true, nil
		}
	}
	return false, nil
}
