package api

import (
	"net/http"

	cp "remote-agents/internal/controlplane"
)

// limitRoutes expõe ao administrador os tempos e limites da plataforma.
func (s *Server) limitRoutes(mux *http.ServeMux) {
	s.routes(mux,
		route{pattern: "GET /api/v1/limits", summary: "Mostra os tempos e limites", handler: s.handleLimits, action: cp.ManageLimits, out: limitsView{}},
		route{pattern: "PUT /api/v1/limits", summary: "Troca os tempos e limites", handler: s.handleSetLimits, action: cp.ManageLimits, body: cp.Limits{}},
		route{pattern: "DELETE /api/v1/limits", summary: "Volta aos limites da instalação", handler: s.handleResetLimits, action: cp.ManageLimits},
	)
}

type limitsView struct {
	Limits   cp.Limits `json:"limits"`
	Defaults cp.Limits `json:"defaults"`
}

func (s *Server) handleLimits(w http.ResponseWriter, r *http.Request) {
	limits, err := s.svc.Limits(r.Context())
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, limitsView{limits, s.svc.DefaultLimits()})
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
