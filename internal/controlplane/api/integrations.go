package api

import (
	"errors"
	"net/http"
	"net/url"
	"strings"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/gitlab"
	"remote-agents/internal/controlplane/secrets"
)

// Integrations expõe os segredos do usuário, a conexão com o GitLab e a
// abertura de merge requests.
type Integrations struct {
	Secrets       *secrets.Store
	GitLab        *gitlab.Client
	DefaultGitLab string // ex.: https://gitlab.com
}

// Register adiciona as rotas.
func (in *Integrations) Register(mux *http.ServeMux, s *Server) {
	mux.Handle("GET /api/v1/secrets", s.User(in.listSecrets))
	mux.Handle("PUT /api/v1/secrets/{name}", s.User(in.putSecret(s)))
	mux.Handle("DELETE /api/v1/secrets/{name}", s.User(in.deleteSecret(s)))
	mux.Handle("GET /api/v1/integrations/gitlab", s.User(in.getGitLab))
	mux.Handle("PUT /api/v1/integrations/gitlab", s.User(in.putGitLab(s)))
	mux.Handle("DELETE /api/v1/integrations/gitlab", s.User(in.deleteGitLab(s)))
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

func (in *Integrations) getGitLab(w http.ResponseWriter, r *http.Request) {
	base, username, ok, err := in.Secrets.GitLabUsername(r.Context(), UserFrom(r).ID)
	if err != nil {
		writeError(w, http.StatusBadGateway, "secrets_unavailable", err.Error())
		return
	}
	if !ok {
		base = in.DefaultGitLab
	}
	writeJSON(w, http.StatusOK, map[string]any{"configured": ok, "baseUrl": base, "username": username})
}

// validBaseURL aceita só HTTPS (ou http://localhost para testes locais).
func validBaseURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.Path != "" && u.Path != "/" {
		return false
	}
	return u.Scheme == "https" || u.Scheme == "http" && strings.HasPrefix(u.Host, "127.0.0.1")
}

func (in *Integrations) putGitLab(s *Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			BaseURL string `json:"baseUrl"`
			Token   string `json:"token"`
		}
		if !DecodeJSON(w, r, &body) {
			return
		}
		if body.BaseURL == "" {
			body.BaseURL = in.DefaultGitLab
		}
		body.BaseURL = strings.TrimRight(body.BaseURL, "/")
		if !validBaseURL(body.BaseURL) || strings.TrimSpace(body.Token) == "" {
			writeError(w, http.StatusBadRequest, "invalid_request", "informe a URL HTTPS do GitLab e um token")
			return
		}
		username, err := in.GitLab.CurrentUser(r.Context(), body.BaseURL, body.Token)
		if err != nil {
			status := http.StatusBadGateway
			if errors.Is(err, gitlab.ErrUnauthorized) {
				status = http.StatusBadRequest
			}
			writeError(w, status, "gitlab_rejected", "o GitLab recusou o token: "+err.Error())
			return
		}
		user := UserFrom(r)
		if err := in.Secrets.SetGitLab(r.Context(), user.ID, cp.GitCredential{BaseURL: body.BaseURL, Token: body.Token}, username); err != nil {
			writeError(w, http.StatusBadGateway, "secrets_unavailable", err.Error())
			return
		}
		s.svc.Audit(r.Context(), user, "integration.gitlab.connect", body.BaseURL, username)
		writeJSON(w, http.StatusOK, map[string]any{"configured": true, "baseUrl": body.BaseURL, "username": username})
	}
}

func (in *Integrations) deleteGitLab(s *Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user := UserFrom(r)
		if err := in.Secrets.DeleteGitLab(r.Context(), user.ID); err != nil {
			writeError(w, http.StatusBadGateway, "secrets_unavailable", err.Error())
			return
		}
		s.svc.Audit(r.Context(), user, "integration.gitlab.disconnect", "", "")
		w.WriteHeader(http.StatusNoContent)
	}
}

func (in *Integrations) createMR(s *Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req gitlab.MergeRequest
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
		cred, ok, err := in.Secrets.GitLab(r.Context(), user.ID)
		if err != nil || !ok {
			writeError(w, http.StatusPreconditionFailed, "gitlab_not_connected", "conecte sua conta do GitLab em Configurações")
			return
		}
		project, err := gitlab.ProjectPath(sb.RepoURL, cred.BaseURL)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
			return
		}
		mr, err := in.GitLab.CreateMergeRequest(r.Context(), cred.BaseURL, cred.Token, project, req)
		if err != nil {
			writeError(w, http.StatusBadGateway, "gitlab_error", err.Error())
			return
		}
		s.svc.Audit(r.Context(), user, "merge_request.create", sb.ID, mr.WebURL)
		writeJSON(w, http.StatusCreated, mr)
	}
}
