package api

import (
	"context"
	"errors"
	"net/http"
	"strings"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/tokens"
)

// route é uma rota de /api/v1. A mesma declaração a registra, diz quem entra e
// gera a especificação OpenAPI (openapi.go).
type route struct {
	pattern string // "MÉTODO /api/v1/caminho"
	summary string
	note    string // o que o resumo não diz, para quem lê a especificação
	handler http.HandlerFunc

	// scopes são os escopos que um token de API precisa ter, todos. Sem eles, a
	// rota só atende o navegador: é assim que uma rota nova nasce.
	scopes []cp.Scope
	// anyToken aceita qualquer token válido, no que não é de ninguém.
	anyToken bool
	// action é a ação da organização exigida; vazia, o handler decide.
	action cp.Action
	// ownLogin marca a que confere a sessão sozinha, porque responde páginas.
	ownLogin bool

	list  *listSpec // se responde uma lista: out é o item
	query []param
	// filters é a lista cujos filtros a rota aceita, sem responder uma.
	filters *listSpec
	// body é o tipo do corpo, e needs, os campos dele que não podem faltar.
	body      any
	needs     []string
	bodyMedia string // vazio é JSON
	status    int    // vazio é 200, ou 204 sem resposta
	out       any    // tipo da resposta; nil não tem corpo
	orOut     any    // a outra forma da resposta, conforme os parâmetros
	media     string // vazio é JSON
}

// param é um parâmetro de consulta fora dos das listas.
type param struct {
	name, about string
	required    bool
}

func (rt route) method() string { method, _, _ := strings.Cut(rt.pattern, " "); return method }

func (rt route) path() string { _, path, _ := strings.Cut(rt.pattern, " "); return path }

func (rt route) success() int {
	switch {
	case rt.status != 0:
		return rt.status
	case rt.out == nil && rt.media == "":
		return http.StatusNoContent
	}
	return http.StatusOK
}

// routes registra as rotas e as guarda para a especificação.
func (s *Server) routes(mux *http.ServeMux, list ...route) {
	s.table = append(s.table, list...)
	for _, rt := range list {
		h := rt.handler
		if rt.action != "" {
			h = s.Allowed(rt.action, h)
		}
		switch {
		case rt.ownLogin:
			mux.Handle(rt.pattern, h)
		case rt.anyToken || len(rt.scopes) > 0:
			mux.Handle(rt.pattern, s.userOrToken(rt.scopes, h))
		default:
			mux.Handle(rt.pattern, s.User(h))
		}
	}
}

// platformToken é o token de API do pedido. Quem manda um não é atendido pelo
// cookie, mesmo que o token não valha.
func platformToken(r *http.Request) (string, bool) {
	for _, value := range r.Header.Values("Authorization") {
		if token, ok := cp.APITokenFrom(value); ok {
			return token, true
		}
	}
	return "", false
}

// tokenUser reconhece quem mandou o token; se não valer, responde 401.
func (s *Server) tokenUser(w http.ResponseWriter, r *http.Request, token string) (cp.User, bool) {
	user, err := s.tokens.User(r.Context(), token)
	if errors.Is(err, tokens.ErrRejected) {
		w.Header().Set("WWW-Authenticate", `Bearer realm="api", error="invalid_token"`)
		writeError(w, http.StatusUnauthorized, "invalid_token", err.Error())
		return cp.User{}, false
	}
	if err != nil {
		writeDomainError(w, err)
		return cp.User{}, false
	}
	return user, true
}

// userOrToken atende o navegador, como User, e os tokens de API com os escopos.
// O anti-CSRF não vale para o token: nenhum site faz o navegador enviá-lo.
func (s *Server) userOrToken(scopes []cp.Scope, next http.HandlerFunc) http.Handler {
	browser := s.User(next)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token, ok := platformToken(r)
		if !ok {
			browser.ServeHTTP(w, r)
			return
		}
		user, ok := s.tokenUser(w, r, token)
		if !ok {
			return
		}
		for _, need := range scopes {
			if !user.Token.Has(need) {
				w.Header().Set("WWW-Authenticate", `Bearer realm="api", error="insufficient_scope", scope="`+string(need)+`"`)
				writeError(w, http.StatusForbidden, "insufficient_scope", "o token não tem a permissão "+string(need))
				return
			}
		}
		next(w, withUser(r, user))
	})
}

func withUser(r *http.Request, user cp.User) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), ctxKey{}, user))
}
