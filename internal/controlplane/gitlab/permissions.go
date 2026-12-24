package gitlab

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"

	"remote-agents/internal/controlplane/scm"
)

// Permissions lê os escopos do token. No GitLab eles valem para tudo que a
// conta alcança; o escopo api cobre MRs, issues e quadros.
func (c *Client) Permissions(ctx context.Context, base, token string, _ []string) (scm.TokenReport, error) {
	// Cada tipo de token tem a sua rota, e a do outro responde 401. A do OAuth vem
	// antes: nele, um 401 faz a plataforma renovar o acesso (ver scm.Rotations).
	if scopes, err := c.oauthScopes(ctx, base, token); err == nil {
		return scopesReport("OAuth", scopes), nil
	}
	var self struct {
		Scopes   []string          `json:"scopes"`
		Granular []json.RawMessage `json:"granular_scopes"`
	}
	err := c.do(ctx, base, token, http.MethodGet, "/personal_access_tokens/self", nil, &self)
	if scm.StatusOf(err) == http.StatusNotFound {
		// Versões antigas do GitLab não têm a rota.
		return unknownReport("Este GitLab não informa os escopos do token."), nil
	}
	if err != nil {
		return scm.TokenReport{}, err
	}
	if len(self.Granular) > 0 {
		return unknownReport("O token é granular: confira as permissões dele no GitLab."), nil
	}
	return scopesReport("pessoal", self.Scopes), nil
}

var gitlabKeys = []string{scm.KeyContents, scm.KeyMergeRequests, scm.KeyIssues, scm.KeyBoards}

func unknownReport(detail string) scm.TokenReport {
	perms := []scm.Permission{}
	for _, key := range gitlabKeys {
		perms = append(perms, scm.Permission{Key: key, State: scm.PermissionUnknown, Detail: detail})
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
