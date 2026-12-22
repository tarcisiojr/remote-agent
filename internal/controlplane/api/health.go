package api

import (
	"net/http"

	"remote-agents/internal/controlplane/health"
)

// HealthRoutes diz a quem distribui o tráfego se o control plane pode atender.
// /api/healthz, no Server, só diz que o processo está vivo.
type HealthRoutes struct{ Checker *health.Checker }

// Register adiciona a rota.
func (h HealthRoutes) Register(mux *http.ServeMux, _ *Server) {
	mux.HandleFunc("GET /api/readyz", func(w http.ResponseWriter, _ *http.Request) {
		report := h.Checker.Report()
		status := http.StatusOK
		if report.Status == health.Unavailable {
			status = http.StatusServiceUnavailable
		}
		writeJSON(w, status, report)
	})
}
