package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/scim"
)

const (
	scimPath = "/api/scim/v2"
	// maxSCIMBody basta para uma pessoa com tudo o que o padrão tem.
	maxSCIMBody = 256 << 10
)

// scimRoutes são o SCIM 2.0, para os provedores de login, e a administração dele. O endereço
// que o provedor usa fica fora de /api/v1: só o token do SCIM entra nele, e ele em mais nada.
func (s *Server) scimRoutes(mux *http.ServeMux) {
	for pattern, h := range map[string]scimHandler{
		"GET /Users": func(r *http.Request, c scim.Caller, _ []byte, base string) (int, any, error) {
			q := r.URL.Query()
			list, err := s.directory.Find(r.Context(), c, scim.Query{Filter: q.Get("filter"), StartIndex: q.Get("startIndex"), Count: q.Get("count")}, base)
			return http.StatusOK, list, err
		},
		"POST /Users": func(r *http.Request, c scim.Caller, body []byte, base string) (int, any, error) {
			u, err := s.directory.Create(r.Context(), c, body, base)
			return http.StatusCreated, u, err
		},
		"GET /Users/{id}": func(r *http.Request, c scim.Caller, _ []byte, base string) (int, any, error) {
			u, err := s.directory.Get(r.Context(), c, r.PathValue("id"), base)
			return http.StatusOK, u, err
		},
		"PUT /Users/{id}": func(r *http.Request, c scim.Caller, body []byte, base string) (int, any, error) {
			u, err := s.directory.Replace(r.Context(), c, r.PathValue("id"), body, base)
			return http.StatusOK, u, err
		},
		"PATCH /Users/{id}": func(r *http.Request, c scim.Caller, body []byte, base string) (int, any, error) {
			u, err := s.directory.Patch(r.Context(), c, r.PathValue("id"), body, base)
			return http.StatusOK, u, err
		},
		"DELETE /Users/{id}": func(r *http.Request, c scim.Caller, _ []byte, _ string) (int, any, error) {
			return http.StatusNoContent, nil, s.directory.Delete(r.Context(), c, r.PathValue("id"))
		},
		"GET /ServiceProviderConfig": described(scim.Config),
		"GET /ResourceTypes":         described(scim.ResourceTypes),
		"GET /Schemas":               described(scim.Schemas),
		// O que não há responde no formato do padrão, também com outro método.
		"/": func(*http.Request, scim.Caller, []byte, string) (int, any, error) { return 0, nil, cp.ErrNotFound },
	} {
		method, path, found := strings.Cut(pattern, " ")
		if !found {
			method, path = "", pattern
		}
		mux.Handle(strings.TrimSpace(method+" "+scimPath+path), s.scim(h))
	}

	const about = "`provider` é o ID do provedor, ou `sso` para o da instalação."
	s.routes(mux,
		route{pattern: "GET /api/v1/access/scim/{provider}", summary: "Mostra o SCIM de um provedor de login", note: about, handler: s.handleDirectory, action: cp.ManageAccess, out: directoryView{}},
		route{
			pattern: "PUT /api/v1/access/scim/{provider}", summary: "Liga ou muda o SCIM de um provedor de login", handler: s.handleSetDirectory, action: cp.ManageAccess,
			note: "`claim` é o campo do ID token que traz o mesmo valor do `externalId`. `maxBlocksPerHour` limita os desligamentos; 0 não limita. Depois de mudar o endereço do provedor, apaga as pessoas e os tokens do anterior.",
			body: scim.Settings{}, needs: []string{"enabled"}, out: directoryView{},
		},
		route{
			pattern: "POST /api/v1/access/scim/{provider}/tokens", summary: "Cria um token do SCIM", handler: s.handleNewDirectoryToken, action: cp.ManageAccess,
			note: "O valor só aparece aqui. O token anterior ainda vale por até 7 dias. `expiresInDays` ausente ou 0 não vence.",
			body: newDirectoryToken{}, status: http.StatusCreated, out: directoryTokenCreated{},
		},
		route{pattern: "DELETE /api/v1/access/scim/{provider}/tokens/{id}", summary: "Revoga um token do SCIM", handler: s.handleRevokeDirectoryToken, action: cp.ManageAccess},
	)
}

type scimHandler func(r *http.Request, c scim.Caller, body []byte, base string) (status int, out any, err error)

// described responde uma das descrições do serviço.
func described[T any](about func(base string) T) scimHandler {
	return func(_ *http.Request, _ scim.Caller, _ []byte, base string) (int, any, error) {
		return http.StatusOK, about(base), nil
	}
}

func (s *Server) scimURL() string { return strings.TrimRight(s.cfg.PublicURL, "/") + scimPath }

// scim atende um pedido do provedor, com o token e no formato dele. O cookie de quem está
// no navegador não vale aqui.
func (s *Server) scim(next scimHandler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		scheme, token, _ := strings.Cut(r.Header.Get("Authorization"), " ")
		if !strings.EqualFold(scheme, "Bearer") {
			token = ""
		}
		c, err := s.directory.Caller(r.Context(), strings.TrimSpace(token))
		if err != nil {
			s.scimError(w, r, err)
			return
		}
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxSCIMBody))
		if err != nil {
			refused := &scim.Error{Status: http.StatusBadRequest, Detail: "o corpo não chegou inteiro"}
			if _, large := errors.AsType[*http.MaxBytesError](err); large {
				refused = &scim.Error{Status: http.StatusRequestEntityTooLarge, Detail: "o corpo do pedido é grande demais"}
			}
			s.scimError(w, r, refused)
			return
		}
		status, out, err := next(r, c, body, s.scimURL())
		if err != nil {
			s.scimError(w, r, err)
			return
		}
		if u, ok := out.(scim.User); ok {
			w.Header().Set("Location", u.Meta.Location)
		}
		s.writeSCIM(w, r, status, out)
	})
}

func (s *Server) scimError(w http.ResponseWriter, r *http.Request, err error) {
	e := scim.AsError(err)
	if e == nil {
		s.log.ErrorContext(r.Context(), "pedido do SCIM falhou", "erro", err)
		e = &scim.Error{Status: http.StatusInternalServerError, Detail: "erro interno; tente de novo"}
	}
	if e.Status == http.StatusUnauthorized {
		w.Header().Set("WWW-Authenticate", `Bearer realm="scim"`)
	}
	if e.Retry > 0 {
		w.Header().Set("Retry-After", e.RetryAfter())
	}
	s.writeSCIM(w, r, e.Status, e)
}

func (s *Server) writeSCIM(w http.ResponseWriter, r *http.Request, status int, v any) {
	w.Header().Set("Cache-Control", "no-store")
	if v == nil {
		w.WriteHeader(status)
		return
	}
	w.Header().Set("Content-Type", scim.MediaType)
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		s.log.DebugContext(r.Context(), "resposta do SCIM não chegou inteira", "erro", err)
	}
}

// Corpos e respostas da administração do SCIM.
type (
	directoryView struct {
		scim.View
		// URL é o endereço que se cola no provedor.
		URL string `json:"url"`
	}
	newDirectoryToken struct {
		ExpiresInDays int `json:"expiresInDays"`
	}
	directoryTokenCreated struct {
		cp.DirectoryToken
		Secret string `json:"secret"`
	}
)

func (s *Server) respondDirectory(w http.ResponseWriter, v scim.View, err error) {
	respond(w, http.StatusOK)(directoryView{v, s.scimURL()}, err)
}

func (s *Server) handleDirectory(w http.ResponseWriter, r *http.Request) {
	v, err := s.directory.Show(r.Context(), UserFrom(r), r.PathValue("provider"))
	s.respondDirectory(w, v, err)
}

func (s *Server) handleSetDirectory(w http.ResponseWriter, r *http.Request) {
	var req scim.Settings
	if !DecodeJSON(w, r, &req) {
		return
	}
	v, err := s.directory.Configure(r.Context(), UserFrom(r), r.PathValue("provider"), req)
	s.respondDirectory(w, v, err)
}

func (s *Server) handleNewDirectoryToken(w http.ResponseWriter, r *http.Request) {
	var req newDirectoryToken
	if !DecodeJSON(w, r, &req) {
		return
	}
	t, secret, err := s.directory.NewToken(context.WithoutCancel(r.Context()), UserFrom(r), r.PathValue("provider"), req.ExpiresInDays)
	w.Header().Set("Cache-Control", "no-store")
	respond(w, http.StatusCreated)(directoryTokenCreated{t, secret}, err)
}

func (s *Server) handleRevokeDirectoryToken(w http.ResponseWriter, r *http.Request) {
	respondEmpty(w, s.directory.RevokeToken(r.Context(), UserFrom(r), r.PathValue("provider"), r.PathValue("id")))
}
