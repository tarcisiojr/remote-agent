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
