package api

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/mcpservers"
	"remote-agents/internal/protocol"
)

// MCPServerRoutes expõe o cadastro dos servidores MCP e os pedidos dos agentes a eles. O
// cadastro leva credenciais: nenhuma rota aceita token de API, e nenhuma devolve um valor.
type MCPServerRoutes struct {
	Servers *mcpservers.Service
	// Token é o segredo entre o Relay e o control plane.
	Token string
}

// Register adiciona as rotas.
func (m *MCPServerRoutes) Register(mux *http.ServeMux, s *Server) {
	const level = "`level` é `me` (os seus), `organization` ou o id de um time."
	const saved = "O valor de um cabeçalho nunca volta. "
	needs := []string{"name", "description", "url", "headers", "tools", "enabled", "unattended"}
	s.routes(mux,
		route{
			pattern: "GET /api/v1/profiles/{level}/mcp-servers", summary: "Lista os servidores MCP de um perfil", handler: m.list, out: mcpservers.List{},
			note: level + " `blocked` diz por que um servidor ligado não chega às sandboxes: `policy` (regras), `network` (destino), `secret` (sem credencial), `name` (a organização tem um com este nome), `team` (um time seu tem), `logins` (as regras não aceitam o login de cada pessoa) ou `issuer` (falta aprovar o endereço de login). `login` é a sua conexão, num servidor com `auth` igual a `oauth`.",
		},
		route{
			pattern: "POST /api/v1/profiles/{level}/mcp-servers", summary: "Cadastra um servidor MCP", handler: m.create, note: level + " " + saved + "`tools` vazia libera todas as ferramentas. Com `auth` igual a `oauth`, cada pessoa usa o próprio login: não há cabeçalhos, e `clientId` e `clientSecret` só são precisos se o servidor de login não cadastra a plataforma sozinho.",
			body: mcpservers.Request{}, needs: needs, status: http.StatusCreated, out: cp.MCPServer{},
		},
		route{
			pattern: "PUT /api/v1/mcp-servers/{id}", summary: "Altera um servidor MCP", handler: m.update, body: mcpservers.Change{}, needs: append(needs, "version"), out: cp.MCPServer{},
			note: saved + "Um cabeçalho sem `value` fica com o que já tinha, desde que o endereço continue no mesmo servidor. Sem `auth`, `clientId`, `clientSecret` ou `scopes`, fica o que já estava; `clientId` vazio tira o client. Mudar o endereço, a credencial ou o client desfaz as conexões de todos, e pede de novo o segredo do client. `version` é a que você leu: se alguém mudou o servidor depois, a resposta é 409.",
		},
		route{pattern: "DELETE /api/v1/mcp-servers/{id}", summary: "Apaga um servidor MCP", handler: m.delete},
		route{
			pattern: "POST /api/v1/mcp-servers/{id}/test", summary: "Pergunta ao servidor MCP que ferramentas ele tem", handler: m.test, status: http.StatusOK, out: mcpservers.Report{},
			note: "`reason` diz por que ele não respondeu: `network`, `address`, `no_answer`, `tls`, `denied`, `rejected`, `protocol` ou `too_big`. Num servidor com o login de cada pessoa, `login` traz o endereço de login a aprovar, `reason` pode ser também `login_*`, e as ferramentas só aparecem se você estiver conectado. A resposta crua nunca é repetida.",
		},
	)
	m.loginRoutes(mux, s)
	handler := mcp.NewStreamableHTTPHandler(func(r *http.Request) *mcp.Server {
		return r.Context().Value(accessKey{}).(*mcpservers.Access).Server()
	}, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true, MaxRequestBodyBytes: maxBodySize})
	mux.HandleFunc(protocol.PlatformMCPServersPath+"{id}", AgentTools{m.Token}.relayOnly(m.open(s, handler)))
}

type accessKey struct{}

// open confere o acesso da sandbox antes de o protocolo começar.
func (m *MCPServerRoutes) open(s *Server, next http.Handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !single(w, r) {
			writeError(w, http.StatusBadRequest, "invalid_input", "mande um pedido de cada vez")
			return
		}
		access, err := m.Servers.Open(r.Context(), r.Header.Get(protocol.SandboxHeader), r.Header.Get(protocol.SessionHeader), r.PathValue("id"))
		if err != nil {
			if !errors.Is(err, cp.ErrNotFound) && !errors.Is(err, cp.ErrForbidden) {
				s.log.WarnContext(r.Context(), "servidor MCP não aberto", "servidor", r.PathValue("id"), "erro", err)
			}
			writeDomainError(w, err)
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), accessKey{}, access)))
	}
}

// single recusa o lote do JSON-RPC, que levaria centenas de usos num pedido só. Os clientes não
// o usam: ele saiu do protocolo.
func single(w http.ResponseWriter, r *http.Request) bool {
	body := bufio.NewReader(http.MaxBytesReader(w, r.Body, maxBodySize))
	for {
		c, err := body.ReadByte()
		if err == nil && strings.IndexByte(" \t\r\n", c) >= 0 {
			continue
		}
		if err == nil {
			_ = body.UnreadByte()
		}
		r.Body = struct {
			io.Reader
			io.Closer
		}{body, r.Body}
		return err != nil || c != '['
	}
}

func (m *MCPServerRoutes) list(w http.ResponseWriter, r *http.Request) {
	respond(w, http.StatusOK)(m.Servers.List(r.Context(), UserFrom(r), profileRef(r)))
}

func (m *MCPServerRoutes) create(w http.ResponseWriter, r *http.Request) {
	var req mcpservers.Request
	if !DecodeJSON(w, r, &req) {
		return
	}
	srv, err := m.Servers.Create(r.Context(), UserFrom(r), profileRef(r), req)
	respond(w, http.StatusCreated)(srv, err)
}

func (m *MCPServerRoutes) update(w http.ResponseWriter, r *http.Request) {
	var req mcpservers.Change
	if DecodeJSON(w, r, &req) {
		respond(w, http.StatusOK)(m.Servers.Update(r.Context(), UserFrom(r), r.PathValue("id"), req))
	}
}

func (m *MCPServerRoutes) delete(w http.ResponseWriter, r *http.Request) {
	respondEmpty(w, m.Servers.Delete(r.Context(), UserFrom(r), r.PathValue("id")))
}

func (m *MCPServerRoutes) test(w http.ResponseWriter, r *http.Request) {
	respond(w, http.StatusOK)(m.Servers.Test(r.Context(), UserFrom(r), r.PathValue("id")))
}
