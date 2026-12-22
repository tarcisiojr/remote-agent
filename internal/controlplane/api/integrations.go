package api

import (
	"errors"
	"net/http"
	"slices"
	"strings"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/scm"
	"remote-agents/internal/controlplane/secrets"
)

// Integrations expõe os segredos da pessoa e as contas dela nos servidores de
// código.
type Integrations struct {
	Secrets *secrets.Store
	SCM     scm.Registry
}

// Register adiciona as rotas.
func (in *Integrations) Register(mux *http.ServeMux, s *Server) {
	mux.Handle("GET /api/v1/secrets", s.User(in.listSecrets))
	mux.Handle("PUT /api/v1/secrets/{name}", s.User(in.putSecret(s)))
	mux.Handle("DELETE /api/v1/secrets/{name}", s.User(in.deleteSecret(s)))
	for _, c := range in.SCM {
		path := "/api/v1/integrations/" + c.ID
		mux.Handle("GET "+path, s.User(in.getConnection(c)))
		mux.Handle("PUT "+path, s.User(in.putConnection(s, c)))
		mux.Handle("DELETE "+path, s.User(in.deleteConnection(s, c)))
		mux.Handle("GET "+path+"/permissions", s.User(in.getPermissions(s, c)))
	}
}

// getPermissions confere ao vivo o que o token da pessoa permite, nos
// repositórios das automações dela neste servidor.
func (in *Integrations) getPermissions(s *Server, c scm.Provider) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user := UserFrom(r)
		cred, _, ok, err := in.Secrets.Account(r.Context(), c.ID, user.ID)
		if err != nil {
			writeError(w, http.StatusBadGateway, "secrets_unavailable", err.Error())
			return
		}
		if !ok {
			writeError(w, http.StatusNotFound, "not_found", "a conta do "+c.Name+" não está conectada")
			return
		}
		repos, err := s.triggerRepos(r, c, cred.BaseURL)
		if err != nil {
			writeDomainError(w, err)
			return
		}
		report, err := c.Client.Permissions(r.Context(), cred.BaseURL, cred.Token, repos)
		if err != nil {
			writeError(w, http.StatusBadGateway, c.ID+"_rejected", "o "+c.Name+" não respondeu: "+err.Error())
			return
		}
		writeJSON(w, http.StatusOK, report)
	}
}

// triggerRepos são os repositórios dos gatilhos da própria pessoa no servidor,
// sem repetir: os do time agem com a conta de quem os criou.
func (s *Server) triggerRepos(r *http.Request, c scm.Provider, base string) ([]string, error) {
	if s.automation == nil {
		return nil, nil
	}
	triggers, err := s.automation.ListTriggers(r.Context(), UserFrom(r))
	if err != nil {
		return nil, err
	}
	repos := []string{}
	for _, t := range triggers {
		path, err := scm.ProjectPath(t.RepoURL, base)
		if err != nil {
			path, err = scm.ProjectPath(t.RepoURL, c.PublicURL)
		}
		if t.OwnerID == UserFrom(r).ID && t.Provider == c.ID && err == nil && !slices.Contains(repos, path) {
			repos = append(repos, path)
		}
	}
	return repos, nil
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
	writeList(w, r, secretList, items)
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
				writeError(w, http.StatusUnprocessableEntity, "validation_failed", err.Error())
				return
			}
			writeError(w, http.StatusBadGateway, "secrets_unavailable", err.Error())
			return
		}
		s.svc.Audit(r.Context(), user, "secret.put", name, "")
		s.svc.PushEnvLater(user, name, &body.Value)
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
		s.svc.PushEnvLater(user, name, nil)
		w.WriteHeader(http.StatusNoContent)
	}
}

func (in *Integrations) getConnection(c scm.Provider) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cred, username, ok, err := in.Secrets.Account(r.Context(), c.ID, UserFrom(r).ID)
		if err != nil {
			writeError(w, http.StatusBadGateway, "secrets_unavailable", err.Error())
			return
		}
		base := cred.BaseURL
		if !ok {
			base = c.BaseURL
		}
		writeJSON(w, http.StatusOK, map[string]any{"configured": ok, "baseUrl": base, "username": username})
	}
}

func (in *Integrations) putConnection(s *Server, c scm.Provider) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			BaseURL string `json:"baseUrl"`
			Token   string `json:"token"`
		}
		if !DecodeJSON(w, r, &body) {
			return
		}
		if body.BaseURL == "" {
			body.BaseURL = c.BaseURL
		}
		body.BaseURL = strings.TrimRight(body.BaseURL, "/")
		if !scm.ValidBaseURL(body.BaseURL) || strings.TrimSpace(body.Token) == "" {
			writeError(w, http.StatusUnprocessableEntity, "validation_failed", "informe a URL HTTPS do "+c.Name+" e um token")
			return
		}
		username, err := c.Client.CurrentUser(r.Context(), body.BaseURL, body.Token)
		if err != nil {
			status := http.StatusBadGateway
			if errors.Is(err, scm.ErrUnauthorized) {
				status = http.StatusUnprocessableEntity
			}
			writeError(w, status, c.ID+"_rejected", "o "+c.Name+" recusou o token: "+err.Error())
			return
		}
		user := UserFrom(r)
		if err := in.Secrets.SetCredential(r.Context(), c.ID, user.ID, cp.GitCredential{BaseURL: body.BaseURL, Token: body.Token}, username); err != nil {
			writeError(w, http.StatusBadGateway, "secrets_unavailable", err.Error())
			return
		}
		s.svc.Audit(r.Context(), user, "integration."+c.ID+".connect", body.BaseURL, username)
		writeJSON(w, http.StatusOK, map[string]any{"configured": true, "baseUrl": body.BaseURL, "username": username})
	}
}

func (in *Integrations) deleteConnection(s *Server, c scm.Provider) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user := UserFrom(r)
		if err := in.Secrets.DeleteCredential(r.Context(), c.ID, user.ID); err != nil {
			writeError(w, http.StatusBadGateway, "secrets_unavailable", err.Error())
			return
		}
		s.svc.Audit(r.Context(), user, "integration."+c.ID+".disconnect", "", "")
		w.WriteHeader(http.StatusNoContent)
	}
}
