package gitlab

import (
	"context"
	"net/http"
	"slices"

	"remote-agents/internal/controlplane/scm"
)

// Permissions lê os escopos do token. No GitLab eles valem para tudo que a
// conta alcança; o escopo api cobre MRs, issues e quadros.
func (c *Client) Permissions(ctx context.Context, base, token string, _ []string) (scm.TokenReport, error) {
	var self struct {
		Scopes []string `json:"scopes"`
	}
	err := c.do(ctx, base, token, http.MethodGet, "/personal_access_tokens/self", nil, &self)
	if status := scm.StatusOf(err); status >= 400 && status < 500 && status != http.StatusTooManyRequests {
		// A rota é só dos tokens pessoais; o do OAuth diz os escopos em outra.
		if scopes, oauthErr := c.oauthScopes(ctx, base, token); oauthErr == nil {
			return scopesReport("OAuth", scopes), nil
		}
	}
	if scm.StatusOf(err) == http.StatusNotFound {
		// Versões antigas do GitLab não têm a rota.
		return unknownReport(), nil
	}
	if err != nil {
		return scm.TokenReport{}, err
	}
	return scopesReport("pessoal", self.Scopes), nil
}

var gitlabKeys = []string{scm.KeyContents, scm.KeyMergeRequests, scm.KeyIssues, scm.KeyBoards}

func unknownReport() scm.TokenReport {
	perms := []scm.Permission{}
	for _, key := range gitlabKeys {
		perms = append(perms, scm.Permission{Key: key, State: scm.PermissionUnknown, Detail: "Este GitLab não informa os escopos do token."})
	}
	return scm.TokenReport{Kind: "pessoal", Permissions: perms}
}

func scopesReport(kind string, scopes []string) scm.TokenReport {
	api := slices.Contains(scopes, "api")
	perms := []scm.Permission{}
	for _, key := range gitlabKeys {
		p := scm.Permission{Key: key, State: scm.PermissionGranted, Detail: "Escopo api."}
		switch {
		case api:
		case key == scm.KeyContents && slices.Contains(scopes, "write_repository"):
			p.Detail = "Escopo write_repository."
		default:
			p = scm.Permission{Key: key, State: scm.PermissionMissing, Detail: "Inclua o escopo api."}
		}
		perms = append(perms, p)
	}
	return scm.TokenReport{Kind: kind, Permissions: perms}
}
