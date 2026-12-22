package api

import (
	"context"
	"net/http"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	cp "remote-agents/internal/controlplane"
)

type sandboxDetail struct {
	cp.SandboxView
	Links    *[]cp.Link       `json:"links,omitempty"`
	Activity *[]cp.AuditEntry `json:"activity,omitempty"`
}

// handleGetSandbox devolve uma sandbox e, com _expand, a que ela está ligada
// (links) e o que já aconteceu nela (activity).
func (s *Server) handleGetSandbox(w http.ResponseWriter, r *http.Request) {
	expand, err := parseExpand(r, "links", "activity")
	if err != nil {
		writeDomainError(w, err)
		return
	}
	view, err := s.svc.View(r.Context(), UserFrom(r), r.PathValue("id"))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	out := sandboxDetail{SandboxView: view}
	if len(expand) > 0 {
		work, err := s.svc.Work(r.Context(), UserFrom(r), view.ID)
		if err != nil {
			writeDomainError(w, err)
			return
		}
		if expand["links"] {
			out.Links = &work.Links
		}
		if expand["activity"] {
			out.Activity = &work.Activity
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// handleChanges devolve o que mudou no workspace (commits, arquivos e o diário
// do agente) ou, com ?path=, o diff de um arquivo.
func (s *Server) handleChanges(w http.ResponseWriter, r *http.Request) {
	data, err := s.svc.Changes(r.Context(), UserFrom(r), r.PathValue("id"), r.URL.Query().Get("path"))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(data)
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
			return nil, linkOutput{}, s.agentError(ctx, sandboxID, err)
		}
		return nil, linkOutput{Status: "ok"}, nil
	})
}

type sandboxPatch struct {
	Title        *string `json:"title"`
	ConnectionID *string `json:"connectionId"`
	// Size é um tamanho do catálogo; vazio volta ao do blueprint.
	Size   *string `json:"size"`
	Pinned *bool   `json:"pinned"`
	// KeepOnSeconds mantém a sandbox ligada por este tempo; 0 volta à regra.
	KeepOnSeconds *int64 `json:"keepOnSeconds"`
}

// maxKeepOn só impede que os segundos estourem ao virar uma duração: quem limita
// o prazo é a política.
const maxKeepOn = int64(365 * 24 * 3600)

// keepSandbox aplica o que a pessoa decidiu sobre o ciclo de vida da sandbox.
func (s *Server) keepSandbox(ctx context.Context, user cp.User, id string, body sandboxPatch) error {
	if body.Size != nil {
		if err := s.svc.ResizeSandbox(ctx, user, id, *body.Size); err != nil {
			return err
		}
	}
	if body.Pinned != nil {
		if err := s.svc.PinSandbox(ctx, user, id, *body.Pinned); err != nil {
			return err
		}
	}
	if body.KeepOnSeconds != nil {
		return s.svc.KeepOn(ctx, user, id, time.Duration(max(-1, min(*body.KeepOnSeconds, maxKeepOn)))*time.Second)
	}
	return nil
}

// handlePatchSandbox muda o título (vazio devolve a escolha ao agente), a conta
// de código e o que a pessoa decide do ciclo de vida.
func (s *Server) handlePatchSandbox(w http.ResponseWriter, r *http.Request) {
	var body sandboxPatch
	if !DecodeJSON(w, r, &body) {
		return
	}
	user, id := UserFrom(r), r.PathValue("id")
	if body.ConnectionID != nil {
		if err := s.svc.SetSandboxConnection(r.Context(), user, id, *body.ConnectionID); err != nil {
			writeDomainError(w, err)
			return
		}
	}
	if body.Title != nil {
		if err := s.svc.RenameSandbox(r.Context(), user, id, *body.Title); err != nil {
			writeDomainError(w, err)
			return
		}
	}
	if err := s.keepSandbox(r.Context(), user, id, body); err != nil {
		writeDomainError(w, err)
		return
	}
	view, err := s.svc.View(r.Context(), user, id)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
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
			return nil, linkOutput{}, s.agentError(ctx, sandboxID, err)
		}
		return nil, linkOutput{Status: "ok"}, nil
	})
}
