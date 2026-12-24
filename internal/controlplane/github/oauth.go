package github

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"remote-agents/internal/controlplane/scm"
)

var _ scm.OAuth = (*Client)(nil)

// AuthorizeURL é a página do GitHub em que a pessoa autoriza o App. As
// permissões são dele; offline_access só pede que o token vença.
func (c *Client) AuthorizeURL(app scm.App, state, challenge string) string {
	return scm.AuthorizeQuery(app, "/login/oauth/authorize", "offline_access", state, challenge)
}

// Exchange troca o código da autorização pelos tokens.
func (c *Client) Exchange(ctx context.Context, app scm.App, code, verifier string) (scm.Grant, error) {
	return c.api.RequestGrant(ctx, app, "/login/oauth/access_token", map[string]string{"code": code, "code_verifier": verifier})
}

// Renew gasta o token de renovação.
func (c *Client) Renew(ctx context.Context, app scm.App, refresh string) (scm.Grant, error) {
	return c.api.RequestGrant(ctx, app, "/login/oauth/access_token", map[string]string{"grant_type": "refresh_token", "refresh_token": refresh})
}

// Revoke invalida o token ou, com everywhere, a autorização inteira da pessoa no
// App. A documentação não diz o que o primeiro faz com o token de renovação.
func (c *Client) Revoke(ctx context.Context, app scm.App, g scm.Grant, everywhere bool) error {
	what := "/token"
	if everywhere {
		what = "/grant"
	}
	header := headers("")
	header.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(app.ClientID+":"+app.Secret)))
	endpoint := apiURL(app.BaseURL) + "/applications/" + url.PathEscape(app.ClientID) + what
	// O 404 é de um acesso que o GitHub não conhece mais: não prova que a autorização acabou.
	return c.api.Do(ctx, http.MethodDelete, endpoint, header, map[string]string{"access_token": g.Access}, nil)
}

// appKeys são as permissões do App que a plataforma usa.
var appKeys = []struct{ key, name, label string }{
	{scm.KeyContents, "contents", "Contents"},
	{scm.KeyMergeRequests, "pull_requests", "Pull requests"},
	{scm.KeyIssues, "issues", "Issues"},
	{scm.KeyBoards, "organization_projects", "Projects da organização"},
	{scm.KeyWorkflows, "workflows", "Workflows"},
	{scm.KeyActions, "actions", "Actions"},
}

// appReport diz o que o App pode onde foi instalado e quais dos repositórios da
// pessoa ficaram fora da instalação.
func (c *Client) appReport(ctx context.Context, base, token string, repos []string) (scm.TokenReport, error) {
	installations, err := c.PersonInstallations(ctx, base, token)
	if err != nil {
		return scm.TokenReport{}, err
	}
	return reportOf(owning(installations, repos), c.outside(ctx, base, token, repos)), nil
}

// owning são as instalações nas contas donas dos repositórios: o que falta em outra não
// atrapalha. Se nenhuma é de um dono, valem todas.
func owning(installations []scm.Installation, repos []string) []scm.Installation {
	var out []scm.Installation
	for _, in := range installations {
		if slices.ContainsFunc(repos, func(project string) bool {
			owner, _, _ := strings.Cut(project, "/")
			return strings.EqualFold(owner, in.Account)
		}) {
			out = append(out, in)
		}
	}
	if len(out) == 0 {
		return installations
	}
	return out
}

// reportOf junta o que o App pode em cada instalação.
func reportOf(installations []scm.Installation, outside []string) scm.TokenReport {
	perms := []scm.Permission{}
	for _, k := range appKeys {
		p := scm.Permission{Key: k.key, State: scm.PermissionGranted, Detail: k.label + ", nas contas em que o App está instalado."}
		var lacking []string
		personal, access := 0, "escrita"
		if k.key == scm.KeyActions { // só para ler o CI que falhou
			access = "leitura"
		}
		for _, in := range installations {
			// Projects é da organização: numa conta pessoal, o App não tem como tê-la.
			if k.key == scm.KeyBoards && in.Personal {
				personal++
				continue
			}
			if level := in.Permissions[k.name]; level != "write" && level != "admin" && (k.key != scm.KeyActions || level != "read") {
				lacking = append(lacking, in.Account)
			}
		}
		switch {
		case len(installations) == 0:
			p.State, p.Detail = scm.PermissionMissing, "O App não está instalado em nenhuma conta sua. Instale-o e escolha os repositórios."
		case len(lacking) > 0:
			p.State, p.Detail = scm.PermissionMissing, fmt.Sprintf("Falta %s de %s em %s: peça a quem cuida do App.", k.label, access, strings.Join(lacking, ", "))
		case personal > 0 && personal == len(installations):
			p.State, p.Detail = scm.PermissionMissing, "O GitHub não deixa um App mexer em projetos de conta pessoal: para o quadro de uma, use um token clássico."
		case k.key == scm.KeyContents && len(outside) > 0:
			p.State, p.Detail = scm.PermissionMissing, fmt.Sprintf("O App não alcança %s: inclua na instalação dele.", strings.Join(outside, ", "))
		}
		perms = append(perms, p)
	}
	return scm.TokenReport{Kind: "GitHub App", Permissions: perms}
}

// outside são os repositórios que o App não alcança.
func (c *Client) outside(ctx context.Context, base, token string, repos []string) []string {
	var out []string
	for _, project := range repos[:min(len(repos), maxProbedRepos)] {
		repo, err := repoPath(project)
		if err == nil {
			err = c.do(ctx, base, token, http.MethodGet, repo, nil, nil)
		}
		if status := scm.StatusOf(err); status == http.StatusNotFound || status == http.StatusForbidden {
			out = append(out, project)
		}
	}
	return out
}
