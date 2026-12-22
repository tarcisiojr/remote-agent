package api

import (
	"net/http"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/tokens"
)

// tokenRoutes expõe os tokens de API. Nenhuma aceita um token: quem tem um não
// cria outro nem prolonga o próprio acesso.
func (s *Server) tokenRoutes(mux *http.ServeMux) {
	s.routes(mux,
		route{pattern: "GET /api/v1/tokens", summary: "Lista os tokens de API da pessoa", handler: s.handleListTokens, list: &tokenList, out: tokens.Token{}},
		route{
			pattern: "POST /api/v1/tokens", summary: "Cria um token de API", handler: s.handleCreateToken,
			note: "O valor vem só nesta resposta, em `secret`.",
			body: tokens.CreateRequest{}, needs: []string{"name", "scopes"}, status: http.StatusCreated, out: createdToken{},
		},
		route{pattern: "DELETE /api/v1/tokens/{id}", summary: "Revoga um token de API", handler: s.handleRevokeToken},
		route{pattern: "GET /api/v1/token-policy", summary: "Mostra as regras dos tokens de API", handler: s.handleTokenPolicy, out: cp.APITokenPolicy{}},
		route{
			pattern: "PUT /api/v1/token-policy", summary: "Muda as regras dos tokens de API", handler: s.handleSetTokenPolicy, action: cp.ManageAccess,
			note: "`loginDays` é obrigatório: 0 deixa de exigir login recente de quem entra por um provedor.",
			body: policyBody{}, needs: []string{"enabled", "maxDays", "loginDays"},
		},
		route{pattern: "GET /api/v1/access/tokens", summary: "Lista os tokens de API de todos", handler: s.handleListAllTokens, action: cp.ManageAccess, list: &tokenList, out: tokens.Token{}},
	)
}

// createdToken é o token com o valor, que não volta mais.
type createdToken struct {
	tokens.Token
	Secret string `json:"secret"`
}

type policyBody struct {
	Enabled   bool `json:"enabled"`
	MaxDays   int  `json:"maxDays"`
	LoginDays *int `json:"loginDays"`
}

func (s *Server) handleListTokens(w http.ResponseWriter, r *http.Request) {
	list, err := s.tokens.List(r.Context(), UserFrom(r))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeList(w, r, tokenList, list)
}

func (s *Server) handleListAllTokens(w http.ResponseWriter, r *http.Request) {
	list, err := s.tokens.ListAll(r.Context(), UserFrom(r))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeList(w, r, tokenList, list)
}

func (s *Server) handleCreateToken(w http.ResponseWriter, r *http.Request) {
	var req tokens.CreateRequest
	if !DecodeJSON(w, r, &req) {
		return
	}
	t, secret, err := s.tokens.Create(r.Context(), UserFrom(r), req)
	respond(w, http.StatusCreated)(createdToken{t, secret}, err)
}

func (s *Server) handleRevokeToken(w http.ResponseWriter, r *http.Request) {
	if err := s.tokens.Revoke(r.Context(), UserFrom(r), r.PathValue("id")); err != nil {
		writeDomainError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleTokenPolicy(w http.ResponseWriter, r *http.Request) {
	respond(w, http.StatusOK)(s.tokens.Policy(r.Context()))
}

func (s *Server) handleSetTokenPolicy(w http.ResponseWriter, r *http.Request) {
	var req policyBody
	if !DecodeJSON(w, r, &req) {
		return
	}
	// Faltar não pode valer 0, que desliga a exigência.
	if req.LoginDays == nil {
		writeError(w, http.StatusUnprocessableEntity, "validation_failed", "informe loginDays; 0 não exige login recente")
		return
	}
	policy := cp.APITokenPolicy{Enabled: req.Enabled, MaxDays: req.MaxDays, LoginDays: *req.LoginDays}
	if err := s.tokens.SetPolicy(r.Context(), UserFrom(r), policy); err != nil {
		writeDomainError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
