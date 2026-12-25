package api

import (
	"errors"
	"net/http"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/preview"
	"remote-agents/internal/controlplane/webeditor"
)

// webEditorRoutes expõe o editor no navegador. São de quem está no navegador, e nenhuma aceita
// token de API.
func (s *Server) webEditorRoutes(mux *http.ServeMux) {
	s.routes(mux,
		route{
			pattern: "GET /api/v1/sandboxes/{id}/web-editor", summary: "Mostra o editor no navegador da sandbox", handler: s.handleWebEditor,
			note: "Só para quem é dono da sandbox. Diz também se as regras o deixam abrir e, no que acabou, o motivo.", out: webeditor.State{},
		},
		route{
			pattern: "POST /api/v1/sandboxes/{id}/web-editor", summary: "Abre o editor no navegador da sandbox", handler: s.handleOpenWebEditor,
			note:   "Só para quem é dono da sandbox, com ela ligada. Ele começa em segundo plano: o `GET` diz quando está pronto. Se já há um aberto, devolve esse.",
			status: http.StatusAccepted, out: webeditor.Editor{},
		},
		route{
			pattern: "DELETE /api/v1/sandboxes/{id}/web-editor", summary: "Encerra o editor no navegador da sandbox", handler: s.handleEndWebEditor,
			note: "Volta com o ambiente dele já apagado. O que foi salvo continua no workspace.",
		},
		route{
			pattern: "GET /api/v1/web-editors/{id}/open", summary: "Endereço fixo de um editor no navegador", handler: s.handleWebEditorPage,
			note: "Responde páginas, e não JSON: é o navegador que o abre.", ownLogin: true, status: http.StatusSeeOther,
		},
		route{
			pattern: "GET /api/v1/policy/web-editor", summary: "Conta os editores no navegador abertos, que acabam se a regra os proibir", handler: s.handleWebEditorsInUse, action: cp.ManageOrganization,
			query: []param{{name: "teamId", about: "Só os deste time; sem ele, todos"}}, out: cp.WebEditorUse{},
		},
	)
}

func (s *Server) handleWebEditor(w http.ResponseWriter, r *http.Request) {
	respond(w, http.StatusOK)(s.webEditor.State(r.Context(), UserFrom(r), r.PathValue("id")))
}

func (s *Server) handleOpenWebEditor(w http.ResponseWriter, r *http.Request) {
	respond(w, http.StatusAccepted)(s.webEditor.Open(r.Context(), UserFrom(r), r.PathValue("id")))
}

func (s *Server) handleEndWebEditor(w http.ResponseWriter, r *http.Request) {
	if err := s.webEditor.End(r.Context(), UserFrom(r), r.PathValue("id")); err != nil {
		writeDomainError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleWebEditorsInUse(w http.ResponseWriter, r *http.Request) {
	respond(w, http.StatusOK)(s.svc.WebEditorsInUse(r.Context(), UserFrom(r), r.URL.Query().Get("teamId")))
}

// handleWebEditorPage leva a pessoa ao editor, com um link de um minuto, que serve uma vez. O proxy também manda
// para cá quem chega sem o cookie dele.
func (s *Server) handleWebEditorPage(w http.ResponseWriter, r *http.Request) {
	user, login, ok := s.pageLogin(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	err := s.webEditor.Check(r.Context(), user.ID, login.ID, id)
	var link string
	if err == nil {
		link, err = s.cfg.Preview.EditorLink(preview.Visitor{User: user.ID, Login: login.ID}, id)
	}
	var off *cp.WebEditorOffError
	var ended *cp.WebEditorEndedError
	switch {
	case err == nil:
		w.Header().Set("Cache-Control", "no-store")
		http.Redirect(w, r, link, http.StatusSeeOther)
	case errors.As(err, &off):
		preview.Page(w, http.StatusForbidden, preview.EditorEnded(off.Error()))
	case errors.As(err, &ended):
		preview.Page(w, http.StatusGone, preview.EditorEnded(ended.Why))
	case errors.Is(err, cp.ErrNotFound), errors.Is(err, cp.ErrForbidden):
		preview.Page(w, http.StatusNotFound, "Este editor não existe mais ou não é seu.")
	case errors.Is(err, cp.ErrConflict):
		preview.Page(w, http.StatusConflict, "O editor não está pronto, ou a sandbox não está ligada. Volte à página da sessão.")
	default:
		s.log.WarnContext(r.Context(), "o editor no navegador não foi conferido", "erro", err)
		preview.Page(w, http.StatusServiceUnavailable, "Não foi possível confirmar o seu acesso. Tente de novo em instantes.")
	}
}
