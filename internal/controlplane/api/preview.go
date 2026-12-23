package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/preview"
)

type previewPort struct {
	Port int `json:"port"`
}

type previewLinkView struct {
	URL string `json:"url"`
}

// handlePreview devolve o link que abre uma porta da sandbox no navegador. Só
// o dono abre: o administrador vê a sandbox, mas não entra na aplicação dela.
func (s *Server) handlePreview(w http.ResponseWriter, r *http.Request) {
	var req previewPort
	if !DecodeJSON(w, r, &req) {
		return
	}
	user := UserFrom(r)
	sb, ok := s.runningSandbox(w, r, cp.PreviewSandbox)
	if !ok {
		return
	}
	_, login, err := s.sessionLogin(r)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	link, err := s.previewLink(r.Context(), user, login, sb, req.Port)
	var off *cp.PreviewOffError
	switch {
	case errors.As(err, &off):
		writeError(w, http.StatusForbidden, "preview_not_allowed", err.Error())
	case errors.Is(err, preview.ErrDisabled):
		writeError(w, http.StatusNotFound, "preview_disabled", err.Error())
	case err != nil:
		writeError(w, http.StatusBadRequest, "invalid_request", "porta inválida")
	default:
		writeJSON(w, http.StatusOK, previewLinkView{link})
	}
}

// handleOpenPreview é a entrada do endereço fixo de uma porta: o preview manda
// para cá quem chega sem o cookie dele. Responde páginas, não JSON, porque é o
// navegador que abre.
func (s *Server) handleOpenPreview(w http.ResponseWriter, r *http.Request) {
	user, login, err := s.sessionLogin(r)
	if errors.Is(err, cp.ErrLoginEnded) {
		http.Redirect(w, r, s.cfg.PublicURL, http.StatusSeeOther) // entra e abre de novo
		return
	}
	if err != nil {
		s.log.ErrorContext(r.Context(), "não foi possível conferir o login", "erro", err)
		preview.Page(w, http.StatusInternalServerError, "A plataforma não respondeu. Tente de novo em instantes.")
		return
	}
	port, err := strconv.Atoi(r.PathValue("port"))
	sb, getErr := s.svc.Get(r.Context(), user, cp.PreviewSandbox, r.PathValue("id"))
	switch {
	case err != nil || getErr != nil:
		preview.Page(w, http.StatusNotFound, "Sandbox ou porta não encontrada.")
		return
	case sb.State != cp.StateRunning:
		preview.Page(w, http.StatusConflict, "A sandbox não está ligada. Retome-a pela plataforma e abra de novo.")
		return
	}
	link, err := s.previewLink(r.Context(), user, login, sb, port)
	var off *cp.PreviewOffError
	if errors.As(err, &off) {
		preview.Page(w, http.StatusForbidden, "Aqui, "+err.Error()+".")
		return
	}
	if err != nil {
		preview.Page(w, http.StatusNotFound, "Sandbox ou porta não encontrada.")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, link, http.StatusSeeOther)
}

// previewLink gera o link de um minuto e registra a abertura na auditoria.
func (s *Server) previewLink(ctx context.Context, user cp.User, login cp.WebLogin, sb cp.Sandbox, port int) (string, error) {
	if err := s.svc.AllowPreview(ctx, sb); err != nil {
		return "", err
	}
	link, err := s.cfg.Preview.Link(preview.Visitor{User: user.ID, Login: login.ID}, sb.ID, port)
	if err == nil {
		s.svc.Audit(ctx, user, "sandbox.preview", sb.ID, "porta "+strconv.Itoa(port))
	}
	return link, err
}

type previewURL struct {
	Port int    `json:"port"`
	URL  string `json:"url"`
}

type previewOutput struct {
	URLs []previewURL `json:"urls"`
	Note string       `json:"note"`
}

// previewNote explica ao agente quem abre os endereços.
const previewNote = "Só a pessoa dona desta sandbox abre esses endereços, depois de entrar na plataforma. " +
	"A lista traz as portas em escuta em 127.0.0.1 ou 0.0.0.0; se a sua não aparecer, confira se o servidor está no ar."

// addPreviewTool só existe quando a instalação configurou o preview.
func (s *Server) addPreviewTool(srv *mcp.Server, sandboxID string) {
	if !s.cfg.Preview.Enabled() {
		return
	}
	readOnly := true
	mcp.AddTool(srv, &mcp.Tool{
		Name: "list_preview_urls",
		Description: "Lista os endereços em que a pessoa abre no navegador as portas abertas nesta sandbox, um por porta. " +
			"Use depois de subir a aplicação, para dizer a ela onde ver o resultado.",
		Annotations: &mcp.ToolAnnotations{Title: "Endereços de preview", ReadOnlyHint: readOnly},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, previewOutput, error) {
		sb, owner, err := s.svc.AgentSandbox(ctx, sandboxID)
		if err == nil {
			err = s.svc.AllowPreview(ctx, sb)
		}
		if err != nil {
			return nil, previewOutput{}, s.agentError(ctx, sandboxID, err)
		}
		view, err := s.svc.View(ctx, owner, sandboxID)
		if err != nil {
			return nil, previewOutput{}, s.agentError(ctx, sandboxID, err)
		}
		out := previewOutput{URLs: []previewURL{}, Note: previewNote}
		for _, port := range view.Ports {
			if url, err := s.cfg.Preview.URL(sandboxID, port); err == nil {
				out.URLs = append(out.URLs, previewURL{Port: port, URL: url})
			}
		}
		return nil, out, nil
	})
}
