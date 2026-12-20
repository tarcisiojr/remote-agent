package api

import (
	"context"
	"net/http"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	cp "remote-agents/internal/controlplane"
)

// handleWork mostra a que a sandbox está ligada e o que já aconteceu nela.
func (s *Server) handleWork(w http.ResponseWriter, r *http.Request) {
	work, err := s.svc.Work(r.Context(), UserFrom(r), r.PathValue("id"))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, work)
}

type linkInput struct {
	URL    string `json:"url" jsonschema:"endereço http(s) que a pessoa abre no navegador"`
	Kind   string `json:"kind" jsonschema:"issue (issue, cartão ou ticket), change (MR, PR ou equivalente), document ou link"`
	Title  string `json:"title" jsonschema:"título curto, até 200 caracteres"`
	Source string `json:"source,omitempty" jsonschema:"nome da ferramenta (ex.: Jira, Confluence)"`
	Ref    string `json:"ref,omitempty" jsonschema:"como a ferramenta identifica o item (ex.: PROJ-45)"`
}

type linkOutput struct {
	Status string `json:"status"`
}

// addLinkTool deixa o agente registrar o que a plataforma não tem como ver.
func (s *Server) addLinkTool(srv *mcp.Server, sandboxID string) {
	additive, closed := false, false
	mcp.AddTool(srv, &mcp.Tool{
		Name: "add_link",
		Description: "Liga a esta sandbox algo de qualquer ferramenta: cartão, ticket, documento, MR. " +
			"A pessoa vê a lista na sessão. Repetir o endereço atualiza o que já existe.",
		Annotations: &mcp.ToolAnnotations{Title: "Registrar vínculo", DestructiveHint: &additive, OpenWorldHint: &closed},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in linkInput) (*mcp.CallToolResult, linkOutput, error) {
		err := s.svc.AddLink(ctx, sandboxID, cp.Link{Kind: in.Kind, Source: in.Source, Ref: in.Ref, Title: in.Title, URL: in.URL})
		if err != nil {
			return nil, linkOutput{}, s.agentError(sandboxID, err)
		}
		return nil, linkOutput{Status: "ok"}, nil
	})
}

// handleRename muda o título da sandbox; vazio devolve a escolha ao agente.
func (s *Server) handleRename(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Title string `json:"title"`
	}
	if !DecodeJSON(w, r, &body) {
		return
	}
	if err := s.svc.RenameSandbox(r.Context(), UserFrom(r), r.PathValue("id"), body.Title); err != nil {
		writeDomainError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type titleInput struct {
	Title string `json:"title" jsonschema:"do que se trata o trabalho, em até 80 caracteres, sem repetir o nome do repositório (ex.: Corrigir login com senha expirada)"`
}

// addTitleTool deixa o agente dizer do que se trata a sandbox.
func (s *Server) addTitleTool(srv *mcp.Server, sandboxID string) {
	replaces, closed := false, false
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "set_title",
		Description: "Define o título desta sandbox na lista da pessoa. Se ela já escolheu um, ele fica.",
		Annotations: &mcp.ToolAnnotations{Title: "Dar título à sandbox", DestructiveHint: &replaces, OpenWorldHint: &closed},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in titleInput) (*mcp.CallToolResult, linkOutput, error) {
		if err := s.svc.AgentRename(ctx, sandboxID, in.Title); err != nil {
			return nil, linkOutput{}, s.agentError(sandboxID, err)
		}
		return nil, linkOutput{Status: "ok"}, nil
	})
}
