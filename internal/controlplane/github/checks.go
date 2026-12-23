package github

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"remote-agents/internal/controlplane/scm"
)

// Este arquivo lê o GitHub Actions. O CI de fora, que só publica um status no commit, não
// tem log na API e fica de fora.

type workflowRun struct {
	ID         int64  `json:"id"`
	WorkflowID int64  `json:"workflow_id"`
	Event      string `json:"event"`
	HeadBranch string `json:"head_branch"`
	HeadSHA    string `json:"head_sha"`
	Status     string `json:"status"`
	Conclusion string `json:"conclusion"`
	Repository struct {
		FullName string `json:"full_name"`
	} `json:"head_repository"`
}

// aborted são as conclusões que não falam do código, como são contadas.
var aborted = map[string]string{
	"cancelled":       "a execução foi cancelada",
	"timed_out":       "a execução passou do tempo",
	"startup_failure": "a execução não chegou a começar",
	"stale":           "o GitHub desistiu da execução",
	"action_required": "a execução espera a aprovação de uma pessoa",
}

// GetChecks lê as execuções do GitHub Actions no commit da ponta.
func (c *Client) GetChecks(ctx context.Context, base, token, project string, change scm.Change) (scm.Checks, error) {
	runs, err := c.workflowRuns(ctx, base, token, project, change)
	if err != nil {
		return scm.Checks{}, err
	}
	if len(runs) == 0 {
		return scm.Checks{State: scm.ChecksNone}, nil
	}
	for _, run := range runs {
		if run.Status != "completed" {
			return scm.Checks{State: scm.ChecksRunning}, nil
		}
	}
	out := scm.Checks{State: scm.ChecksPassed}
	for _, run := range runs {
		reason := aborted[run.Conclusion]
		if run.Conclusion == "failure" {
			jobs, err := c.failedJobs(ctx, base, token, project, run.ID)
			if err != nil {
				return scm.Checks{}, err
			}
			out.Jobs = append(out.Jobs, jobs...)
			reason = "o job falhou antes de rodar os passos dele"
		}
		if reason != "" {
			out.State, out.Reason = scm.ChecksAborted, reason
		}
	}
	if len(out.Jobs) > 0 {
		out.State, out.Reason = scm.ChecksFailed, ""
	}
	return out, nil
}

// workflowRuns traz a última execução de cada workflow no commit, por evento.
func (c *Client) workflowRuns(ctx context.Context, base, token, project string, change scm.Change) ([]workflowRun, error) {
	const perPage = 100
	repo, err := repoPath(project)
	if err != nil {
		return nil, err
	}
	type key struct {
		workflow int64
		event    string
	}
	last, order := map[key]workflowRun{}, []key{}
	for page := 1; ; page++ {
		var list struct {
			Runs []workflowRun `json:"workflow_runs"`
		}
		path := fmt.Sprintf("%s/actions/runs?head_sha=%s&page=%d&per_page=%d", repo, url.QueryEscape(change.Head), page, perPage)
		if err := c.do(ctx, base, token, http.MethodGet, path, nil, &list); err != nil {
			return nil, err
		}
		for _, run := range list.Runs {
			// O mesmo commit pode estar noutro branch ou num fork.
			if run.HeadSHA != change.Head || run.HeadBranch != change.SourceBranch || !strings.EqualFold(run.Repository.FullName, project) {
				continue
			}
			k := key{run.WorkflowID, run.Event}
			old, seen := last[k]
			if !seen {
				order = append(order, k)
			}
			if run.ID > old.ID {
				last[k] = run
			}
		}
		if len(list.Runs) < perPage {
			break
		}
	}
	out := make([]workflowRun, 0, len(order))
	for _, k := range order {
		out = append(out, last[k])
	}
	return out, nil
}

// failedJobs traz os jobs em que um passo do repositório falhou. O que o GitHub faz antes
// deles, como preparar a máquina, não é do código.
func (c *Client) failedJobs(ctx context.Context, base, token, project string, run int64) ([]scm.FailedJob, error) {
	const perPage = 100
	repo, err := repoPath(project)
	if err != nil {
		return nil, err
	}
	out := []scm.FailedJob{}
	for page := 1; ; page++ {
		var list struct {
			Jobs []struct {
				ID         int64  `json:"id"`
				Name       string `json:"name"`
				URL        string `json:"html_url"`
				Conclusion string `json:"conclusion"`
				Steps      []struct {
					Name       string `json:"name"`
					Conclusion string `json:"conclusion"`
				} `json:"steps"`
			} `json:"jobs"`
		}
		path := fmt.Sprintf("%s/actions/runs/%d/jobs?filter=latest&page=%d&per_page=%d", repo, run, page, perPage)
		if err := c.do(ctx, base, token, http.MethodGet, path, nil, &list); err != nil {
			return nil, err
		}
		for _, job := range list.Jobs {
			if job.Conclusion != "failure" {
				continue
			}
			for _, step := range job.Steps {
				if step.Conclusion == "failure" && step.Name != "Set up job" && step.Name != "Initialize containers" {
					out = append(out, scm.FailedJob{ID: strconv.FormatInt(job.ID, 10), Name: job.Name, Step: step.Name, URL: job.URL})
					break
				}
			}
		}
		if len(list.Jobs) < perPage {
			return out, nil
		}
	}
}

// JobLog baixa o fim do log de um job. O GitHub o guarda em outro servidor.
func (c *Client) JobLog(ctx context.Context, base, token, project, job string, limit int) ([]byte, error) {
	repo, err := repoPath(project)
	if err != nil {
		return nil, err
	}
	return c.api.Tail(ctx, apiURL(base)+repo+"/actions/jobs/"+url.PathEscape(job)+"/logs", headers(token), limit)
}

// PipelineVersion junta as pastas .github/workflows e .github/actions.
func (c *Client) PipelineVersion(ctx context.Context, base, token, project, commit string) (string, error) {
	repo, err := repoPath(project)
	if err != nil {
		return "", err
	}
	var entries []struct {
		Name string `json:"name"`
		SHA  string `json:"sha"`
	}
	err = c.do(ctx, base, token, http.MethodGet, repo+"/contents/.github?ref="+url.QueryEscape(commit), nil, &entries)
	if err != nil && scm.StatusOf(err) != http.StatusNotFound {
		return "", err
	}
	version := ""
	for _, e := range entries {
		if e.Name == "workflows" || e.Name == "actions" {
			version += e.Name + "=" + e.SHA + " "
		}
	}
	return strings.TrimSpace(version), nil
}
