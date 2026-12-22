package api

import (
	"net/http"

	cp "remote-agents/internal/controlplane"
)

// limitRoutes expõe ao administrador os tempos e limites da plataforma.
func (s *Server) limitRoutes(mux *http.ServeMux) {
	mux.Handle("GET /api/v1/limits", s.User(s.Allowed(cp.ManageLimits, s.handleLimits)))
	mux.Handle("PUT /api/v1/limits", s.User(s.Allowed(cp.ManageLimits, s.handleSetLimits)))
	mux.Handle("DELETE /api/v1/limits", s.User(s.Allowed(cp.ManageLimits, s.handleResetLimits)))
}

func (s *Server) handleLimits(w http.ResponseWriter, r *http.Request) {
	limits, err := s.svc.Limits(r.Context())
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]cp.Limits{"limits": limits, "defaults": s.svc.DefaultLimits()})
}

func (s *Server) handleSetLimits(w http.ResponseWriter, r *http.Request) {
	var l cp.Limits
	if DecodeJSON(w, r, &l) {
		s.setLimits(w, r, &l)
	}
}

func (s *Server) handleResetLimits(w http.ResponseWriter, r *http.Request) { s.setLimits(w, r, nil) }

func (s *Server) setLimits(w http.ResponseWriter, r *http.Request, l *cp.Limits) {
	if err := s.svc.SetLimits(r.Context(), UserFrom(r), l); err != nil {
		writeDomainError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
