package api

import (
	"net/http"

	cp "remote-agents/internal/controlplane"
)

func (s *Server) handleBlueprintDetail(w http.ResponseWriter, r *http.Request) {
	detail, err := s.svc.BlueprintDetail(r.Context(), UserFrom(r), r.PathValue("id"))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, detail)
}

// handleUpdateBlueprint salva uma versão. Com Dockerfile, responde antes de a
// imagem ficar pronta: o andamento vem no detalhe do blueprint.
func (s *Server) handleUpdateBlueprint(w http.ResponseWriter, r *http.Request) {
	var req cp.UpdateBlueprintRequest
	if !DecodeJSON(w, r, &req) {
		return
	}
	version, warnings, err := s.svc.UpdateBlueprint(r.Context(), UserFrom(r), r.PathValue("id"), req)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	if warnings == nil {
		warnings = []string{}
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"version": version, "warnings": warnings})
}

func (s *Server) handleDuplicateBlueprint(w http.ResponseWriter, r *http.Request) {
	bp, err := s.svc.DuplicateBlueprint(r.Context(), UserFrom(r), r.PathValue("id"))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeCreated(w, http.StatusCreated, "/api/v1/blueprints/"+bp.ID, bp)
}

func (s *Server) handleRestoreBlueprint(w http.ResponseWriter, r *http.Request) {
	if err := s.svc.RestoreBlueprint(r.Context(), UserFrom(r), r.PathValue("id")); err != nil {
		writeDomainError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
