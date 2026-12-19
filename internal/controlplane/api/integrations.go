package api

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/github"
	"remote-agents/internal/controlplane/gitlab"
	"remote-agents/internal/controlplane/scm"
	"remote-agents/internal/controlplane/secrets"
)

// Integrations expõe os segredos do usuário, as conexões com GitLab e GitHub e
// a abertura de merge requests e pull requests.
type Integrations struct {
	Secrets       *secrets.Store
	GitLab        *gitlab.Client
	DefaultGitLab string // ex.: https://gitlab.com
	GitHub        *github.Client
	DefaultGitHub string // ex.: https://github.com
}

// scmClient é o que a API usa de cada conector.
type scmClient interface {
	CurrentUser(ctx context.Context, base, token string) (string, error)
	CreateMergeRequest(ctx context.Context, base, token, project string, mr scm.MergeRequest) (scm.CreatedMR, error)
}

// connector é um SCM que o usuário pode conectar. O id aparece nas rotas, nos
// códigos de erro e na auditoria.
type connector struct {
	id          secrets.Provider
	name        string
	defaultURL  string
	client      scmClient
	createAudit string
}

func (in *Integrations) connectors() []connector {
	return []connector{
		{secrets.GitLab, "GitLab", in.DefaultGitLab, in.GitLab, "merge_request.create"},
		{secrets.GitHub, "GitHub", in.DefaultGitHub, in.GitHub, "pull_request.create"},
	}
}

// Register adiciona as rotas.
func (in *Integrations) Register(mux *http.ServeMux, s *Server) {
	mux.Handle("GET /api/v1/secrets", s.User(in.listSecrets))
	mux.Handle("PUT /api/v1/secrets/{name}", s.User(in.putSecret(s)))
	mux.Handle("DELETE /api/v1/secrets/{name}", s.User(in.deleteSecret(s)))
	for _, c := range in.connectors() {
		path := "/api/v1/integrations/" + string(c.id)
		mux.Handle("GET "+path, s.User(in.getConnection(c)))
		mux.Handle("PUT "+path, s.User(in.putConnection(s, c)))
		mux.Handle("DELETE "+path, s.User(in.deleteConnection(s, c)))
	}
	mux.Handle("POST /api/v1/sandboxes/{id}/merge-requests", s.User(in.createMR(s)))
}

func (in *Integrations) listSecrets(w http.ResponseWriter, r *http.Request) {
	names, err := in.Secrets.EnvNames(r.Context(), UserFrom(r).ID)
	if err != nil {
		writeError(w, http.StatusBadGateway, "secrets_unavailable", err.Error())
		return
	}
	items := make([]map[string]string, 0, len(names))
	for _, n := range names {
		items = append(items, map[string]string{"name": n})
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (in *Integrations) putSecret(s *Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Value string `json:"value"`
		}
		if !DecodeJSON(w, r, &body) {
			return
		}
		user, name := UserFrom(r), r.PathValue("name")
		if err := in.Secrets.SetEnv(r.Context(), user.ID, name, body.Value); err != nil {
			if errors.Is(err, secrets.ErrInvalid) {
				writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
				return
			}
			writeError(w, http.StatusBadGateway, "secrets_unavailable", err.Error())
			return
		}
		s.svc.Audit(r.Context(), user, "secret.put", name, "")
		w.WriteHeader(http.StatusNoContent)
	}
}

func (in *Integrations) deleteSecret(s *Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user, name := UserFrom(r), r.PathValue("name")
		if err := in.Secrets.DeleteEnv(r.Context(), user.ID, name); err != nil {
			writeDomainError(w, err)
			return
		}
		s.svc.Audit(r.Context(), user, "secret.delete", name, "")
		w.WriteHeader(http.StatusNoContent)
	}
}

func (in *Integrations) getConnection(c connector) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cred, username, ok, err := in.Secrets.Credential(r.Context(), c.id, UserFrom(r).ID)
		if err != nil {
			writeError(w, http.StatusBadGateway, "secrets_unavailable", err.Error())
			return
		}
		base := cred.BaseURL
		if !ok {
			base = c.defaultURL
		}
		writeJSON(w, http.StatusOK, map[string]any{"configured": ok, "baseUrl": base, "username": username})
	}
}

func (in *Integrations) putConnection(s *Server, c connector) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			BaseURL string `json:"baseUrl"`
			Token   string `json:"token"`
		}
		if !DecodeJSON(w, r, &body) {
			return
		}
		if body.BaseURL == "" {
			body.BaseURL = c.defaultURL
		}
		body.BaseURL = strings.TrimRight(body.BaseURL, "/")
		if !scm.ValidBaseURL(body.BaseURL) || strings.TrimSpace(body.Token) == "" {
			writeError(w, http.StatusBadRequest, "invalid_request", "informe a URL HTTPS do "+c.name+" e um token")
			return
		}
		username, err := c.client.CurrentUser(r.Context(), body.BaseURL, body.Token)
		if err != nil {
			status := http.StatusBadGateway
			if errors.Is(err, scm.ErrUnauthorized) {
				status = http.StatusBadRequest
			}
			writeError(w, status, string(c.id)+"_rejected", "o "+c.name+" recusou o token: "+err.Error())
			return
		}
		user := UserFrom(r)
		if err := in.Secrets.SetCredential(r.Context(), c.id, user.ID, cp.GitCredential{BaseURL: body.BaseURL, Token: body.Token}, username); err != nil {
			writeError(w, http.StatusBadGateway, "secrets_unavailable", err.Error())
			return
		}
		s.svc.Audit(r.Context(), user, "integration."+string(c.id)+".connect", body.BaseURL, username)
		writeJSON(w, http.StatusOK, map[string]any{"configured": true, "baseUrl": body.BaseURL, "username": username})
	}
}

func (in *Integrations) deleteConnection(s *Server, c connector) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user := UserFrom(r)
		if err := in.Secrets.DeleteCredential(r.Context(), c.id, user.ID); err != nil {
			writeError(w, http.StatusBadGateway, "secrets_unavailable", err.Error())
			return
		}
		s.svc.Audit(r.Context(), user, "integration."+string(c.id)+".disconnect", "", "")
		w.WriteHeader(http.StatusNoContent)
	}
}

// connectorFor acha a conexão do usuário que fica no host do repositório.
func (in *Integrations) connectorFor(ctx context.Context, userID, repoURL string) (connector, cp.GitCredential, bool, error) {
	for _, c := range in.connectors() {
		cred, _, ok, err := in.Secrets.Credential(ctx, c.id, userID)
		if err != nil {
			return connector{}, cp.GitCredential{}, false, err
		}
		if ok && scm.SameHost(repoURL, cred.BaseURL) {
			return c, cred, true, nil
		}
	}
	return connector{}, cp.GitCredential{}, false, nil
}

// writeNotConnected diz qual conta falta conectar para o repositório.
func (in *Integrations) writeNotConnected(w http.ResponseWriter, repoURL string) {
	for _, c := range in.connectors() {
		if scm.SameHost(repoURL, c.defaultURL) {
			writeError(w, http.StatusPreconditionFailed, string(c.id)+"_not_connected", "conecte sua conta do "+c.name+" em Configurações")
			return
		}
	}
	host := repoURL
	if u, err := url.Parse(repoURL); err == nil {
		host = u.Host
	}
	writeError(w, http.StatusPreconditionFailed, "scm_not_connected",
		"nenhuma conta conectada é de "+host+"; conecte o GitLab ou o GitHub desse endereço em Configurações")
}

func (in *Integrations) createMR(s *Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req scm.MergeRequest
		if !DecodeJSON(w, r, &req) {
			return
		}
		if req.SourceBranch == "" || req.TargetBranch == "" || strings.TrimSpace(req.Title) == "" {
			writeError(w, http.StatusBadRequest, "invalid_request", "informe branch de origem, branch de destino e título")
			return
		}
		user := UserFrom(r)
		sb, err := s.svc.Get(r.Context(), user, r.PathValue("id"))
		if err != nil {
			writeDomainError(w, err)
			return
		}
		if sb.RepoURL == "" {
			writeError(w, http.StatusBadRequest, "invalid_request", "a sandbox não tem repositório")
			return
		}
		c, cred, ok, err := in.connectorFor(r.Context(), user.ID, sb.RepoURL)
		if err != nil {
			writeError(w, http.StatusBadGateway, "secrets_unavailable", err.Error())
			return
		}
		if !ok {
			in.writeNotConnected(w, sb.RepoURL)
			return
		}
		project, err := scm.ProjectPath(sb.RepoURL, cred.BaseURL)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
			return
		}
		mr, err := c.client.CreateMergeRequest(r.Context(), cred.BaseURL, cred.Token, project, req)
		if err != nil {
			writeError(w, http.StatusBadGateway, string(c.id)+"_error", err.Error())
			return
		}
		s.svc.Audit(r.Context(), user, c.createAudit, sb.ID, mr.WebURL)
		writeJSON(w, http.StatusCreated, mr)
	}
}
