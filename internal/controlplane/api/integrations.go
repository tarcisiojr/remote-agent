package api

import (
	"errors"
	"net/http"

	"remote-agents/internal/controlplane/connections"
	"remote-agents/internal/controlplane/secrets"
)

// Integrations expõe os segredos da pessoa e as contas dela nos servidores de
// código.
type Integrations struct {
	Secrets     *secrets.Store
	Connections *connections.Service
}

// Register adiciona as rotas.
func (in *Integrations) Register(mux *http.ServeMux, s *Server) {
	mux.Handle("GET /api/v1/secrets", s.User(in.listSecrets))
	mux.Handle("PUT /api/v1/secrets/{name}", s.User(in.putSecret(s)))
	mux.Handle("DELETE /api/v1/secrets/{name}", s.User(in.deleteSecret(s)))
	mux.Handle("GET /api/v1/connections", s.User(in.listConnections))
	mux.Handle("POST /api/v1/connections", s.User(in.createConnection))
	mux.Handle("GET /api/v1/connections/match", s.User(in.matchConnection))
	mux.Handle("GET /api/v1/connections/servers", s.User(in.connectionServers))
	mux.Handle("PATCH /api/v1/connections/{id}", s.User(in.patchConnection))
	mux.Handle("DELETE /api/v1/connections/{id}", s.User(in.deleteConnection))
	mux.Handle("GET /api/v1/connections/{id}/permissions", s.User(in.connectionPermissions))
	mux.Handle("GET /api/v1/connections/{id}/usage", s.User(in.connectionUsage))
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
