package github

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"remote-agents/internal/controlplane/scm"
)

// maxProbedRepos limita quantos repositórios são sondados por conferência.
const maxProbedRepos = 3

// Textos de quando o token não alcança uma ação.
const (
	boardsFineGrained = "Com token fine-grained, o agente só move cartões em projetos de organização, com a permissão Projects da organização. " +
		"Para projetos da sua conta pessoal, use um token clássico com o escopo project."
	workflowsFineGrained = "Para o agente mudar arquivos em .github/workflows, o token precisa da permissão Workflows. " +
		"Ela não pode ser conferida sem uso."
	noRepos = "Conferida nos repositórios das suas automações; ainda não há nenhuma neste servidor."
)

// Permissions confere o que o token permite. Num token clássico, os escopos vêm
// no cabeçalho X-OAuth-Scopes. Num fine-grained, as permissões valem por
// repositório e não há consulta: cada uma é sondada com um pedido incompleto,
// que o GitHub recusa com 403 sem a permissão e com 422 com ela, sem criar nada.
func (c *Client) Permissions(ctx context.Context, base, token string, repos []string) (scm.TokenReport, error) {
	if strings.HasPrefix(token, "ghu_") {
		return c.appReport(ctx, base, token, repos)
	}
	header, err := c.api.DoHeader(ctx, http.MethodGet, apiURL(base)+"/user", headers(token), nil, nil)
	if err != nil {
		return scm.TokenReport{}, err
	}
	if scopes, ok := header[http.CanonicalHeaderKey("X-OAuth-Scopes")]; ok && !strings.HasPrefix(token, "github_pat_") {
		return classicReport(strings.Join(scopes, ",")), nil
	}
	return c.fineGrainedReport(ctx, base, token, repos), nil
}

// classicReport traduz os escopos de um token clássico.
func classicReport(header string) scm.TokenReport {
	scopes := []string{}
	for s := range strings.SplitSeq(header, ",") {
		if s = strings.TrimSpace(s); s != "" {
			scopes = append(scopes, s)
		}
	}
	has := func(s string) bool { return slices.Contains(scopes, s) }
	repo := scm.Permission{State: scm.PermissionGranted, Detail: "Escopo repo."}
	switch {
	case has("repo"):
	case has("public_repo"):
		repo.Detail = "Escopo public_repo: só repositórios públicos."
	default:
		repo = scm.Permission{State: scm.PermissionMissing, Detail: "Inclua o escopo repo."}
	}
	perms := []scm.Permission{}
	for _, key := range []string{scm.KeyContents, scm.KeyMergeRequests, scm.KeyIssues} {
		p := repo
		p.Key = key
		perms = append(perms, p)
	}
	boards := scm.Permission{Key: scm.KeyBoards, State: scm.PermissionGranted, Detail: "Escopo project."}
	if !has("project") {
		boards = scm.Permission{Key: scm.KeyBoards, State: scm.PermissionMissing, Detail: "Inclua o escopo project para o agente mover cartões no GitHub Projects."}
	}
	actions := repo
	actions.Key = scm.KeyActions
	workflows := scm.Permission{Key: scm.KeyWorkflows, State: scm.PermissionGranted, Detail: "Escopo workflow."}
	if !has("workflow") {
		workflows = scm.Permission{Key: scm.KeyWorkflows, State: scm.PermissionMissing, Detail: "Inclua o escopo workflow para o agente mudar arquivos em .github/workflows."}
	}
	return scm.TokenReport{Kind: "clássico", Permissions: append(perms, boards, workflows, actions)}
}

// probes são os pedidos incompletos que revelam cada permissão.
var probes = []struct{ key, path string }{
	{scm.KeyContents, "/git/refs"},
	{scm.KeyMergeRequests, "/pulls"},
	{scm.KeyIssues, "/issues"},
}

func (c *Client) fineGrainedReport(ctx context.Context, base, token string, repos []string) scm.TokenReport {
	if len(repos) > maxProbedRepos {
		repos = repos[:maxProbedRepos]
	}
	perms := []scm.Permission{}
	for _, p := range probes {
		perms = append(perms, c.probe(ctx, base, token, p.key, p.path, repos))
	}
	perms = append(perms,
		scm.Permission{Key: scm.KeyBoards, State: scm.PermissionUnknown, Detail: boardsFineGrained},
		scm.Permission{Key: scm.KeyWorkflows, State: scm.PermissionUnknown, Detail: workflowsFineGrained},
		c.probeActions(ctx, base, token, repos),
	)
	return scm.TokenReport{Kind: "fine-grained", Permissions: perms}
}

// probe sonda a permissão de escrita com um pedido incompleto.
func (c *Client) probe(ctx context.Context, base, token, key, path string, repos []string) scm.Permission {
	return probeEach(key, "leitura e escrita", repos, func(repo string) int {
		return probed(c.do(ctx, base, token, http.MethodPost, repo+path, struct{}{}, nil))
	})
}

// probeActions confere a leitura do GitHub Actions, que é uma consulta comum.
func (c *Client) probeActions(ctx context.Context, base, token string, repos []string) scm.Permission {
	return probeEach(scm.KeyActions, "leitura", repos, func(repo string) int {
		err := c.do(ctx, base, token, http.MethodGet, repo+"/actions/runs?per_page=1", nil, nil)
		if err == nil {
			return http.StatusUnprocessableEntity // o que as outras sondas recebem com a permissão
		}
		return probed(err)
	})
}

// probed é o status que diz se há a permissão. O limite de uso também é um 403, e não diz.
func probed(err error) int {
	if errors.Is(err, scm.ErrRateLimited) {
		return 0
	}
	return scm.StatusOf(err)
}

// probeEach sonda uma permissão em cada repositório: falta se faltar em algum.
func probeEach(key, access string, repos []string, status func(repo string) int) scm.Permission {
	if len(repos) == 0 {
		return scm.Permission{Key: key, State: scm.PermissionUnknown, Detail: noRepos}
	}
	var missing, unknown []string
	for _, project := range repos {
		code := 0
		if repo, err := repoPath(project); err == nil {
			code = status(repo)
		}
		switch code {
		case http.StatusUnprocessableEntity:
		case http.StatusForbidden, http.StatusNotFound, http.StatusUnauthorized:
			missing = append(missing, project)
		default:
			unknown = append(unknown, project)
		}
	}
	switch {
	case len(missing) > 0:
		return scm.Permission{Key: key, State: scm.PermissionMissing, Detail: fmt.Sprintf("Falta %s em %s.", access, strings.Join(missing, ", "))}
	case len(unknown) > 0:
		return scm.Permission{Key: key, State: scm.PermissionUnknown, Detail: fmt.Sprintf("O GitHub não respondeu como esperado em %s.", strings.Join(unknown, ", "))}
	}
	return scm.Permission{Key: key, State: scm.PermissionGranted, Detail: strings.ToUpper(access[:1]) + access[1:] + " em " + strings.Join(repos, ", ") + "."}
}
