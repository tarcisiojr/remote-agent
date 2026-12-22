package api

import (
	"net/http"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/blueprints"
)

func (s *Server) handleBlueprintDetail(w http.ResponseWriter, r *http.Request) {
	detail, err := s.blueprints.Detail(r.Context(), UserFrom(r), r.PathValue("id"))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		blueprints.Detail
		Can []cp.Action `json:"can"`
	}{detail, cp.Allowed(UserFrom(r), "blueprint:", detail.Resource())})
}

// handleUpdateBlueprint salva uma versão. Com Dockerfile, responde antes de a
// imagem ficar pronta: o andamento vem no detalhe do blueprint.
func (s *Server) handleUpdateBlueprint(w http.ResponseWriter, r *http.Request) {
	var req blueprints.UpdateRequest
	if !DecodeJSON(w, r, &req) {
		return
	}
	version, warnings, err := s.blueprints.Update(r.Context(), UserFrom(r), r.PathValue("id"), req)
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
	bp, err := s.blueprints.Duplicate(r.Context(), UserFrom(r), r.PathValue("id"))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeCreated(w, http.StatusCreated, "/api/v1/blueprints/"+bp.ID, bp)
}

func (s *Server) handleRestoreBlueprint(w http.ResponseWriter, r *http.Request) {
	if err := s.blueprints.Restore(r.Context(), UserFrom(r), r.PathValue("id")); err != nil {
		writeDomainError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
