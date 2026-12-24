package api

import (
	"errors"
	"net/http"
	"net/url"
	"strings"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/mcpservers"
)

const (
	// MCPReturnPath é o endereço fixo para onde os servidores de login dos servidores MCP
	// devolvem a pessoa. Como em ConnectionReturnPath, a URL traz um código, e a entrada da
	// interface não a registra (deploy/images/web.nginx.conf).
	MCPReturnPath = "/api/auth/mcp"
	// MCPClientPath é o documento que descreve a plataforma a eles, sem segredo nenhum.
	MCPClientPath = "/api/auth/mcp/client.json"
)

type issuerRequest struct {
	// Issuer é o que o teste mostrou, e que quem cuida do servidor conferiu.
	Issuer string `json:"issuer"`
}

type loginRequest struct {
	Unattended bool `json:"unattended"`
}

type ownLogins struct {
	Items []mcpservers.OwnLogin `json:"items"`
}

// loginRoutes são as do login de cada pessoa. Tudo é de quem pede, na sessão web dela.
func (m *MCPServerRoutes) loginRoutes(mux *http.ServeMux, s *Server) {
	mux.HandleFunc("GET "+MCPReturnPath, m.returnFromLogin(s))
	mux.HandleFunc("GET "+MCPClientPath, m.clientDocument)
	s.routes(mux,
		route{
			pattern: "PUT /api/v1/mcp-servers/{id}/issuer", summary: "Aprova o endereço de login de um servidor MCP", handler: m.approve, body: issuerRequest{}, needs: []string{"issuer"}, out: cp.MCPServer{},
			note: "É o `issuer` que o teste mostrou. O servidor é perguntado de novo: se ele indica outro, a resposta é 409. Trocar o que já foi aprovado desfaz as conexões de todos.",
		},
		route{
			pattern: "POST /api/v1/mcp-servers/{id}/login", summary: "Começa a conectar a sua conta a um servidor MCP", handler: m.connect, status: http.StatusCreated, out: mcpservers.Started{},
			note: "Mostre `host` à pessoa antes de abrir `url`: é onde ela vai autorizar. A volta é por `/?mcp_login=<id>` ou `/?mcp_login_error=<motivo>` (`session`, `other` ou `expired`), no mesmo login em que começou.",
		},
		route{
			pattern: "PATCH /api/v1/mcp-servers/{id}/login", summary: "Escolhe se as tarefas usam a sua conexão", handler: m.patchLogin, body: loginRequest{}, needs: []string{"unattended"}, out: mcpservers.LoginView{},
			note: "`unattended` libera as tarefas que rodam sem ninguém por perto. Nasce desligado, e o servidor e as regras também precisam deixar.",
		},
		route{
			pattern: "DELETE /api/v1/mcp-servers/{id}/login", summary: "Desfaz a sua conexão a um servidor MCP", handler: m.disconnect, status: http.StatusOK, out: mcpservers.Disconnected{},
			note: "Ela para na hora. `revocation` diz o que houve no servidor de login: `revoked`, `failed` (ele não confirmou) ou `manual` (ele não oferece, e resta revogar lá).",
		},
		route{pattern: "GET /api/v1/mcp-logins", summary: "Lista as suas conexões a servidores MCP", handler: m.ownLogins, out: ownLogins{}, note: "Também as de servidores que você não recebe mais, para poder desfazê-las."},
		route{pattern: "GET /api/v1/mcp-authorizations/{id}", summary: "Diz como terminou uma autorização num servidor MCP", handler: m.authorization, out: mcpservers.Authorization{}},
	)
}

func (m *MCPServerRoutes) approve(w http.ResponseWriter, r *http.Request) {
	var req issuerRequest
	if DecodeJSON(w, r, &req) {
		respond(w, http.StatusOK)(m.Servers.Approve(r.Context(), UserFrom(r), r.PathValue("id"), req.Issuer))
	}
}

func (m *MCPServerRoutes) connect(w http.ResponseWriter, r *http.Request) {
	respond(w, http.StatusCreated)(m.Servers.Connect(r.Context(), UserFrom(r), loginFrom(r).ID, r.PathValue("id")))
}

func (m *MCPServerRoutes) patchLogin(w http.ResponseWriter, r *http.Request) {
	var req loginRequest
	if DecodeJSON(w, r, &req) {
		respond(w, http.StatusOK)(m.Servers.SetLoginTasks(r.Context(), UserFrom(r), r.PathValue("id"), req.Unattended))
	}
}

func (m *MCPServerRoutes) disconnect(w http.ResponseWriter, r *http.Request) {
	respond(w, http.StatusOK)(m.Servers.Disconnect(r.Context(), UserFrom(r), r.PathValue("id")))
}

func (m *MCPServerRoutes) ownLogins(w http.ResponseWriter, r *http.Request) {
	list, err := m.Servers.OwnLogins(r.Context(), UserFrom(r))
	respond(w, http.StatusOK)(ownLogins{list}, err)
}

func (m *MCPServerRoutes) authorization(w http.ResponseWriter, r *http.Request) {
	respond(w, http.StatusOK)(m.Servers.Authorization(UserFrom(r), loginFrom(r).ID, r.PathValue("id")))
}

// clientDocument é público: quem o lê é o servidor de login.
func (m *MCPServerRoutes) clientDocument(w http.ResponseWriter, r *http.Request) {
	doc, ok := m.Servers.ClientDocument()
	if !ok {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "public, max-age=3600")
	writeJSON(w, http.StatusOK, doc)
}

// returnFromLogin recebe a pessoa de volta. É uma navegação: responde sempre com um
// redirecionamento à própria plataforma, sem nada do que veio na URL.
func (m *MCPServerRoutes) returnFromLogin(s *Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		back := func(name, value string) {
			http.Redirect(w, r, strings.TrimRight(s.cfg.PublicURL, "/")+"/?"+url.Values{name: {value}}.Encode(), http.StatusFound)
		}
		user, login, err := s.sessionLogin(r)
		if err != nil {
			back("mcp_login_error", "session")
			return
		}
		query := r.URL.Query()
		id, err := m.Servers.Return(r.Context(), user, login.ID, mcpservers.Answer{
			State: query.Get("state"), Code: query.Get("code"), Error: query.Get("error"), Issuer: query.Get("iss"),
		})
		switch {
		case errors.Is(err, mcpservers.ErrAuthorizationOther):
			s.log.WarnContext(r.Context(), "login num servidor MCP recusado: começou em outra sessão", "usuario", user.ID)
			back("mcp_login_error", "other")
		case err != nil:
			back("mcp_login_error", "expired")
		default:
			back("mcp_login", id)
		}
	}
}
