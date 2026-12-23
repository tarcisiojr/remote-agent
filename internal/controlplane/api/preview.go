package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/preview"
	"remote-agents/internal/controlplane/sharing"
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
	link, err := s.previewLink(r.Context(), user, loginFrom(r), sb, req.Port)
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
	user, login, ok := s.pageLogin(w, r)
	if !ok {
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

// pageLogin é a pessoa que abriu uma página. Sem um login que valha, ela já foi mandada a
// entrar, ou viu por que não dá.
func (s *Server) pageLogin(w http.ResponseWriter, r *http.Request) (cp.User, cp.WebLogin, bool) {
	user, login, err := s.sessionLogin(r)
	if errors.Is(err, cp.ErrLoginEnded) {
		http.Redirect(w, r, s.cfg.PublicURL, http.StatusSeeOther) // entra e abre de novo
		return user, login, false
	}
	if err != nil {
		s.log.ErrorContext(r.Context(), "não foi possível conferir o login", "erro", err)
		preview.Page(w, http.StatusInternalServerError, "A plataforma não respondeu. Tente de novo em instantes.")
	}
	return user, login, err == nil
}

// handleSharedPreview devolve o link do preview a quem o dono deixou abri-lo.
func (s *Server) handleSharedPreview(w http.ResponseWriter, r *http.Request) {
	link, err := s.sharedPreviewLink(r.Context(), UserFrom(r), loginFrom(r), r.PathValue("id"))
	respondGuest(w, previewLinkView{link}, err)
}

// handleOpenSharedPreview é a entrada do endereço fixo desse preview, como handleOpenPreview
// é a do preview do dono. Quem recebeu o endereço de outra pessoa para aqui.
func (s *Server) handleOpenSharedPreview(w http.ResponseWriter, r *http.Request) {
	user, login, ok := s.pageLogin(w, r)
	if !ok {
		return
	}
	link, err := s.sharedPreviewLink(r.Context(), user, login, r.PathValue("id"))
	_, ended := errors.AsType[sharing.Reason](err)
	_, refused := errors.AsType[*sharing.Refusal](err)
	switch {
	case err == nil:
		w.Header().Set("Cache-Control", "no-store")
		http.Redirect(w, r, link, http.StatusSeeOther)
	case ended && !errors.Is(err, sharing.Unavailable), refused, errors.Is(err, cp.ErrNotFound), errors.Is(err, cp.ErrForbidden):
		preview.Page(w, http.StatusNotFound, "Esta aplicação não está aberta para você. O endereço é de uma pessoa só, e deixa de valer quando quem compartilhou a sessão encerra o acesso.")
	default:
		s.log.WarnContext(r.Context(), "o preview de um convite não foi conferido", "erro", err)
		preview.Page(w, http.StatusServiceUnavailable, "Não foi possível confirmar o seu acesso. Tente de novo em instantes.")
	}
}

// previewGuest confere um pedido ao preview de um convite.
func (s *Server) previewGuest(ctx context.Context, v preview.Visitor, shareID string, port int) (preview.Guest, error) {
	visit, err := s.sharing.EnterPreview(ctx, sharing.PreviewGuest{UserID: v.User, LoginID: v.Login, ShareID: shareID, Port: port},
		func(ctx context.Context) error { return s.sessions.Check(ctx, v.User, v.Login) })
	if err != nil {
		return preview.Guest{}, err
	}
	return preview.Guest{Context: visit, SandboxID: visit.SandboxID, Leave: visit.Leave}, nil
}

func (s *Server) sharedPreviewLink(ctx context.Context, user cp.User, login cp.WebLogin, shareID string) (string, error) {
	port, err := s.sharing.OpenPreview(ctx, user, shareID)
	if err != nil {
		return "", err
	}
	return s.cfg.Preview.GuestLink(preview.Visitor{User: user.ID, Login: login.ID}, shareID, port)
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
