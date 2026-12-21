package api

import (
	"errors"
	"net/http"
	"strconv"

	"remote-agents/internal/controlplane/preview"
)

// handlePreview devolve o link que abre uma porta da sandbox no navegador. Só
// o dono abre: o administrador vê a sandbox, mas não entra na aplicação dela.
func (s *Server) handlePreview(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Port int `json:"port"`
	}
	if !DecodeJSON(w, r, &req) {
		return
	}
	user := UserFrom(r)
	sb, ok := s.runningSandbox(w, r)
	if !ok {
		return
	}
	if sb.OwnerID != user.ID {
		writeError(w, http.StatusForbidden, "forbidden", "só o dono da sandbox abre as portas dela")
		return
	}
	link, err := s.cfg.Preview.Link(user.ID, sb.ID, req.Port)
	switch {
	case errors.Is(err, preview.ErrDisabled):
		writeError(w, http.StatusNotFound, "preview_disabled", err.Error())
		return
	case err != nil:
		writeError(w, http.StatusBadRequest, "invalid_request", "porta inválida")
		return
	}
	s.svc.Audit(r.Context(), user, "sandbox.preview", sb.ID, "porta "+strconv.Itoa(req.Port))
	writeJSON(w, http.StatusOK, map[string]string{"url": link})
}
