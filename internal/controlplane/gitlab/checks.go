package gitlab

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"remote-agents/internal/controlplane/scm"
)

// finished diz se o pipeline acabou.
func finished(status string) bool {
	return slices.Contains([]string{"success", "failed", "canceled", "skipped"}, status)
}

type pipeline struct {
	ID     int64  `json:"id"`
	SHA    string `json:"sha"`
	Ref    string `json:"ref"`
	Status string `json:"status"`
}

// GetChecks lê o pipeline do MR, se ele é do commit da ponta.
func (c *Client) GetChecks(ctx context.Context, base, token, project string, change scm.Change) (scm.Checks, error) {
	var mr struct {
		Pipeline *pipeline `json:"head_pipeline"`
	}
	if err := c.do(ctx, base, token, http.MethodGet, changePath(project, change.IID), nil, &mr); err != nil {
		return scm.Checks{}, err
	}
	if mr.Pipeline == nil {
		return scm.Checks{State: scm.ChecksNone}, nil
	}
	p := *mr.Pipeline
	ours, err := c.pipelineOf(ctx, base, token, project, p, change)
	if err != nil {
		return scm.Checks{}, err
	}
	switch {
	case !ours: // é de um commit anterior: o deste ainda não começou
		return scm.Checks{State: scm.ChecksNone}, nil
	case p.Status == "success":
		return scm.Checks{State: scm.ChecksPassed}, nil
	case p.Status == "failed":
		return c.failedJobs(ctx, base, token, project, p.ID)
	case p.Status == "canceled":
		return scm.Checks{State: scm.ChecksAborted, Reason: "o pipeline foi cancelado"}, nil
	case p.Status == "skipped":
		return scm.Checks{State: scm.ChecksNone}, nil
	}
	return scm.Checks{State: scm.ChecksRunning}, nil
}

// pipelineOf diz se o pipeline é da ponta do MR. O de resultado mesclado roda num commit
// que o GitLab cria juntando a ponta ao destino.
func (c *Client) pipelineOf(ctx context.Context, base, token, project string, p pipeline, change scm.Change) (bool, error) {
	if p.SHA == change.Head {
		return true, nil
	}
	if p.Ref != fmt.Sprintf("refs/merge-requests/%d/merge", change.IID) {
		return false, nil
	}
	var commit struct {
		Parents []string `json:"parent_ids"`
	}
	path := "/projects/" + url.PathEscape(project) + "/repository/commits/" + url.PathEscape(p.SHA)
	err := c.do(ctx, base, token, http.MethodGet, path, nil, &commit)
	return slices.Contains(commit.Parents, change.Head), err
}

// failedJobs separa os jobs que falharam por causa do código dos que o GitLab diz que
// falharam por outro motivo.
func (c *Client) failedJobs(ctx context.Context, base, token, project string, id int64) (scm.Checks, error) {
	const perPage = 100
	out := scm.Checks{State: scm.ChecksAborted, Reason: "o pipeline falhou sem um job com log neste projeto"}
	for page := 1; ; page++ {
		var jobs []struct {
			ID           int64  `json:"id"`
			Name         string `json:"name"`
			WebURL       string `json:"web_url"`
			AllowFailure bool   `json:"allow_failure"`
			Reason       string `json:"failure_reason"`
		}
		path := fmt.Sprintf("/projects/%s/pipelines/%d/jobs?scope[]=failed&page=%d&per_page=%d", url.PathEscape(project), id, page, perPage)
		if err := c.do(ctx, base, token, http.MethodGet, path, nil, &jobs); err != nil {
			return scm.Checks{}, err
		}
		for _, j := range jobs {
			switch {
			case j.AllowFailure: // não reprova o pipeline
			case j.Reason == "" || j.Reason == "script_failure" || j.Reason == "unknown_failure":
				out.State, out.Reason = scm.ChecksFailed, ""
				out.Jobs = append(out.Jobs, scm.FailedJob{ID: strconv.FormatInt(j.ID, 10), Name: j.Name, URL: j.WebURL})
			case out.State != scm.ChecksFailed:
				out.Reason = "o GitLab diz que a falha não é do código: " + strings.ReplaceAll(j.Reason, "_", " ")
			}
		}
		if len(jobs) < perPage {
			return out, nil
		}
	}
}

// JobLog baixa o fim do log de um job.
func (c *Client) JobLog(ctx context.Context, base, token, project, job string, limit int) ([]byte, error) {
	header := http.Header{}
	header.Set("PRIVATE-TOKEN", token)
	path := fmt.Sprintf("/api/v4/projects/%s/jobs/%s/trace", url.PathEscape(project), url.PathEscape(job))
	return c.api.Tail(ctx, strings.TrimRight(base, "/")+path, header, limit)
}

// defaultPipeline é o arquivo do pipeline quando o projeto não escolhe outro.
const defaultPipeline = ".gitlab-ci.yml"

// PipelineVersion junta o arquivo do pipeline e a pasta .gitlab/ci, onde ele costuma
// buscar o resto.
func (c *Client) PipelineVersion(ctx context.Context, base, token, project, commit string) (string, error) {
	root := "/projects/" + url.PathEscape(project)
	var p struct {
		Path string `json:"ci_config_path"`
	}
	if err := c.do(ctx, base, token, http.MethodGet, root, nil, &p); err != nil {
		return "", err
	}
	file := p.Path
	if file == "" || strings.Contains(file, "@") || strings.Contains(file, "://") {
		file = defaultPipeline // o de outro projeto o agente não muda
	}
	var blob struct {
		ID string `json:"blob_id"`
	}
	err := c.do(ctx, base, token, http.MethodGet, root+"/repository/files/"+url.PathEscape(file)+"?ref="+url.QueryEscape(commit), nil, &blob)
	if err != nil && scm.StatusOf(err) != http.StatusNotFound {
		return "", err
	}
	version := file + "=" + blob.ID
	const perPage = 100
	for page := 1; ; page++ {
		var tree []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		}
		path := fmt.Sprintf("%s/repository/tree?path=.gitlab&ref=%s&page=%d&per_page=%d", root, url.QueryEscape(commit), page, perPage)
		err := c.do(ctx, base, token, http.MethodGet, path, nil, &tree)
		if err != nil && scm.StatusOf(err) != http.StatusNotFound {
			return "", err
		}
		for _, entry := range tree {
			if entry.Name == "ci" {
				return version + " .gitlab/ci=" + entry.ID, nil
			}
		}
		if len(tree) < perPage {
			return version, nil
		}
	}
}
